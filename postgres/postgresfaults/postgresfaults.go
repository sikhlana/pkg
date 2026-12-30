// Package postgresfaults turns Postgres errors into faults: a named sentinel per common SQLSTATE, the shared
// faults.Category saying how to retry, and a message that never repeats a value from the failed call. Sentinels for
// failures other stores report too live in faults; those only Postgres reports live here.
package postgresfaults

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"go.saifmahmud.name/pkg/faults"
)

// From turns err into an *Error when its chain holds a *pgconn.PgError with a mapped SQLSTATE, or sql.ErrNoRows,
// which pgx.ErrNoRows wraps. The *Error unwraps to err, so matches on the driver's error still work, and its message
// replaces err's, since the driver's message repeats values. An unmapped SQLSTATE in class 08 (except 08007 and
// 08P01), 22, 23, 28 or 53 (except 53400) gives an *Error in that class's category that matches no sentinel.
//
// Anything else is returned as it is: nil, an error with an unmapped SQLSTATE outside those classes, an error whose
// chain already holds an *Error, and an error with no Postgres code, such as a dial failure or a context error.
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

	if pgErr, isPgErr := errors.AsType[*pgconn.PgError](err); isPgErr {
		m, mapped := classify(pgErr.Code)

		if !mapped {
			return err
		}

		return &Error{
			sentinel:   m.sentinel,
			code:       pgErr.Code,
			category:   m.category,
			constraint: pgErr.ConstraintName,
			err:        err,
		}
	}

	if errors.Is(err, sql.ErrNoRows) {
		return &Error{sentinel: faults.ErrNoRows, code: noRowsCode, category: faults.Missing, err: err}
	}

	return err
}

// Code returns the SQLSTATE of the *pgconn.PgError in err's chain, mapped or not, or "" when the chain holds none.
// sql.ErrNoRows carries no SQLSTATE, so its fault's code, NO_ROWS, isn't returned here.
func Code(err error) string {
	if pgErr, isPgErr := errors.AsType[*pgconn.PgError](err); isPgErr {
		return pgErr.Code
	}

	return ""
}

// mapping is what a mapped code turns into: its sentinel, nil for a code mapped by its class alone, and its category.
type mapping struct {
	sentinel error
	category faults.Category
}

// classify returns the mapping of a SQLSTATE, by its code or else by its class, and false for a code that isn't mapped.
func classify(code string) (mapping, bool) {
	if m, mapped := classifyCode(code); mapped {
		return m, true
	}

	// Class 40 has no fallback: 40003 may have committed, so calling it Contention would invite a duplicate write.
	// 08007 is excluded for the same reason. 08P01 is a protocol violation, a client bug rather than a connection to
	// retry, and 53400 a configuration limit the same statement hits every time.
	switch {
	case code == "08007", code == "08P01", code == "53400":
		return mapping{}, false
	case strings.HasPrefix(code, "08"):
		return mapping{category: faults.Unavailable}, true
	case strings.HasPrefix(code, "22"):
		return mapping{category: faults.Input}, true
	case strings.HasPrefix(code, "23"):
		return mapping{category: faults.Constraint}, true
	case strings.HasPrefix(code, "28"):
		return mapping{category: faults.Denied}, true
	case strings.HasPrefix(code, "53"):
		return mapping{category: faults.Capacity}, true
	}

	return mapping{}, false
}

// classifyCode returns the mapping of a mapped SQLSTATE, and false for any other.
func classifyCode(code string) (mapping, bool) {
	switch code {
	case "23505":
		return mapping{sentinel: faults.ErrUniqueViolation, category: faults.Constraint}, true
	case "23503", "23001":
		// PostgreSQL 18 and later report a RESTRICT key as 23001, and 23503 for the rest.
		return mapping{sentinel: faults.ErrForeignKeyViolation, category: faults.Constraint}, true
	case "23502":
		return mapping{sentinel: faults.ErrNotNullViolation, category: faults.Constraint}, true
	case "23514":
		return mapping{sentinel: faults.ErrCheckViolation, category: faults.Constraint}, true
	case "23P01":
		return mapping{sentinel: ErrExclusionViolation, category: faults.Constraint}, true
	case "22P02":
		return mapping{sentinel: faults.ErrInvalidValue, category: faults.Input}, true
	case "22001":
		return mapping{sentinel: faults.ErrValueTooLong, category: faults.Input}, true
	case "22003":
		return mapping{sentinel: faults.ErrValueOutOfRange, category: faults.Input}, true
	case "40001":
		return mapping{sentinel: ErrSerializationFailure, category: faults.Contention}, true
	case "40P01":
		return mapping{sentinel: faults.ErrDeadlock, category: faults.Contention}, true
	case "55P03":
		return mapping{sentinel: faults.ErrLockNotAvailable, category: faults.Contention}, true
	case "57014":
		return mapping{sentinel: ErrQueryCanceled, category: faults.Timeout}, true
	case "57P01", "57P02":
		return mapping{sentinel: faults.ErrShutdown, category: faults.Unavailable}, true
	case "57P03":
		return mapping{sentinel: ErrStarting, category: faults.Unavailable}, true
	case "57P05", "25P03":
		return mapping{sentinel: ErrIdleTimeout, category: faults.Unavailable}, true
	// 25006 is a write sent to a read-only server, such as a replica after a failover, but also a write inside a
	// transaction the client opened READ ONLY, which no retry fixes, so retry loops should cap their attempts.
	case "25006":
		return mapping{sentinel: faults.ErrReadOnly, category: faults.Unavailable}, true
	case "53300":
		return mapping{sentinel: faults.ErrTooManyConnections, category: faults.Capacity}, true
	case "42P01":
		return mapping{sentinel: faults.ErrUndefinedTable, category: faults.Missing}, true
	case "42703":
		return mapping{sentinel: faults.ErrUndefinedColumn, category: faults.Missing}, true
	case "42501", "28P01", "28000":
		return mapping{sentinel: faults.ErrAccessDenied, category: faults.Denied}, true
	}

	return mapping{}, false
}
