# Design

## Context

See proposal.md for why. The decisions below were settled with Saif in explore on 2026-12-07.

What the drivers give today, checked against the module cache:

- pgx v5.13.0: `*pgconn.PgError` with `Code` (the SQLSTATE) and `ConstraintName`. Its message repeats the offending value.
- go-sql-driver/mysql v1.11.0: `*mysql.MySQLError` with `Number`, `SQLState` and `Message`. The message repeats the value, and is the only place the constraint's name appears.
- go-redis v9.24.1: error replies satisfy `redis.Error`. It exports `redis.Nil`, `redis.TxFailedErr`, `ErrNoScript`, `ErrCrossSlot`, `HasErrorPrefix`, and predicates (`IsLoadingError`, `IsReadOnlyError`, `IsClusterDownError`, `IsTryAgainError`, `IsMasterDownError`, `IsMaxClientsError`, `IsAuthError`, `IsPermissionError`, `IsExecAbortError`, `IsOOMError`). `IsAuthError` also covers a reply that isn't a prefix code ("unauthenticated"). Decision 7 says why redisfaults uses none of the predicates or `HasErrorPrefix`.
- amqp091-go: `*amqp.Error` with `Code`, `Reason`, `Server` and `Recover`, and the reply codes as plain integer constants (`amqp.NotFound`, `amqp.PreconditionFailed`, ...). `amqp.ErrClosed` is a client-side error with code 504. An unroutable mandatory publish comes back as an `amqp.Return` carrying `ReplyCode`, not as an error. go-rabbitmq v0.16.1, which `add-amqpclient` builds on, requires amqp091-go v1.12.0.
- The client modules' `spanerrors.go` each extract the code for spans; redisclient's also checks that a reply's first word is shaped like a code, since a Lua script's or a module's reply can start with data.
- `httpproblem.Coder` is `error` plus `Code() string`, and `httpproblem.From` takes the problem's code from the outermost error implementing it. `StatusCoder`, `Titler`, `Detailer`, `Typer`, `Instancer` and `Extender` work the same way.

## Goals / Non-Goals

**Goals:**

- `errors.Is` against a named sentinel for each common failure, in every store.
- One classification, the same across stores, that says how to retry.
- No value from a failed call in a fault's message.

**Non-Goals:**

- Mapping every code. Only the codes in the tables below.
- Translating errors automatically inside the clients. pgxpool exposes no hook that can replace an error, and doing it for MySQL alone would make the stores behave differently. Callers call `From` where they make the call.
- Mapping faults to HTTP problems. That's the app's choice per endpoint, and a store module never depends on HTTP.
- Retrying. A category tells a caller how to retry; a retry helper is a separate change if one is wanted.
- Network and context failures. A dial failure (`net.OpError`, pgx's `ConnectError`, amqp091's dial errors), a caller's own deadline and a cancelled context carry no store code, so `From` passes them through, and callers check them with `errors.Is` and `net.Error` as everywhere else. pgx's `pgconn.SafeToRetry` answers a different question, whether the request never reached the server, so it's left to callers beside the category rather than folded into it.

## Decisions

### 1. Three layers: sentinel, fault, category

```
errors.Is(err, faults.ErrDeadlock)             which failure: a shared sentinel
errors.Is(err, postgresfaults.ErrStarting)      or one only this store has

f, ok := errors.AsType[*postgresfaults.Error](err)
f.FaultCode()   "40P01"                         the raw code, for logs and metrics
f.Category()    faults.Contention               how to retry
f.Unwrap()      the error From was given         the driver's full error

faults.CategoryOf(err)                          any store, no import of its module
```

Each store module exports an `*Error` type (in errors.go, since it exists only to report failures) and the `Err*` sentinels only it maps; sentinels for ideas several stores share live in `faults` (Decision 7). It's named `Error`, not `Fault`, because the repo's `errname` linter requires error types to end in `Error`, as `configvalidator.Error` does; the package name says what kind (`postgresfaults.Error`). The rest of this document calls a value of it a fault. An `*Error` matches its sentinel through an `Is` method and unwraps to the error it was built from, so `errors.AsType[*pgconn.PgError]` and `errors.Is(err, redis.Nil)` keep working on a fault.

