# mysql/mysqlfaults

Turns MySQL errors into faults: each common error number matches a named sentinel with `errors.Is`, carries the [faults](../../faults/README.md) category that says how to retry it, and has a message that never repeats a value from the failed call. The driver's error stays in the chain, so existing matches on it keep working.

## Configuration

None. `mysqlfaults` is a set of plain functions and sentinels with nothing for an operator to set.

## Exported Members

| Name | Description |
|------|-------------|
| From | Turns an error into an \*Error when its chain holds a \*mysql.MySQLError with a mapped error number, or sql.ErrNoRows. Returns nil for nil, and any other error as it is, including one whose chain already holds an \*Error. |
| Code | Returns the error number of the \*mysql.MySQLError in an error's chain, mapped or not, or an empty string without one. sql.ErrNoRows has no number, so it gives none. |
| Error | A MySQL failure turned into a fault. It matches its number's sentinel, shared or this package's own, and unwraps to the error From was given. |
| Error.Error | The fault's message: the sentinel's text and the error number, such as unique violation (MySQL error 1062). Never the driver's message. |
| Error.Is | Reports whether a target is the sentinel of the fault's error number. |
| Error.Unwrap | Returns the error From was given. |
| Error.FaultCode | Returns the error number, or NO_ROWS for sql.ErrNoRows. Implements faults.FaultCoder. |
| Error.Category | Returns the fault's faults.Category. Implements faults.Categorizer. |
| ErrStatementTimeout | A statement cut off at max_execution_time (3024). |

The mapped numbers. A sentinel written faults.Err... lives in [faults](../../faults/README.md), since other stores report the same failure; the rest live here:

| Sentinel | Number | Category |
|----------|--------|----------|
| faults.ErrUniqueViolation | 1062 | Constraint |
| faults.ErrForeignKeyViolation | 1451, 1452, 1216, 1217 | Constraint |
| faults.ErrNotNullViolation | 1048, 1364 | Constraint |
| faults.ErrCheckViolation | 3819 | Constraint |
| faults.ErrInvalidValue | 1366, 1292, 1265 | Input |
| faults.ErrValueTooLong | 1406 | Input |
| faults.ErrValueOutOfRange | 1264, 1690 | Input |
| faults.ErrDeadlock | 1213 | Contention |
| faults.ErrLockNotAvailable | 1205, 3572 | Contention |
| ErrStatementTimeout | 3024 | Timeout |
| faults.ErrShutdown | 1053 | Unavailable |
| faults.ErrReadOnly | 1836, and 1290 for --read-only or --super-read-only | Unavailable |
| faults.ErrTooManyConnections | 1040 | Capacity |
| faults.ErrNoRows | sql.ErrNoRows, fault code NO_ROWS | Missing |
| faults.ErrUndefinedTable | 1146 | Missing |
| faults.ErrUndefinedColumn | 1054 | Missing |
| faults.ErrAccessDenied | 1044, 1045, 1142, 1143, 1227, 1698, 3118 | Denied |

Any other number passes through unchanged. 1290 means the server is running with an option that forbids the statement; it's mapped only when the option is --read-only or --super-read-only, the signal a managed server such as RDS or Aurora gives after a failover. Another option, such as --secure-file-priv, passes through. Only the option's token is read, so a server whose lc_messages isn't English is classified too. 1205 (a lock wait that timed out) and 3572 (a lock NOWAIT refused) both match faults.ErrLockNotAvailable, as Postgres's 55P03 does for both; the fault's code tells them apart. 1364 is strict mode's usual NOT NULL failure, an insert that leaves out a NOT NULL column with no default. 1292 is an invalid date or time and 1265 a value truncated to fit, such as one outside an enum. 1690 is arithmetic whose result doesn't fit its type, such as `stock - 5` on an unsigned column holding 3, where 1264 is a value given for a column that can't hold it. 1216 and 1217 are what MySQL returns in place of 1452 and 1451 when the user can't see the parent table's details. MySQL errors carry a SQLSTATE too, but many unrelated errors share HY000, so only the listed numbers are mapped, with no fallback by class.

A fault's code and `Code` differ only for sql.ErrNoRows: the fault's code is NO_ROWS, while `Code` gives none, since there's no error number.

A fault has no constraint name. MySQL reports one only inside its message, after the duplicate value, and the message is never read.

## Usage

### Standalone

Call `From` where the call is made, in the repository, so the fault's message is the whole message and the caller's own context goes around it:

```go
func (r *Repository) CreateUser(ctx context.Context, u User) error {
	if err := r.queries.CreateUser(ctx, db.CreateUserParams{Email: u.Email}); err != nil {
		return fmt.Errorf("creating user: %w", mysqlfaults.From(err))
	}

	return nil
}

func (r *Repository) User(ctx context.Context, id int64) (User, error) {
	row, err := r.queries.GetUser(ctx, id)
	if err != nil {
		return User{}, fmt.Errorf("getting user %d: %w", id, mysqlfaults.From(err))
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
case errors.Is(err, faults.ErrDeadlock):
	return retry(ctx, create)
}
```

The driver's error is still in the chain, and the driver's own match by number keeps working:

```go
if errors.Is(err, &mysql.MySQLError{Number: 1062}) {
	// the same failure as faults.ErrUniqueViolation
}
```

Its message repeats the values of the failed call, so don't log it.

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

Nothing to wire: `mysqlfaults` has no Module and holds no state. Call `From` beside the pool that [mysql/mysqlclient](../mysqlclient/README.md) provides. The client doesn't translate errors itself, so every store behaves the same: translation happens at the call site.
