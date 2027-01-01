# faults

The vocabulary every store's faults share: a category per failure that says whether and how to retry it, the sentinels for failures several stores report, and lookups that classify an error from any store without importing that store's module.

## Configuration

None. `faults` is a set of types, sentinels and plain functions with nothing for an operator to set.

## Exported Members

| Name | Description |
|------|-------------|
| Category | Classifies a failure by how a caller can retry it. Its zero value is Unknown. |
| Unknown | A failure no store module classified. Not transient. |
| Contention | Lost a race with another transaction or lock holder. Retry straight away, with jitter, and retry the whole transaction, not the failed statement: the server may already have rolled it back. |
| Capacity | The server is out of connections, memory or another resource. Back off, then retry. |
| Unavailable | The server is shutting down, starting, failing over or read-only. Reconnect and wait longer. |
| Timeout | The server cut the statement off. Whether to retry is the caller's call. |
| Constraint | The call conflicts with the data already stored. Never retry. |
| Input | The call's own values or shape are invalid. Never retry. |
| Missing | What the call addressed doesn't exist: a key, table, queue or script. Never retry. |
| Denied | Authentication or authorisation failed. Never retry. |
| Category.String | The category's lower-case name, such as contention, for logs; unknown for a value outside the set. |
| Category.Transient | Reports whether the same call may succeed later: true for Contention, Capacity, Unavailable and Timeout. A default, not a policy. |
| Categorizer | An error that reports its failure's Category through a Category method. Every store module's fault implements it. |
| FaultCoder | An error that reports its fault's code through a FaultCode method: the store's raw code, or a fixed name for a failure the client raised itself. Every store module's fault implements it. |
| CategoryOf | Returns the Category of the outermost error in a chain implementing Categorizer, and false when none does. |
| CodeOf | Returns the fault code of the outermost error in a chain implementing FaultCoder, and false when none does. |
| ErrUniqueViolation | An insert or update that would duplicate a unique key. |
| ErrForeignKeyViolation | A write that would break a foreign key, from either side. |
| ErrNotNullViolation | A write that would store null in a column that forbids it. |
| ErrCheckViolation | A write that would fail a check constraint. |
| ErrInvalidValue | A value the column's type can't represent. |
| ErrValueTooLong | A string longer than its column allows. |
| ErrValueOutOfRange | A number outside its column's range, or arithmetic whose result is outside its type's. |
| ErrDeadlock | A transaction the server chose as a deadlock's victim. It has been rolled back: retry the whole transaction. |
| ErrLockNotAvailable | A lock that couldn't be taken: NOWAIT refused to wait for it, or the wait for it timed out. The fault's code tells the two apart where the store does. Retry the whole transaction, not the failed statement. |
| ErrShutdown | A server shutting down. |
| ErrReadOnly | A write sent to a server that only accepts reads. |
| ErrTooManyConnections | A server at its connection limit. |
| ErrNoRows | A query that found no rows. |
| ErrUndefinedTable | A statement naming a table that doesn't exist. |
| ErrUndefinedColumn | A statement naming a column that doesn't exist. |
| ErrAccessDenied | A failed authentication or a call the user isn't permitted to make. |

`faults` never returns its sentinels itself. A store module's fault matches one with `errors.Is` when its code means that failure:

| Sentinel | Postgres | MySQL | Redis | AMQP |
|----------|----------|-------|-------|------|
| ErrUniqueViolation | 23505 | 1062 | | |
| ErrForeignKeyViolation | 23503, 23001 | 1451, 1452, 1216, 1217 | | |
| ErrNotNullViolation | 23502 | 1048, 1364 | | |
| ErrCheckViolation | 23514 | 3819 | | |
| ErrInvalidValue | 22P02 | 1366, 1292, 1265 | | |
| ErrValueTooLong | 22001 | 1406 | | |
| ErrValueOutOfRange | 22003 | 1264, 1690 | | |
| ErrDeadlock | 40P01 | 1213 | | |
| ErrLockNotAvailable | 55P03 | 1205, 3572 | | |
| ErrShutdown | 57P01, 57P02 | 1053 | | |
| ErrReadOnly | 25006 | 1836, 1290 for read-only | READONLY | |
| ErrTooManyConnections | 53300 | 1040 | ERR max number of clients | |
| ErrNoRows | sql.ErrNoRows | sql.ErrNoRows | | |
| ErrUndefinedTable | 42P01 | 1146 | | |
| ErrUndefinedColumn | 42703 | 1054 | | |
| ErrAccessDenied | 42501, 28P01, 28000 | 1044, 1045, 1142, 1143, 1227, 1698, 3118 | NOAUTH, WRONGPASS, NOPERM | 403, 530 |

A failure only one store reports has its sentinel in that store's module, such as `redisfaults.ErrWrongType`.

## Usage

### Standalone

A store module turns its driver's error into a fault where the call is made (see each module's README). Anywhere above it, match a shared sentinel or classify the fault with `faults` alone, whichever store it came from:

```go
err := users.Create(ctx, user)

switch {
case errors.Is(err, faults.ErrUniqueViolation):
	return ErrEmailTaken
case errors.Is(err, faults.ErrNoRows):
	return ErrUserNotFound
}
```

Choose a retry from the category. `call` here is the whole unit of work, a transaction from its BEGIN, since a contention fault such as a deadlock has already rolled the transaction back:

```go
category, ok := faults.CategoryOf(err)

switch {
case !ok, !category.Transient():
	return err
case category == faults.Timeout:
	return err // the server cut the statement off: whether to retry is this caller's call
case category == faults.Contention:
	return retryNow(ctx, call)
default:
	return retryWithBackoff(ctx, call)
}
```

Log the fault's code beside its category with `CodeOf`; it's the store's raw code, such as 40P01 or WRONGTYPE, so it suits a metric label:

```go
if code, ok := faults.CodeOf(err); ok {
	logger.Warn("store call failed",
		slog.String("code", code),
		slog.String("category", category.String()),
	)
}
```

A fault's message never carries a value from the failed call, so it's safe to log as it is.

### With fx

Nothing to wire: `faults` has no Module and holds no state. Import it wherever an error is classified.