Saif first asked for sentinels only, then for interfaces too, so a caller can see what kind of failure it was without matching every sentinel. The sentinels stay, as the constitution's documented-failure-mode rule wants; the category and code are the interface layer on top.

### 2. Categories, not a transient flag

`faults.Category` is a typed enum whose zero value is `Unknown`:

| Category | Meaning | Retry |
|---|---|---|
| Contention | Lost a race with another transaction or holder | Straight away, with jitter |
| Capacity | The server is out of connections, memory or another resource | Back off |
| Unavailable | The server is shutting down, starting, failing over or read-only | Reconnect, wait longer |
| Timeout | The server cut the statement off | The caller decides |
| Constraint | The call conflicts with the data already stored | Never |
| Input | The call's own values or shape are invalid | Never |
| Missing | What the call addressed doesn't exist: a key, table, queue, script | Never |
| Denied | Authentication or authorisation failed | Never |

`Category.Transient()` is true for the first four, meaning the same call may succeed later. `Category.String()` gives the lower-case name for logs.

A single `Transient() bool` was the alternative. Go deprecated `net.Error.Temporary()` in 1.18 because "temporary" had no clear meaning and most errors claiming it weren't retryable, and a bool can't tell a deadlock (retry now) from a broker shutting down (reconnect later). Saif chose categories.

### 3. One shared module for the vocabulary

A typed category needs one home, or `postgresfaults.Contention` and `mysqlfaults.Contention` are different types. `faults` holds only:

- `Category`, its constants, `String` and `Transient`;
- the sentinels two or more stores map, in its errors.go (Decision 7). `faults` never returns them itself; each store module's tests check the codes that match them, which is where they're returned;
- the interfaces `Categorizer` (`Category() faults.Category`) and `FaultCoder` (`FaultCode() string`);
- `CategoryOf(err) (Category, bool)` and `CodeOf(err) (string, bool)`, which find the outermost error in the chain implementing each interface.

It depends on nothing beyond the standard library, so the store modules' trees stay their driver plus `faults`. A sentinel moving between a store module and `faults`, when a second store comes to map it, is a breaking change to the store module; pre-1.0 that's a minor bump. Its constants are `Unknown`, `Contention`, `Capacity`, `Unavailable`, `Timeout`, `Constraint`, `Input`, `Missing` and `Denied`; the package name qualifies them (`faults.Contention`).

### 4. Method names stay clear of httpproblem's interfaces

A fault's code method is `FaultCode()`, not `Code()`. `httpproblem.From` takes a problem's code from the outermost error with a `Code() string` method, so a fault returned unhandled from a handler would otherwise publish `40P01` as the problem's code, a database detail reaching a client. No fault method is named `Code`, `StatusCode`, `Title`, `Detail`, `Type`, `Instance` or `Extensions`, so a fault contributes nothing to a problem: an unhandled one renders as a plain 500. Each module's tests check that an `*Error` satisfies none of seven local interfaces mirroring httpproblem's (`Code`, `StatusCode`, `Title`, `Detail`, `Type`, `Instance`, `Extensions`), so a rename can't bring the collision back. The driver errors in a fault's chain carry no such methods either (their codes and messages are struct fields), which the same tests check for the driver error they wrap.

### 5. From, and what passes through

Each store module has `From(err error) error`:

- nil gives nil;
- an error whose chain already holds an `*Error` from the same module is returned as it is, so calling `From` twice is harmless;
- a driver error with a mapped code, found anywhere in the chain with `errors.AsType`, or in Postgres and MySQL `sql.ErrNoRows` found with `errors.Is`, gives an `*Error` that unwraps to `err`;
- anything else is returned unchanged.

The fault replaces `err`'s message rather than adding to it, since `err`'s message is the driver's and carries values. Context a caller wrapped around the driver error before calling `From` is reachable through `Unwrap` but isn't in the message; the godoc says to call `From` where the call is made.

Each module also has `Code(err error) string`, the raw code of any driver error in the chain, mapped or not, or "" without one: the SQLSTATE, the MySQL error number, the Redis reply's code word (checked for code shape), or the AMQP reply code. The client modules' spans use it (Decision 9), and a caller can use it as a metric label.

