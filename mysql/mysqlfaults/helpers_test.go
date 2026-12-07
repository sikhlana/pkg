package mysqlfaults_test

import (
	"errors"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/mysql/mysqlfaults"
)

// asFault returns the *mysqlfaults.Error in err's chain.
func asFault(err error) (*mysqlfaults.Error, bool) {
	return errors.AsType[*mysqlfaults.Error](err)
}

// sentinels is every sentinel a MySQL fault can match, shared or this package's own.
var sentinels = []error{
	faults.ErrUniqueViolation,
	faults.ErrForeignKeyViolation,
	faults.ErrNotNullViolation,
	faults.ErrCheckViolation,
	faults.ErrInvalidValue,
	faults.ErrValueTooLong,
	faults.ErrValueOutOfRange,
	faults.ErrDeadlock,
	faults.ErrLockNotAvailable,
	faults.ErrShutdown,
	faults.ErrReadOnly,
	faults.ErrTooManyConnections,
	faults.ErrNoRows,
	faults.ErrUndefinedTable,
	faults.ErrUndefinedColumn,
	faults.ErrAccessDenied,
	mysqlfaults.ErrStatementTimeout,
}
