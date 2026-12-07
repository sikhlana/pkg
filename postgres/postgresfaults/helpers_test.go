package postgresfaults_test

import (
	"errors"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/postgres/postgresfaults"
)

// asFault returns the *postgresfaults.Error in err's chain.
func asFault(err error) (*postgresfaults.Error, bool) {
	return errors.AsType[*postgresfaults.Error](err)
}

// sentinels is every sentinel a Postgres fault can match, shared or this package's own.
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
	postgresfaults.ErrExclusionViolation,
	postgresfaults.ErrSerializationFailure,
	postgresfaults.ErrQueryCanceled,
	postgresfaults.ErrStarting,
	postgresfaults.ErrIdleTimeout,
}