`amqp/amqpfaults` also has `FromReturn(amqp.Return) error`. A return always means the message wasn't delivered, so it always gives an `*Error`: `ErrNoRoute` for 312, and for any other reply code a fault in `Unknown` that matches no sentinel. Its `Unwrap` is nil, since there's no error to wrap. go-rabbitmq's `Return` embeds `amqp.Return`, so a caller passes `r.Return`.

### 6. Messages carry no values

A fault's message is the sentinel's text and the code: `unique violation (SQLSTATE 23505)`, `deadlock (MySQL error 1213)`, `wrong type (WRONGTYPE)`, `not found (AMQP 404)`. This follows `add-data-clients`' decision to record only codes on spans: driver messages repeat values ("Duplicate entry 'alice@example.com'"), AMQP reasons name queues, and a fault is going to end up in logs.

The one addition is the Postgres constraint name, which is schema, not data: `unique violation (SQLSTATE 23505, constraint users_email_key)`, and `postgresfaults.Error.Constraint()` returns it. MySQL has no constraint method, since its constraint name is only in the message, after the duplicate value.

### 7. The mapped codes

A sentinel that two or more stores map lives in `faults` (written `faults.Err...` below), and every store's fault for that idea matches it, so a store-agnostic caller, such as an HTTP mapper turning a unique violation into a 409, imports `faults` alone. A sentinel only one store maps lives in that store's module. Saif chose shared sentinels in review over a copy per store with matching names, which would still have needed every store's import. Each table is a `switch` on the code, not a package-level map, so there's no package-level mutable state and the `exhaustive` linter checks every switch on `faults.Category`.

**Postgres**, by SQLSTATE:

| Sentinel | Code | Category |
|---|---|---|
| faults.ErrUniqueViolation | 23505 | Constraint |
| faults.ErrForeignKeyViolation | 23503 | Constraint |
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
| faults.ErrReadOnly | 25006 | Unavailable |
| faults.ErrTooManyConnections | 53300 | Capacity |
| faults.ErrNoRows | sql.ErrNoRows (pgx.ErrNoRows wraps it) | Missing |
| faults.ErrUndefinedTable | 42P01 | Missing |
| faults.ErrUndefinedColumn | 42703 | Missing |
| faults.ErrAccessDenied | 42501, 28P01 | Denied |

