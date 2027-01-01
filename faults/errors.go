package faults

import "errors"

// The sentinels for failures two or more stores report. A store module's fault for one of these matches it with
// errors.Is, so a caller can match the failure without importing that store's module. This package never returns
// them itself.
var (
	// ErrUniqueViolation is an insert or update that would duplicate a unique key.
	ErrUniqueViolation = errors.New("unique violation")
	// ErrForeignKeyViolation is a write that would break a foreign key, from either side.
	ErrForeignKeyViolation = errors.New("foreign key violation")
	// ErrNotNullViolation is a write that would store null in a column that forbids it.
	ErrNotNullViolation = errors.New("not null violation")
	// ErrCheckViolation is a write that would fail a check constraint.
	ErrCheckViolation = errors.New("check violation")
	// ErrInvalidValue is a value the column's type can't represent, such as text where a number belongs.
	ErrInvalidValue = errors.New("invalid value")
	// ErrValueTooLong is a string longer than its column allows.
	ErrValueTooLong = errors.New("value too long")
	// ErrValueOutOfRange is a number outside its column's range, or arithmetic whose result is outside its type's.
	ErrValueOutOfRange = errors.New("value out of range")
	// ErrDeadlock is a transaction the server chose as a deadlock's victim. The server has rolled it back, so retry
	// the whole transaction, not the failed statement.
	ErrDeadlock = errors.New("deadlock")
	// ErrLockNotAvailable is a lock that couldn't be taken: NOWAIT refused to wait for it, or the wait for it timed
	// out. The fault's code tells the two apart where the store does. Retry the whole transaction, not the failed
	// statement: Postgres has aborted it, and MySQL may have rolled it back.
	ErrLockNotAvailable = errors.New("lock not available")
	// ErrShutdown is a server shutting down.
	ErrShutdown = errors.New("shutdown")
	// ErrReadOnly is a write sent to a server that only accepts reads, such as a replica or a demoted primary.
	ErrReadOnly = errors.New("read only")
	// ErrTooManyConnections is a server that has reached its connection limit.
	ErrTooManyConnections = errors.New("too many connections")
	// ErrNoRows is a query that found no rows.
	ErrNoRows = errors.New("no rows")
	// ErrUndefinedTable is a statement naming a table that doesn't exist.
	ErrUndefinedTable = errors.New("undefined table")
	// ErrUndefinedColumn is a statement naming a column that doesn't exist.
	ErrUndefinedColumn = errors.New("undefined column")
	// ErrAccessDenied is a failed authentication or a call the user isn't permitted to make.
	ErrAccessDenied = errors.New("access denied")
)
