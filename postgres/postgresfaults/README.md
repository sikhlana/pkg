# postgres/postgresfaults

Turns Postgres errors into faults: each common SQLSTATE matches a named sentinel with `errors.Is`, carries the [faults](../../faults/README.md) category that says how to retry it, and has a message that never repeats a value from the failed call. The driver's error stays in the chain, so existing matches on it keep working.

## Configuration

None. `postgresfaults` is a set of plain functions and sentinels with nothing for an operator to set.

## Exported Members

| Name | Description |
|------|-------------|
| From | Turns an error into an \*Error when its chain holds a \*pgconn.PgError with a mapped SQLSTATE, or one in a class with a fallback, or sql.ErrNoRows, which pgx.ErrNoRows wraps. Returns nil for nil, and any other error as it is, including one whose chain already holds an \*Error. |
| Code | Returns the SQLSTATE of the \*pgconn.PgError in an error's chain, mapped or not, or an empty string without one. sql.ErrNoRows has no SQLSTATE, so it gives none. |
| Error | A Postgres failure turned into a fault. It matches its code's sentinel, shared or this package's own, and unwraps to the error From was given. |
| Error.Error | The fault's message: the sentinel's text, or the category's name for a code mapped by its class, the SQLSTATE, and the constraint's name when Postgres reported one, such as unique violation (SQLSTATE 23505, constraint users_email_key). Never the driver's message. |
| Error.Is | Reports whether a target is the sentinel of the fault's code. A fault mapped by its class alone matches no sentinel. |
| Error.Unwrap | Returns the error From was given. |
| Error.FaultCode | Returns the SQLSTATE, or NO_ROWS for sql.ErrNoRows. Implements faults.FaultCoder. |
| Error.Category | Returns the fault's faults.Category. Implements faults.Categorizer. |
| Error.Constraint | Returns the name of the constraint Postgres reported, or an empty string when it reported none. |
| ErrExclusionViolation | A write that would break an exclusion constraint (23P01). |
| ErrSerializationFailure | A serializable or repeatable-read transaction that lost to a concurrent one (40001). Retry the whole transaction. |
| ErrQueryCanceled | A statement cancelled by statement_timeout or by a cancel request (57014); Postgres reports both the same way. A pool whose connections cancel through a cancel request (pgconn's CancelRequestContextWatcherHandler) gets 57014 for the caller's own context deadline too, so check ctx.Err() before retrying a Timeout fault. |
| ErrStarting | A server not accepting connections yet, such as one starting up or recovering (57P03). |
| ErrIdleTimeout | A connection the server closed for sitting idle, past idle_session_timeout (57P05) or idle_in_transaction_session_timeout (25P03). After 25P03 the transaction is lost: retry it whole. |

The mapped codes. A sentinel written faults.Err... lives in [faults](../../faults/README.md), since other stores report the same failure; the rest live here:

| Sentinel | SQLSTATE | Category |
|----------|----------|----------|
| faults.ErrUniqueViolation | 23505 | Constraint |
| faults.ErrForeignKeyViolation | 23503, and 23001 for a RESTRICT key from PostgreSQL 18 on | Constraint |
| faults.ErrNotNullViolation | 23502 | Constraint |
| faults.ErrCheckViolation | 23514 | Constraint |
| ErrExclusionViolation | 23P01 | Constraint |
| faults.ErrInvalidValue | 22P02 | Input |
| faults.ErrValueTooLong | 22001 | Input |
| faults.ErrValueOutOfRange | 22003 | Input |
| ErrSerializationFailure | 40001 | Contention |
| faults.ErrDeadlock | 40P01 | Contention |
| faults.ErrLockNotAvailable | 55P03 | Contention |
| ErrQueryCanceled | 57014 | Timeout |
| faults.ErrShutdown | 57P01, 57P02 | Unavailable |
| ErrStarting | 57P03 | Unavailable |
| ErrIdleTimeout | 57P05, 25P03 | Unavailable |
| faults.ErrReadOnly | 25006, also raised in a transaction the client opened READ ONLY, so cap retries | Unavailable |
| faults.ErrTooManyConnections | 53300 | Capacity |
| faults.ErrNoRows | sql.ErrNoRows, fault code NO_ROWS | Missing |
| faults.ErrUndefinedTable | 42P01 | Missing |
| faults.ErrUndefinedColumn | 42703 | Missing |
| faults.ErrAccessDenied | 42501, 28P01, 28000 | Denied |

An unmapped SQLSTATE in one of these classes still gives a fault, in the class's category, that matches no sentinel, with a message such as constraint (SQLSTATE 23000):

| Class | Meaning | Category |
|-------|---------|----------|
| 08 | Connection exception, except 08007 and 08P01 | Unavailable |
| 22 | Data exception | Input |
| 23 | Integrity constraint violation | Constraint |
| 28 | Invalid authorisation | Denied |
| 53 | Insufficient resources, except 53400 | Capacity |

Any other code passes through unchanged. Class 40 has no fallback: 40003 (statement completion unknown) may have committed, so retrying it could write twice. 08007 (transaction resolution unknown) passes through for the same reason. 08P01 is a protocol violation, a client bug rather than a connection to retry, and 53400 (configuration limit exceeded, such as temp_file_limit) is hit again by the same statement every time.

A fault's code and `Code` differ only for sql.ErrNoRows: the fault's code is NO_ROWS, while `Code` gives none, since there's no SQLSTATE.

## Usage

### Standalone

Call `From` where the call is made, in the repository, so the fault's message is the whole message and the caller's own context goes around it:

```go
func (r *Repository) CreateUser(ctx context.Context, u User) error {
	if err := r.queries.CreateUser(ctx, db.CreateUserParams{Email: u.Email}); err != nil {
		return fmt.Errorf("creating user: %w", postgresfaults.From(err))
	}

	return nil
}

func (r *Repository) User(ctx context.Context, id int64) (User, error) {
	row, err := r.queries.GetUser(ctx, id)
	if err != nil {
		return User{}, fmt.Errorf("getting user %d: %w", id, postgresfaults.From(err))
	}

	return userFromRow(row), nil
}
```

Wrapping first and calling `From` afterwards still works, but the wrapped context then sits in the chain without reaching the message.

Match a sentinel above the repository. A failure other stores share matches its faults sentinel, so the caller doesn't need this module:

```go
switch err := repo.CreateUser(ctx, u); {
case errors.Is(err, faults.ErrUniqueViolation):
	return ErrEmailTaken
case errors.Is(err, postgresfaults.ErrSerializationFailure):
	return retry(ctx, create)
}
```

Read the constraint to tell two unique keys on one table apart:

```go
if f, ok := errors.AsType[*postgresfaults.Error](err); ok && f.Constraint() == "users_email_key" {
	return ErrEmailTaken
}
```

The driver's error is still in the chain for anything the fault leaves out, such as the table or column:

```go
if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
	logger.Warn("insert failed", slog.String("table", pgErr.TableName))
}
```

Its message and detail repeat the values of the failed call, so don't log them.

A fault adds nothing to an HTTP problem: none of its methods is one httpproblem reads, so a fault returned unhandled from a handler renders as a plain 500. Which faults mean what to a client is the app's choice, per endpoint, with an error of its own:

```go
type emailTakenError struct{ err error }

func (e *emailTakenError) Error() string   { return "email taken" }
func (e *emailTakenError) Unwrap() error   { return e.err }
func (e *emailTakenError) StatusCode() int { return http.StatusConflict }
func (e *emailTakenError) Code() string    { return "email_taken" }

if errors.Is(err, faults.ErrUniqueViolation) {
	return &emailTakenError{err: err}
}
```

### With fx

Nothing to wire: `postgresfaults` has no Module and holds no state. Call `From` beside the pool that [postgres/postgresclient](../postgresclient/README.md) provides. The client doesn't translate errors itself: pgxpool has no hook that can replace an error, and translating at the call site keeps every store the same.
