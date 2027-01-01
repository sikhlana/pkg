// Package mysqlfaults turns MySQL errors into faults: a named sentinel per common error number, the shared
// faults.Category saying how to retry, and a message that never repeats a value from the failed call. Sentinels for
// failures other stores report too live in faults; those only MySQL reports live here.
package mysqlfaults

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/go-sql-driver/mysql"

	"go.saifmahmud.name/pkg/faults"
)

// From turns err into an *Error when its chain holds a *mysql.MySQLError with a mapped error number, or
// sql.ErrNoRows. The *Error unwraps to err, so matches on the driver's error still work, and its message replaces
// err's, since the driver's message repeats values.
//
// Anything else is returned as it is: nil, an error with an unmapped number, an error whose chain already holds an
// *Error, and an error with no MySQL number, such as mysql.ErrInvalidConn, a dial failure or a context error.
//
// Call From where the call is made: context wrapped around the driver's error before From stays in the chain but not
// in the message.
func From(err error) error {
	if err == nil {
		return nil
	}

	if _, isFault := errors.AsType[*Error](err); isFault {
		return err
	}

	if myErr, isMyErr := errors.AsType[*mysql.MySQLError](err); isMyErr {
		m, mapped := classify(myErr)

		if !mapped {
			return err
		}

		return &Error{
			sentinel: m.sentinel,
			code:     strconv.Itoa(int(myErr.Number)),
			category: m.category,
			err:      err,
		}
	}

	if errors.Is(err, sql.ErrNoRows) {
		return &Error{sentinel: faults.ErrNoRows, code: noRowsCode, category: faults.Missing, err: err}
	}

	return err
}

// Code returns the error number of the *mysql.MySQLError in err's chain, mapped or not, or "" when the chain holds
// none. sql.ErrNoRows carries no number, so its fault's code, NO_ROWS, isn't returned here.
func Code(err error) string {
	if myErr, isMyErr := errors.AsType[*mysql.MySQLError](err); isMyErr {
		return strconv.Itoa(int(myErr.Number))
	}

	return ""
}

// mapping is what a mapped error number turns into: its sentinel and its category.
type mapping struct {
	sentinel error
	category faults.Category
}

// classify returns the mapping of a MySQL error's number, and false for a number that isn't mapped. MySQL's SQLSTATE
// isn't used: many unrelated errors share HY000.
func classify(myErr *mysql.MySQLError) (mapping, bool) {
	switch myErr.Number {
	case 1062:
		return mapping{sentinel: faults.ErrUniqueViolation, category: faults.Constraint}, true
	// 1216 and 1217 replace 1452 and 1451 when the user can't see the parent table's details.
	case 1451, 1452, 1216, 1217:
		return mapping{sentinel: faults.ErrForeignKeyViolation, category: faults.Constraint}, true
	// 1364 is strict mode's NOT NULL failure: an insert that omits a NOT NULL column with no default.
	case 1048, 1364:
		return mapping{sentinel: faults.ErrNotNullViolation, category: faults.Constraint}, true
	case 3819:
		return mapping{sentinel: faults.ErrCheckViolation, category: faults.Constraint}, true
	// 1292 is an invalid date or time, 1265 a value truncated to fit, such as one outside an enum.
	case 1366, 1292, 1265:
		return mapping{sentinel: faults.ErrInvalidValue, category: faults.Input}, true
	case 1406:
		return mapping{sentinel: faults.ErrValueTooLong, category: faults.Input}, true
	// 1690 is arithmetic whose result doesn't fit its type, such as an unsigned column taken below zero.
	case 1264, 1690:
		return mapping{sentinel: faults.ErrValueOutOfRange, category: faults.Input}, true
	case 1213:
		return mapping{sentinel: faults.ErrDeadlock, category: faults.Contention}, true
	// 1205 is a lock wait that timed out, 3572 one that NOWAIT refused; the code tells them apart.
	case 1205, 3572:
		return mapping{sentinel: faults.ErrLockNotAvailable, category: faults.Contention}, true
	case 3024:
		return mapping{sentinel: ErrStatementTimeout, category: faults.Timeout}, true
	case 1053:
		return mapping{sentinel: faults.ErrShutdown, category: faults.Unavailable}, true
	case 1836:
		return mapping{sentinel: faults.ErrReadOnly, category: faults.Unavailable}, true
	case 1290:
		return mapping{sentinel: faults.ErrReadOnly, category: faults.Unavailable}, isReadOnlyOption(myErr.Message)
	case 1040:
		return mapping{sentinel: faults.ErrTooManyConnections, category: faults.Capacity}, true
	case 1146:
		return mapping{sentinel: faults.ErrUndefinedTable, category: faults.Missing}, true
	case 1054:
		return mapping{sentinel: faults.ErrUndefinedColumn, category: faults.Missing}, true
	case 1044, 1045, 1142, 1143, 1227, 1698, 3118:
		return mapping{sentinel: faults.ErrAccessDenied, category: faults.Denied}, true
	}

	return mapping{}, false
}

// isReadOnlyOption reports whether a 1290 message, "The MySQL server is running with the %s option so it cannot
// execute this statement", names --read-only or --super-read-only. Other options, such as --secure-file-priv, share
// the number. Only the option's token is matched, since the rest of the message follows the server's lc_messages. The
// option is server configuration, not a value from the call.
func isReadOnlyOption(message string) bool {
	return strings.Contains(message, "--read-only") || strings.Contains(message, "--super-read-only")
}