`sql.ErrNoRows` carries no SQLSTATE, so its fault's code is `NO_ROWS`, and `Code` gives none for it. It's mapped, in Postgres and MySQL alike, so "not found" classifies as Missing in every store, as `redis.Nil` does (Saif's choice in review); `errors.Is(err, sql.ErrNoRows)` still matches through `Unwrap`.

57014 is raised by `statement_timeout` and by an explicit cancel alike, so its sentinel is named for what Postgres reports, not for a timeout.

SQLSTATEs are grouped into classes by their first two characters, and Postgres documents them as stable. An unmapped code in class 08 (connection) other than 08P01, 22 (data), 23 (integrity), 28 (authorisation) or 53 (resources) gives a fault in that class's category (Unavailable, Input, Constraint, Denied, Capacity) that matches no sentinel, and whose message is the category's name and the code: `constraint (SQLSTATE 23000)`. Class 40 has no fallback: its retryable codes, 40001 and 40P01, are mapped, and 40003 (statement completion unknown) may have committed, so calling it Contention would invite a duplicate write. 08P01 is a protocol violation, a client bug, not a connection to retry.

MySQL errors carry a SQLSTATE too, but many unrelated errors share `HY000`, 1205 among them, so its class says nothing reliable; mysqlfaults maps listed numbers only.

**MySQL**, by error number:

| Sentinel | Number | Category |
|---|---|---|
| faults.ErrUniqueViolation | 1062 | Constraint |
| faults.ErrForeignKeyViolation | 1451, 1452 | Constraint |
| faults.ErrNotNullViolation | 1048 | Constraint |
| faults.ErrCheckViolation | 3819 | Constraint |
| faults.ErrInvalidValue | 1366 | Input |
| faults.ErrValueTooLong | 1406 | Input |
| faults.ErrValueOutOfRange | 1264 | Input |
| faults.ErrDeadlock | 1213 | Contention |
| ErrLockTimeout | 1205 | Contention |
| faults.ErrLockNotAvailable | 3572 | Contention |
| ErrStatementTimeout | 3024 | Timeout |
| faults.ErrShutdown | 1053 | Unavailable |
| faults.ErrReadOnly | 1836, and 1290 pending task 1.1 | Unavailable |
| faults.ErrTooManyConnections | 1040 | Capacity |
| faults.ErrNoRows | sql.ErrNoRows | Missing |
| faults.ErrUndefinedTable | 1146 | Missing |
| faults.ErrUndefinedColumn | 1054 | Missing |
| faults.ErrAccessDenied | 1044, 1045, 1142 | Denied |

1290 is "running with the --%s option", used for read-only and for other options such as `secure-file-priv`. Task 1.1 decides whether to map it only when the option is `read-only` or `super-read-only`, read from the message, or to leave it out. The review's recommendation is the former: that's the signal RDS and Aurora give after a failover, and an option name is configuration, not a value from the call.

**Redis**, by exact match on the reply's code word, the same word `Code` returns, so the mapping and the code spans record come from one parse. `HasErrorPrefix` isn't used: it's a raw prefix match, so `BUSY` would also match `BUSYGROUP` and `BUSYKEY`. go-redis's predicates aren't used either, since they fall back to matching any error's message, Redis or not (`IsAuthError` matches any message containing "unauthenticated"). The one reply with no specific code word, max clients (`ERR max number of clients reached`), is matched only after `errors.AsType[redis.Error]` succeeds, and its fault's code is `ERR`, the word `Code` returns. The "unauthenticated" reply `IsAuthError` also catches, sent when a password changes under an open connection, has no code word and passes through unmapped:

| Sentinel | Matches | Category |
|---|---|---|
| ErrNil | redis.Nil | Missing |
| ErrTxFailed | redis.TxFailedErr (a WATCH conflict) | Contention |
| ErrWrongType | WRONGTYPE | Constraint |
| ErrBusyGroup | BUSYGROUP | Constraint |
| ErrNoGroup | NOGROUP | Missing |
| ErrNoScript | NOSCRIPT | Missing |
| ErrExecAbort | EXECABORT | Input |
| ErrCrossSlot | CROSSSLOT | Input |
| ErrOutOfMemory | OOM | Capacity |
| ErrBusy | BUSY | Capacity |
| faults.ErrTooManyConnections | ERR max number of clients reached | Capacity |
| ErrLoading | LOADING | Unavailable |
| faults.ErrReadOnly | READONLY | Unavailable |
| ErrMasterDown | MASTERDOWN | Unavailable |
| ErrTryAgain | TRYAGAIN | Unavailable |
| ErrClusterDown | CLUSTERDOWN | Unavailable |
| faults.ErrAccessDenied | NOAUTH, WRONGPASS, NOPERM | Denied |

Any other `ERR` reply isn't mapped: it's the generic prefix for every kind of failure. `redis.Nil` and `redis.TxFailedErr` are client-side and carry no code word, so their faults' codes are `NIL`, go-redis's own name for a nil reply in its OTel recorder, and `TXFAILED`, while `Code`, which reports the server's reply word, gives none for them. Those two, `sql.ErrNoRows` (`NO_ROWS`) and `amqp.ErrClosed` (`CLOSED`) are the places a fault's code and `Code` differ, and each README says so. go-redis retries `MOVED` and `ASK` itself, so they're not mapped.

**AMQP**, by reply code:

| Sentinel | Code | Category |
|---|---|---|
| ErrConnectionForced | 320 | Unavailable |
| ErrInternalError | 541 | Unavailable |
| ErrClosed | amqp.ErrClosed | Unavailable |
| ErrResourceLocked | 405 | Contention |
| ErrResourceError | 506 | Capacity |
| ErrPreconditionFailed | 406 | Constraint |
| ErrContentTooLarge | 311 | Input |
| ErrNotFound | 404 | Missing |
| ErrInvalidPath | 402 | Missing |
| ErrNoRoute | 312, through FromReturn | Missing |
| faults.ErrAccessDenied | 403, 530 | Denied |

`amqp.ErrClosed` is matched by identity, not by its code 504, since a server's 504 means the client misused a channel. Its fault's code is `CLOSED`, so a log line never confuses it with a server's 504; `Code` still reports the raw 504 it carries, as the README says.

RabbitMQ also sends 406 for an unknown delivery tag (a consumer bug) and for a delivery acknowledgement timeout. `ErrPreconditionFailed` stays Constraint, since the same call won't succeed; a consumer that sees one after an ack timeout reopens its channel by context, which the consumer change decides. The protocol errors (501 to 505, 540) are client bugs and aren't mapped. 313 (no consumers) comes only from the `immediate` flag, which RabbitMQ doesn't support.

### 8. Plain functions, no Module

The store modules and `faults` own no state and wire nothing: shape 4, plain functions. They have no Module, no Config and no runner.

### 9. The clients read codes through their faults module

`postgresclient`, `mysqlclient` and `redisclient` replace their own code extraction in `spanerrors.go` with their faults module's `Code`, so a code is parsed in one place per store, and redisclient's code-shape check moves into `redisfaults`. What spans record doesn't change. The constitution says a module doesn't import a sibling just to integrate with it; this isn't integration, since the client exposes nothing new, but it does add a dependency and a release tier. The alternative, keeping the copies, leaves two parsers per store to drift apart.

Each client module also gets an integration test (testcontainers, skipped under `-short`, as its other integration tests are) showing a real failure through the client classifies: a duplicate key insert gives `ErrUniqueViolation` in Postgres and MySQL, and a GET on a hash key gives `ErrWrongType` in Redis. The containers are already in those modules, so the faults modules carry no testcontainers dependency.

### Dependencies

| Module | Requires | Why |
|---|---|---|
| faults | nothing | the shared vocabulary |
| postgres/postgresfaults | faults, github.com/jackc/pgx/v5 | pgconn.PgError; same version as postgresclient |
| mysql/mysqlfaults | faults, github.com/go-sql-driver/mysql | mysql.MySQLError; same version as mysqlclient |
| redis/redisfaults | faults, github.com/redis/go-redis/v9 | redis.Nil, redis.TxFailedErr and redis.Error; same version as redisclient |
| amqp/amqpfaults | faults, github.com/rabbitmq/amqp091-go | amqp.Error, amqp.Return, reply-code constants; v1.12.0, the version go-rabbitmq requires, so amqpfaults never raises amqpclient's |

No hand-rolled code replaces a library here: the constants are the drivers' where they export them (amqp091's reply codes, go-redis's `redis.Nil` and `redis.TxFailedErr`). `jackc/pgerrcode` would supply the SQLSTATE constants, but for the codes and classes above a dependency adds nothing over string literals beside their names. go-sql-driver exports no error-number constants.

## Risks / Trade-offs

- [A driver changes the code it reports for a failure] → unit tests build the driver's error types directly, and the client modules' integration tests (Decision 9) catch a change against a real server.
- [A caller calls `From` after wrapping the driver error] → the wrapped context is in the chain but not the message; the godoc says to call `From` at the call site.
- [A category is wrong for a caller's situation, such as a Timeout it shouldn't retry] → the sentinel and the code are still there to override it; `Transient` is a default, not a policy.
- [Three release tiers for one change] → `faults`, then the four store modules, then the clients; Migration Plan.

## Migration Plan

New modules plus internal changes; nothing breaks. Siblings must be published before a go.mod requires them, so the change merges in three pull requests, one per tier:

1. `faults`.
2. `postgres/postgresfaults`, `mysql/mysqlfaults`, `redis/redisfaults` and `amqp/amqpfaults`, requiring the published `faults`.
3. `postgresclient`, `mysqlclient` and `redisclient`, requiring the published store modules.

The publisher and consumer changes after `add-amqpclient` require the published `amqpfaults`.

## Rollup at archive

Durable rationale for a new `docs/faults.md`, linked from the root README: the three layers, the category definitions and why categories beat a transient flag, why messages carry no values, why no method is named `Code`, and why translation is explicit rather than inside the clients.

## Decided during implementation

(Filled in by task 1.1 and the implementation.)
