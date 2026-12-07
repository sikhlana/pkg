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
| ErrIdleTimeout | 57P05, 25P03 | Unavailable |
| faults.ErrReadOnly | 25006 | Unavailable |
| faults.ErrTooManyConnections | 53300 | Capacity |
| faults.ErrNoRows | sql.ErrNoRows (pgx.ErrNoRows wraps it) | Missing |
| faults.ErrUndefinedTable | 42P01 | Missing |
| faults.ErrUndefinedColumn | 42703 | Missing |
| faults.ErrAccessDenied | 42501, 28P01, 28000 | Denied |

`sql.ErrNoRows` carries no SQLSTATE, so its fault's code is `NO_ROWS`, and `Code` gives none for it. It's mapped, in Postgres and MySQL alike, so "not found" classifies as Missing in every store, as `redis.Nil` does (Saif's choice in review); `errors.Is(err, sql.ErrNoRows)` still matches through `Unwrap`.

57014 is raised by `statement_timeout` and by an explicit cancel alike, so its sentinel is named for what Postgres reports, not for a timeout.

SQLSTATEs are grouped into classes by their first two characters, and Postgres documents them as stable. An unmapped code in class 08 (connection) other than 08007 and 08P01, 22 (data), 23 (integrity), 28 (authorisation) or 53 (resources) other than 53400 gives a fault in that class's category (Unavailable, Input, Constraint, Denied, Capacity) that matches no sentinel, and whose message is the category's name and the code: `constraint (SQLSTATE 23000)`. Class 40 has no fallback: its retryable codes, 40001 and 40P01, are mapped, and 40003 (statement completion unknown) may have committed, so calling it Contention would invite a duplicate write. 08007 (transaction resolution unknown) is excluded for the same reason. 08P01 is a protocol violation, a client bug, not a connection to retry. 53400 (configuration limit exceeded, such as `temp_file_limit`) is a limit the same statement hits every time, so it isn't Capacity (Review fixes, round 4).

MySQL errors carry a SQLSTATE too, but many unrelated errors share `HY000`, 1205 among them, so its class says nothing reliable; mysqlfaults maps listed numbers only.

**MySQL**, by error number:

| Sentinel | Number | Category |
|---|---|---|
| faults.ErrUniqueViolation | 1062 | Constraint |
| faults.ErrForeignKeyViolation | 1451, 1452, 1216, 1217 | Constraint |
| faults.ErrNotNullViolation | 1048, 1364 | Constraint |
| faults.ErrCheckViolation | 3819 | Constraint |
| faults.ErrInvalidValue | 1366, 1292, 1265 | Input |
| faults.ErrValueTooLong | 1406 | Input |
| faults.ErrValueOutOfRange | 1264 | Input |
| faults.ErrDeadlock | 1213 | Contention |
| faults.ErrLockNotAvailable | 1205, 3572 | Contention |
| ErrStatementTimeout | 3024 | Timeout |
| faults.ErrShutdown | 1053 | Unavailable |
| faults.ErrReadOnly | 1836, and 1290 for --read-only or --super-read-only | Unavailable |
| faults.ErrTooManyConnections | 1040 | Capacity |
| faults.ErrNoRows | sql.ErrNoRows | Missing |
| faults.ErrUndefinedTable | 1146 | Missing |
| faults.ErrUndefinedColumn | 1054 | Missing |
| faults.ErrAccessDenied | 1044, 1045, 1142, 1143, 1227, 1698, 3118 | Denied |

1290 is "running with the --%s option", used for read-only and for other options such as `secure-file-priv`. Task 1.1 decides whether to map it only when the option is `read-only` or `super-read-only`, read from the message, or to leave it out. The review's recommendation is the former: that's the signal RDS and Aurora give after a failover, and an option name is configuration, not a value from the call. Task 1.1 chose it, matching the option's token alone (`--read-only` or `--super-read-only`), since the rest of the message follows the server's `lc_messages` (Review fixes, round 1, item 3).

1205 (lock wait timeout) and 3572 (NOWAIT) both match `faults.ErrLockNotAvailable`, as Postgres's 55P03 does for `lock_timeout` and NOWAIT alike, so a lock that couldn't be taken matches one sentinel in both stores; the fault's code tells MySQL's two apart. 1216 and 1217 are MySQL's foreign key errors for a user who can't see the parent table's details, in place of 1452 and 1451.

1364 (ER_NO_DEFAULT_FOR_FIELD), strict mode's usual NOT NULL failure, matches `faults.ErrNotNullViolation`; 1292 (an incorrect date or time value) and 1265 (data truncated, such as an invalid enum value) match `faults.ErrInvalidValue` (Review fixes, round 2, item 1).

Postgres raises 25006 for a write sent to a read-only server, the failover case that makes it Unavailable, and also for a write inside a transaction the client opened READ ONLY, a client bug no retry fixes; the mapping stays, and the godoc and README say retry loops should cap their attempts.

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
| ErrNoReplicas | NOREPLICAS | Unavailable |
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
| ErrContentTooLarge | 311, from brokers other than RabbitMQ | Input |
| ErrNotFound | 404 | Missing |
| ErrInvalidPath | 402, from brokers other than RabbitMQ | Missing |
| ErrNoRoute | 312, through FromReturn | Missing |
| faults.ErrAccessDenied | 403, 530 | Denied |

`amqp.ErrClosed` is matched by identity, not by its code 504, since a server's 504 means the client misused a channel. Its fault's code is `CLOSED`, so a log line never confuses it with a server's 504; `Code` still reports the raw 504 it carries, as the README says.

RabbitMQ also sends 406 for an unknown delivery tag (a consumer bug) and for a delivery acknowledgement timeout. `ErrPreconditionFailed` stays Constraint, since the same call won't succeed; a consumer that sees one after an ack timeout reopens its channel by context, which the consumer change decides. The protocol errors (501 to 505, 540) are client bugs and aren't mapped. 313 (no consumers) comes only from the `immediate` flag, which RabbitMQ doesn't support. RabbitMQ refuses a connection to a missing virtual host with 530, not allowed (`rabbit_reader:is_over_vhost_connection_limit` raises `not_allowed, "vhost ~ts not found"`), so on RabbitMQ that's `faults.ErrAccessDenied`, Denied; 402 is mapped for brokers that send it. Likewise RabbitMQ closes the channel with 406 for a message over `max_message_size` (`rabbit_channel.erl`'s `check_msg_size` raises `precondition_failed`), so on RabbitMQ an oversized message is `ErrPreconditionFailed`, Constraint; 311 is mapped for brokers that send it.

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
| amqp/amqpfaults | faults, github.com/rabbitmq/amqp091-go | amqp.Error, amqp.Return, reply-code constants; v1.14.0, the version amqpclient requires, so amqpfaults never raises it (see Decided during implementation) |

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

Task 1.1, checked on 2026-12-07 against the module cache and the servers' own sources:

- Postgres: every mapped SQLSTATE and class matches `src/backend/utils/errcodes.txt` (23505 unique_violation, 23503 foreign_key_violation, 23502 not_null_violation, 23514 check_violation, 23P01 exclusion_violation, 22P02 invalid_text_representation, 22001 string_data_right_truncation, 22003 numeric_value_out_of_range, 40001 serialization_failure, 40P01 deadlock_detected, 40003 statement_completion_unknown, 55P03 lock_not_available, 57014 query_canceled, 57P01 admin_shutdown, 57P02 crash_shutdown, 57P03 cannot_connect_now, 25006 read_only_sql_transaction, 53300 too_many_connections, 42P01 undefined_table, 42703 undefined_column, 42501 insufficient_privilege, 28P01 invalid_password, 08P01 protocol_violation; classes 08 connection, 22 data, 23 integrity, 28 authorisation, 40 rollback, 53 resources). pgx v5.13.0's `*pgconn.PgError` has `Code` and `ConstraintName` fields and only `Error` and `SQLState` methods; `pgx.ErrNoRows` is a proxy error that unwraps to `sql.ErrNoRows`.
- MySQL: every mapped number matches `share/messages_to_clients.txt` (1040 ER_CON_COUNT_ERROR, 1044 ER_DBACCESS_DENIED_ERROR, 1045 ER_ACCESS_DENIED_ERROR, 1048 ER_BAD_NULL_ERROR, 1053 ER_SERVER_SHUTDOWN, 1054 ER_BAD_FIELD_ERROR, 1062 ER_DUP_ENTRY, 1142 ER_TABLEACCESS_DENIED_ERROR, 1146 ER_NO_SUCH_TABLE, 1205 ER_LOCK_WAIT_TIMEOUT, 1213 ER_LOCK_DEADLOCK, 1264 ER_WARN_DATA_OUT_OF_RANGE, 1290 ER_OPTION_PREVENTS_STATEMENT, 1366 ER_TRUNCATED_WRONG_VALUE_FOR_FIELD, 1406 ER_DATA_TOO_LONG, 1451 ER_ROW_IS_REFERENCED_2, 1452 ER_NO_REFERENCED_ROW_2, 1836 ER_READ_ONLY_MODE, 3024 ER_QUERY_TIMEOUT, 3572 ER_LOCK_NOWAIT, 3819 ER_CHECK_CONSTRAINT_VIOLATED). go-sql-driver/mysql v1.11.0's `*mysql.MySQLError` has `Number`, `SQLState` and `Message` fields and only `Error` and `Is` methods.
- 1290's text is "The MySQL server is running with the %s option so it cannot execute this statement"; the server passes the option with its dashes (`--read-only`, `--super-read-only`, and on older servers `--read-only (super)`), and other options such as `--skip-grant-tables` and `--secure-file-priv` use the same number. Decided: map 1290 to `faults.ErrReadOnly` only when the message names the `--read-only` or `--super-read-only` option, as the review recommended, matching the option token alone since the rest of the message is localised (Review fixes, round 1, item 3); any other 1290 passes through.
- go-redis v9.24.1: `redis.Nil` (`"redis: nil"`) and `redis.TxFailedErr` (`"redis: transaction failed"`) are both `proto.RedisError` constants, so each satisfies `redis.Error` itself. redisfaults matches them by identity before parsing a code word; their first word, `redis:`, isn't code-shaped, so `Code` gives none for them either way. Every reply go-redis parses, typed (`*proto.LoadingError`, `*proto.MaxClientsError`, ...) or not, keeps the server's full reply as its message, so the code word is the message's first word.
- The max clients reply comes in two forms: `ERR max number of clients reached` and, from a cluster node, `ERR max number of clients + cluster connections reached`; go-redis matches the shared prefix `ERR max number of clients`. redisfaults does the same, after `errors.AsType[redis.Error]` succeeds and the code word is `ERR`.
- `proto.RedisError` is internal, so the tests build a reply with a local string type that has `Error` and `RedisError` methods, which satisfies `redis.Error` as go-redis's own reply types do.
- amqp091-go v1.12.0 exports the reply-code constants (`ContentTooLarge` 311, `NoRoute` 312, `ConnectionForced` 320, `InvalidPath` 402, `AccessRefused` 403, `NotFound` 404, `ResourceLocked` 405, `PreconditionFailed` 406, `ChannelError` 504, `ResourceError` 506, `NotAllowed` 530, `InternalError` 541) and `ErrClosed`, an `*amqp.Error` with code `ChannelError` (504). `*amqp.Error`'s methods are `Error`, `Recoverable`, `Temporary` and `GoString`.
- go-rabbitmq v0.16.1's `Return` is `struct{ amqp.Return }`, and its go.mod requires amqp091-go v1.12.0. amqpclient itself requires v1.14.0, above amqpfaults' v1.12.0, so amqpfaults never raises it. (amqpfaults moved to v1.14.0 below.)

Later in implementation:

- amqp091-go moves from v1.12.0 to v1.14.0. v1.12.0 carries GO-2026-6372 (broker-controlled oversized payload, fixed in v1.13.0), which govulncheck reports as reachable from amqpfaults when run with `GOWORK=off`, as CI runs it. v1.12.0 was picked so amqpfaults would never raise amqpclient's requirement; amqpclient has since merged requiring v1.14.0, so v1.14.0 keeps that rule and fixes the vulnerability. Its error type, `ErrClosed`, `Return` and reply-code constants are the same as v1.12.0's.
- Task 7's lead-in said go.work resolves an unpublished sibling locally. It doesn't: a workspace still reads the go.mod of the version a module requires, so with the store modules requiring `faults v0.1.0` before it's published, every go command under the committed go.work fails with `unknown revision faults/v0.1.0`. The committed go.work gets no replace lines. The branch was verified with an uncommitted `.scratch/2026-12-07-add-faults/go.work` that lists the same modules plus `replace <module> v0.1.0 => <dir>` for each unpublished faults module, and `go mod tidy` was checked on a copy of each module with its unpublished siblings replaced by their directories.
- The branch spans three release tiers, so it merges as one pull request per tier, each ticking its own tasks, as `add-configvalue` did; tasks whose check needs a release stay open until it exists:
  - PR 1, faults: `faults/`, its line in `go.work`, its root README row, and `openspec/changes/add-faults/` with 1.1, 2.x and 8.1 ticked.
  - PR 2, after faults v0.1.0 is published: the four store modules, their `go.work` lines and root README rows; `go mod tidy` in each adds faults' go.sum lines and closes 3.1, 4.1, 5.1 and 6.1, with 3.x to 6.x and 8.2 to 8.5 ticked.
  - PR 3, after the store modules are published: the three clients, with `go mod tidy` adding the faults modules' go.sum lines, ticking 7.x and 8.6 to 8.9, then archiving the change.

## Review fixes (round 1, 2026-12-07)

1. A lock that couldn't be taken matched `faults.ErrLockNotAvailable` in Postgres (55P03, raised for NOWAIT and `lock_timeout` alike) but `mysqlfaults.ErrLockTimeout` for MySQL's 1205, breaking "Failures several stores share match one sentinel". `mysqlfaults.ErrLockTimeout` is removed; 1205 and 3572 both match `faults.ErrLockNotAvailable`, whose godoc and README rows now cover a NOWAIT refusal and a timed-out wait, and the fault's code tells them apart. The mysqlfaults spec's lock wait scenario and the faults spec (a new "A lock that couldn't be taken in either database" scenario) are updated; the MySQL table above and both READMEs too.
2. MySQL's 1216 (ER_NO_REFERENCED_ROW) and 1217 (ER_ROW_IS_REFERENCED), returned in place of 1452 and 1451 when the user can't see the parent table's details, map to `faults.ErrForeignKeyViolation`, Constraint; checked against `share/messages_to_clients.txt`. Added to the table test, the READMEs and the MySQL table above.
3. 1290's read-only check matched the English "with the", so a server with a non-English `lc_messages` never classified it. It now matches the option token alone, `--read-only` or `--super-read-only`; tests cover a German message and the older `--read-only (super)` form.
4. RabbitMQ refuses a connection to a missing virtual host with 530, not allowed ("vhost ~ts not found", in `rabbit_reader.erl`'s `is_over_vhost_connection_limit`, checked on rabbitmq-server main), not 402. `ErrInvalidPath`'s godoc and README row say so, and that 402 comes from other brokers; the mapping is unchanged.
5. faults README's retry example retried Timeout with backoff, against Timeout's godoc; it now returns on Timeout first.
6. redisfaults README's prose said "or on anything transient" over code that retries on contention only; the prose now says contention.
7. Postgres's 25006 also covers a write inside a client-opened READ ONLY transaction, which no retry fixes; the mapping's comment and the README row say so and that retry loops should cap attempts. The mapping is unchanged.

## Review fixes (round 2, 2026-12-07)

1. MySQL 1364 (ER_NO_DEFAULT_FOR_FIELD), strict mode's NOT NULL failure for an insert omitting a column with no default, maps to `faults.ErrNotNullViolation`, Constraint; 1292 (ER_TRUNCATED_WRONG_VALUE, which MySQL also sends as "Incorrect datetime value: ... for column") and 1265 (WARN_DATA_TRUNCATED, raised as an error in strict mode) map to `faults.ErrInvalidValue`, Input. Numbers checked against `share/messages_to_clients.txt`. Added table-test rows, a test that each fault's message drops the value, both README tables and the MySQL table above.
2. The postgresclient and redisclient integration tests' "no value in the message" checks couldn't fail. postgresclient now asserts the raw `*pgconn.PgError`'s Detail holds the address and that the fault's message holds neither the Detail nor the driver's message; redisclient asserts the raw reply carries text beyond its code word and that the fault's message doesn't contain it.
3. `amqpfaults.ErrResourceError`'s godoc and README row no longer cite running out of channels: amqp091-go raises `amqp.ErrChannelMax`, a client-side `*amqp.Error` with code 504, for that, and From passes it through, which the README now says and a pass-through test checks. 506 is the broker's own resource error.
4. `postgresfaults.ErrQueryCanceled`: checked against pgx v5.13.0. With pgx's default context handling (`DeadlineContextWatcherHandler`, which postgresclient doesn't override), a caller's own cancelled or expired context interrupts the read and comes back as a context error (`normalizeTimeoutError`), which From passes through; only a pool configured with `CancelRequestContextWatcherHandler` sends a cancel request and gets the server's 57014 for the caller's own deadline. The godoc and README row say so and tell callers to check `ctx.Err()` before retrying a Timeout fault.
5. The task 1.1 finding on 1290 now says the option token alone is matched, pointing at round 1, item 3.
6. Task 1.1 notes that amqpfaults' amqp091-go pin moved to v1.14.0.

## Review fixes (round 3, 2026-12-07)

1. The clients' VERSION bumps were below the release floor. gorelease's `requirementsChanged` (cmd/gorelease/report.go) is true when a requirement is added, not only when one is raised a minor or the go directive goes up, and `suggestReleaseVersion` then asks for a minor. Each client adds requirements on its faults module and faults, so postgresclient, mysqlclient and redisclient go to 0.2.0, and tasks 7.1 to 7.3 say why. The earlier "stays at patch" reasoning came from tools/release/README.md, which mentions only raised minors and the go directive; that README is left for Saif.
2. RabbitMQ reports an oversized message as 406, precondition failed (`check_msg_size` in `rabbit_channel.erl`, checked on rabbitmq-server main), never 311. `ErrContentTooLarge`'s godoc and README row say so and that 311 comes from other brokers; the mapping is unchanged.
3. Postgres 28000 (invalid_authorization_specification: a pg_hba rejection, a NOLOGIN role, a failed certificate login) got Denied from the class fallback but matched no sentinel, while MySQL's failed login matches `faults.ErrAccessDenied`. It now maps to `faults.ErrAccessDenied` with 42501 and 28P01; the class fallback test uses an unmapped class-28 code instead.
4. MySQL 1143 (ER_COLUMNACCESS_DENIED_ERROR), 1227 (ER_SPECIFIC_ACCESS_DENIED_ERROR), 1698 (ER_ACCESS_DENIED_NO_PASSWORD_ERROR) and 3118 (ER_ACCOUNT_HAS_BEEN_LOCKED), checked against `share/messages_to_clients.txt`, map to `faults.ErrAccessDenied`, Denied.
5. Postgres 57P05 (idle_session_timeout) and 25P03 (idle_in_transaction_session_timeout), checked against errcodes.txt, map to a new `postgresfaults.ErrIdleTimeout`, Unavailable; its godoc says that after 25P03 the transaction is lost and must be retried whole. 57P04 (database dropped) stays unmapped.
6. Redis NOREPLICAS (min-replicas-to-write not met; go-redis parses it as `NoReplicasError`) maps to a new `redisfaults.ErrNoReplicas`, Unavailable.

## Review fixes (round 4, 2026-12-07)

1. Postgres 08007 (transaction_resolution_unknown) took Unavailable from the class-08 fallback, though the commit may have happened, the reason class 40 has none. It's excluded beside 08P01 and passes through; a pass-through test covers it.
2. Postgres 53400 (configuration_limit_exceeded, such as `temp_file_limit`) took Capacity from the class-53 fallback, though the same statement hits the same limit every time. It's excluded and passes through; a pass-through test covers it.
3. mysqlclient's integration test now asserts the raw driver error holds the duplicate address before checking the fault's message drops it, as round 2 did for postgresclient and redisclient.

Both codes checked against errcodes.txt; the README class table and the class-fallback paragraph above are updated.

## Review fixes (round 5, 2026-12-07)

1. postgresfaults' From godoc and spec now name the class fallback's exclusions, class 08 except 08007 and 08P01 and class 53 except 53400, and the spec gains a "Transaction resolution unknown" scenario for 08007, which the existing pass-through test covers.
2. Contention's godoc and README row, `faults.ErrDeadlock`'s and `faults.ErrLockNotAvailable`'s godoc and README rows, and the README's retry example say the unit to retry is the whole transaction, not the failed statement, since the server may already have rolled it back (a MySQL 1213 has). Docs only.
3. `amqpfaults.ErrResourceLocked`'s godoc and README row say 405 holds until the connection owning the exclusive queue closes, so a caller backs off rather than retrying straight away, despite the Contention category. Docs only, no mapping change.


## What actually happened (archived 2026-12-07)

- Released in three tiers as planned: #91 faults 0.1.0; #92 postgresfaults, mysqlfaults, redisfaults and amqpfaults 0.1.0; the third pull request moved postgresclient, mysqlclient and redisclient to 0.2.0 and archived this change.
- #91's Release run failed on a GitHub 502 while creating the faults/v0.1.0 release; a re-run of the failed job published it.
- Tidying the clients in the third tier hit sum.golang.org's cached "not found" for the store tags, looked up before they existed; the go.sum lines were computed with `GONOSUMDB=go.saifmahmud.name`, and the hashes don't depend on where a module is fetched from.
- Deviations from the design, each recorded above: amqp091-go v1.14.0 rather than v1.12.0 (GO-2026-6372); clients at 0.2.0 rather than 0.1.1 (gorelease asks for a minor bump when a requirement is added); `mysqlfaults.ErrLockTimeout` removed in favour of the shared `faults.ErrLockNotAvailable`; MySQL 1290 read-only only for the two options; more codes mapped than the first tables (Review fixes, rounds 1 to 3); 08007 and 53400 excluded from the Postgres class fallback.
- The docs/faults.md rollup is linked from the root README rather than from module READMEs, so no released module needed a bump for a link.
- Open follow-ups: tools/release/README.md says the release floor rises only for a raised requirement minor or go directive, but gorelease also raises it for an added requirement (Review fixes, round 3, item 1); left for Saif.
