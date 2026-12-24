# Design

## Context

See proposal.md for why. What shapes the approach:

- **goose v3.30.2** has a `Provider` type that keeps no global state: it takes a dialect, a `*sql.DB` and an `fs.FS`.
  How it behaves decides much of the design. The points below were run against v3.30.2 on 2026-12-23, on SQLite,
  Postgres 17 and MySQL 8.4:
  - One version table can't hold two independent sets: a file older than the newest applied version fails the run
    ("missing (out-of-order)"), and two files with one version fail before it starts. A table per set
    (`WithTableName`) works.
  - It reads only the top level of the file system, and skips a `.sql` file with no version number without an error.
  - It parses files only when a run needs them, but parses every pending one before applying the first.
  - `Up` first checks for pending files without the lock, creating the version table if it's missing, and returns when
    there are none. It takes the lock only when there's something to apply, then lists again under it.
  - Given a session locker, it takes the lock, reads the history and runs the SQL on one connection, `NO TRANSACTION`
    files included. Taking a lock on a separate connection around goose hangs on a pool of one.
  - A file that fails half way is rolled back on Postgres. MySQL commits each DDL statement as it runs, so the
    statements before the failure stay. Neither records the version.
  - Its verbose log prints every SQL statement.
  - It imports no database driver; it adds `mfridman/interpolate`, `go.uber.org/multierr` and `golang.org/x/sync` to a
    build.
- **kernelrun** (0.7.0) runs one-shot runners: the app stops when the runner returns, and an interrupted one fails with
  `ErrInterrupted`.
- **mysqlclient** pools are a `*sql.DB`. A **postgresclient** pool is a `*pgxpool.Pool`, which pgx's
  `stdlib.OpenDBFromPool` wraps as one.

## Goals / Non-Goals

**Goals:**

- One runner for a fixed database, for several, and for a list found at run time, with one set of checks, one lock and
  one error shape.
- A library can ship migrations without importing this module or goose.
- A database goose already migrates can move to this module without touching its history, when its version table has a
  plain lowercase name (Decision 3).
- goose stays out of the exported API, so its types can change without breaking consumers.

**Non-Goals:**

- Down migrations as a command or a method. Files may carry a Down section for goose's own CLI. Production rolls
  forward.
- Marking a database whose tables predate its migrations as migrated.
- Migrations written in Go.
- Applying files out of version order.
- Creating databases, users or extensions outside the migration files.
- Migrating several databases in parallel.
- Checking what a file says beyond what goose parses. An app with rules of its own (one statement per file, a name
  format) checks them in its own test.
- A consumer-facing double: apps test migrations against a real database.

## Decisions

### 1. A singleton Migrator whose methods take the database

`var Module = wiring.Singleton(New)` provides one `*Migrator`; `New(s Settings, p Params) (*Migrator, error)` builds it
without fx too. `Params` embeds `fx.In` and holds `Logger *slog.Logger`, `TracerProvider trace.TracerProvider` and
`MeterProvider metric.MeterProvider`, each optional.

- `Up(ctx context.Context, db *sql.DB, set Set) (Result, error)` applies one set to one database.
- `UpAll(ctx context.Context, databases []Database) error` applies databases fixed at wiring time (Decision 7).
- `UpEach(ctx context.Context, sets []Set, targets []Target) (Summary, error)` applies databases found at run time
  (Decision 8).
- `Versions(ctx context.Context, db *sql.DB, set Set) (Versions, error)` reads (Decision 10).

The Migrator holds no database. A serving command that migrates one tenant on request, or reads versions for a
readiness check, then builds nothing it doesn't use.

There's no `Config`. The sets and dialects are what code relies on, and the lock wait is tuning that's the same
everywhere, so all of it is developer wiring by the constitution's test.

Alternatives: a constructor per database, as goose's Provider is (one per tenant, thrown away after use, with the
settings repeated); a Provider function type (nothing here is configured per instance).

### 2. A set is a plain value over a function returning an fs.FS

```go
type Set struct {
	Name    string                // names it in errors, logs, metrics and its version table
	Dialect Dialect               // Postgres, MySQL, SQLite, or any other goose dialect name
	Files   func() (fs.FS, error) // the .sql files, at its top level
	Table   string                // the version table; empty means one named after the set
}
```

A function returning an `fs.FS` is the whole contract for a package that ships migrations. An embedded folder keeps its
own name in the file system, and `fs.Sub` takes it off and returns exactly the field's type, so a library needs one
line and the app never learns how the library lays out its folders:

```go
//go:embed migrations/*.sql
var files embed.FS

func Migrations() (fs.FS, error) { return fs.Sub(files, "migrations") }
```

The package imports nothing new. The app names the set, says which dialect it is and lists it where it should run:
`{Name: "outbox", Dialect: migrate.Postgres, Files: outbox.Migrations}`. A folder on disk is a function returning
`os.DirFS(dir), nil`.

`Files` is called once per call to `Check`, `Up`, `UpAll` or `UpEach`, and its error comes back naming the set. A nil
`Files` fails with `ErrNoMigrations`.

`Dialect` is a string type of this module with constants for the three common databases. Any other value is passed to
goose, which knows more (`tidb`, `mssql`, `clickhouse`), and one goose doesn't know fails with `ErrUnknownDialect`. The
SQL itself isn't portable, so a library supporting two databases exports two file systems.

Alternatives considered:

- A group that libraries' Modules contribute sets to, with the app choosing by name. Rejected: a library would import
  this module, and so goose, to offer a few files, and a set nobody picked needs a rule of its own. A value listed in a
  slice is checked by the compiler.
- An interface for sources. Rejected: `fs.FS` is already that interface, and the standard library, `embed` and
  third-party stores implement it.
- `Files fs.FS` with a `Dir` naming the folder in it. Rejected: the app would have to know a library's folder names,
  and `fs.Sub`'s error doesn't fit in a struct literal, which only a second field would work around.
- `Files any`, taking a function with or without an error and checked by reflection. Rejected: the compiler already
  checks a typed field, where writing `outbox.Migrations()` for `outbox.Migrations` would only fail at startup. A
  function with nothing to report returns nil.

### 3. A version table per set

`Table` empty means `goose_db_version_<name>`, with `-` in the name turned into `_`. `DefaultTable` is goose's own
`goose_db_version`, which a set names to continue an existing history.

- The derived name is the default, rather than goose's, because the mistake it allows is loud. A set that should have
  named `DefaultTable` replays its first file and fails on a table that exists. A library's set falling into the app's
  table by default would mix two histories.
- A set's name is therefore permanent once it has run: renaming it starts a new history. The README says so beside the
  field, and says to set `Table` when a set must be renamed.
- goose writes the table name into its SQL unquoted, so `Table` is limited to lowercase letters, digits and `_`, not
  starting with a digit, at most 63 bytes, Postgres's limit; anything else fails with `ErrInvalidTable`. goose itself
  also takes `schema.table` and mixed-case names. A service using one renames the table or sets the connection's schema
  before moving, and the README's part on moving says so. A set's name follows fxwiring's name rule and is at most 46
  bytes, so the derived table fits; anything else fails with `ErrInvalidName`.
- Sets given to one database must differ in name and table, compared after the default is applied, so `a-b` and `a_b`
  clash too. They fail with `ErrDuplicateSet`, naming both.

### 4. Files are checked before a database is used

`Set.Check() error` (value receiver) does everything that needs no database, and every method and the runner call it
first. It walks the file system `Files` returns and gives every problem joined, each naming its path:

- `ErrInvalidFile` for:
  - a file at the top level whose extension is `.sql` in any case but that goose would skip, decided by goose's own
    `NumericComponent` and its case-sensitive `*.sql` pattern, so the check and goose can't disagree about names;
  - a `.sql` file in a subfolder, which is also what an embedded folder without `fs.Sub` looks like, so the error
    suggests it; an app that keeps subfolders returns an `fs.FS` that presents them as one folder;
  - a `.go` file with a version, which goose would refuse later as unregistered;
- `ErrDuplicateVersion` for each file sharing a version;
- `ErrNoMigrations` when there are no files to run. A wrong folder looks exactly like this, so it isn't a success;
- the name, table and dialect errors of Decisions 2 and 3.

Other files, such as a README or `.gitkeep`, are left alone, and so are hidden folders (a name starting with `.`). A
folder mounted from a Kubernetes ConfigMap keeps the real files in one, `..<timestamp>`, with a link to each beside it.
goose runs such a folder correctly, so refusing it would rule out the usual way to supply a folder from config.

It doesn't parse the SQL. goose's parser is internal, and goose parses every pending file before it applies the first,
so a malformed file fails its run with nothing applied. A second parser here could disagree with goose's.

### 5. One goose Provider per run

`Up` builds a `goose.Provider` for the call with:

- `WithDisableGlobalRegistry(true)`, so a Go migration registered by some package's `init` never runs;
- `WithTableName` with the set's table;
- `WithSessionLocker` with Decision 6's adapter;
- `WithSlog` and `WithVerbose(true)` with Decision 11's filtering handler.

**The version table is created under the lock.** Left alone, goose creates it before locking, and MySQL commits the
`CREATE TABLE` before the row for version 0 is inserted. A second runner starting in between sees a table without that
row, takes the lock and fails ("missing zero version migration"). So `Up` first asks goose's store whether the table
exists, as `Versions` does (Decision 10), and when it doesn't, calls the Provider's `GetDBVersion`, which takes the lock
before creating it. A database whose table exists pays one extra query and still doesn't wait for the lock. On a dialect
where goose can't look up a table, creation is left to goose, which retries.

Building a Provider lists the folder and reads no file, so doing it per tenant costs little. goose's package-level
functions, which keep global state, aren't used.

**Environment variables in files.** A file that says `-- +goose ENVSUB ON` has goose replace `${NAME}` from the process's
environment. It's allowed: the file's author asks for it, and goose has no option to turn it off. This module reads no
environment itself, for its own settings or anything else, so the constitution's rule that config comes through
configloader stands. The README explains it, and warns that such a file means different SQL in different places and that
a failed run's error can show the value filled in. An app that doesn't want it refuses the line in its own test, as it
would any rule about what a file says.

**Dependency: `github.com/pressly/goose/v3` v3.30.2.** Splitting SQL into statements (dollar quoting, `StatementBegin`
blocks, comments), per-dialect version tables and transactions per file are fiddly and solved. Against
`golang-migrate`, goose records every applied version rather than only the latest, so a missed file is noticed, and it
rolls back a failed file where the database can, where golang-migrate marks the database dirty until someone clears it
by hand. goose also takes any `*sql.DB`, where golang-migrate needs a driver package per database.

### 6. A lock in the database, taken by trying

```go
type Locker interface {
	TryLock(ctx context.Context, conn *sql.Conn) (bool, error)
	Unlock(ctx context.Context, conn *sql.Conn) error
}
```

An unexported adapter gives a `Locker` to goose as its session locker. It calls `TryLock` every 500ms until it returns
true, the lock wait runs out (`ErrLockWait`) or the context ends, and logs once when it starts to wait. There's one
adapter per run, and a set's first run on a database locks twice (Decision 5), so the wait and the log line belong to
the adapter: the time spent waiting adds up across both locks against one `LockWait`, and the line is written once. An
error from `TryLock` ends the wait with that error, so "someone else is migrating" and "the database is unreachable"
stay apart.

- **Postgres:** `pg_try_advisory_lock`, on the ID goose's own session locker uses, so a run through goose's API with
  that locker is excluded too. Advisory locks are per database.
- **MySQL:** `GET_LOCK` with no wait, on `migrate:` followed by the SHA-1 of the database's name. MySQL lock names
  cover the whole server and are limited to 64 characters, as long as a database name can be on its own.
- Both are held by the session, so a crashed run's lock goes with its connection, and nothing has to expire or be
  cleaned up. Both therefore need a real session: a connection pooler in transaction mode breaks them, and the README
  says to migrate over a direct connection.

**Trying, not blocking:** a waiter blocked inside a query holds a snapshot on Postgres, and `CREATE INDEX CONCURRENTLY`
waits for every older snapshot, so the run and its waiter would wait for each other. Trying from outside avoids that.

`Settings` holds:

- `LockWait time.Duration`, zero meaning `DefaultLockWait`, 5 minutes; negative fails startup. An app whose callers
  can't wait that long, such as an HTTP handler, sets a shorter one. A deadline on the context isn't a substitute: it
  covers the whole run, so it would also cut off a migration that has started, which on MySQL leaves the file half
  applied. The README says so.
- `Lockers map[Dialect]Locker`, which adds a lock for another dialect or replaces a built-in one. `NoLock{}` is a
  `Locker` that always succeeds, so running without a lock is written down where a reader sees it. A dialect with no
  locker fails with `ErrNoLocker`.

**Unlocking** runs under goose's context without cancellation, which has no deadline, so the adapter adds one of 10
seconds. A failed unlock is logged at warn and returned to goose as success, since the files are applied. The lock
doesn't outlive it: pgx and go-sql-driver/mysql both close a connection whose query fails on a deadline or a broken
network, which ends the session. The adapter doesn't close the connection itself, because goose closes it next and would
report a finished run as failed (`sql: connection is already closed`).

A run whose wait runs out leaves nothing behind, not even a version table, because the table is created under the lock
too (Decision 5).

Alternatives considered:

- goose's Postgres session locker. Rejected: giving up and an unreachable database are both plain text errors, its wait
  is counted in whole seconds, and an unlock that finds no lock retries for a minute.
- goose's MySQL table locker. Rejected: an extra table in every database, a lease outliving a crash, and a heartbeat.
- This repo's `lock` module. Rejected: a lock elsewhere, such as Redis, can expire while the migration still runs, and
  would be one more thing to be up during a deploy.
- Holding the lock on a connection of our own around goose. Rejected: it needs two connections, and hangs on a pool
  of one.

### 7. Databases fixed at wiring time, and the runner

`ProvideDatabase(name string, constructor any, anns ...fx.Annotation) fx.Option` adds a `Database{Name, Spec}` to
`DatabaseGroup` (`group:"migrate:database"`). `constructor` takes anything fx can supply and returns a `Spec{DB
*sql.DB; Sets []Set}`, optionally followed by an error, as the clients' `ProvideClient` constructors do; `anns` are
applied to it, to take a named pool:

```go
migrate.ProvideDatabase("main", func(pool *pgxpool.Pool) migrate.Spec {
	return migrate.Spec{DB: stdlib.OpenDBFromPool(pool), Sets: schema.Main()}
}, fx.ParamTags(postgresclient.NameTag("main")))
```

The constructor returns the sets with the pool because they can depend on config too: a folder the operator names isn't
known when the option is listed. Sets passed as an argument beside the constructor would rule that out.

It goes through `wiring.Instance`, so an invalid name fails with `ErrInvalidName`, a repeated one fails startup, and a
constructor of the wrong shape fails with `ErrInvalidBuild`.

`ProvideRunner()` registers a kernelrun one-shot runner under `DefaultRunnerName`, `migrate`, that calls `UpAll` with
the group:

- Databases run in name order, since dig shuffles groups. A database's sets run in the order of the slice, so an app
  lists a library's set before its own when its tables refer to the library's.
- A failed set stops that database's later sets, which may build on it. The other databases still run. Errors are
  joined, each naming its database.
- Before each database and each set, `UpAll` checks its context. Once it has ended, nothing further starts, and the
  context's error is joined in, naming every database not finished. Without that, an interruption between two databases
  would leave no error, and kernelrun takes a nil return as success even from an interrupted one-shot runner.
- Before returning its function, the runner's constructor checks every set, that each database's sets share one dialect
  (`ErrMixedDialects`), that every dialect has a locker, and that there's something to do (`ErrNothingToMigrate`, for no
  databases or a database without sets). Pools are pinged in OnStart, which comes later, so a bad setup fails before
  anything runs on a database; a pool told to keep idle connections may already be dialling them. `UpAll` makes the same
  checks when called directly.

An app that wants a command per database lists each `ProvideDatabase` in its own command, so there's one runner rather
than one per database.

### 8. Databases found at run time

`UpEach` takes `[]Target`, each a name and an `Open OpenFunc`:

```go
type OpenFunc func(ctx context.Context) (db *sql.DB, release func(), err error)
```

- One at a time, in the order given: check the context, open, apply every set in order, close.
- `UpEach` closes the `*sql.DB`, since it asked for it, then calls `release` when it isn't nil. A `*sql.DB` over a pgx
  pool doesn't close the pool with it, so without `release` every tenant would leave a pool open:
  `return stdlib.OpenDBFromPool(pool), pool.Close, nil`. A pool that is a `*sql.DB` itself returns a nil `release`.
  `Up` and `UpAll` never close what they were given.
- An `Open` error matching `ErrSkip` counts as skipped and is logged at warn with its error. Any other counts as failed.
- `Summary{Migrated, Skipped, Failed int}` always comes back, with every failure joined and naming its target. When the
  context ends, no further target is opened, and the error matches the context's cause and says how many targets were
  left.
- A failed set stops that target's later sets, as in `UpAll`, and the target counts as failed once. So does a target the
  context's end cuts off. Targets not reached aren't counted.
- The sets are checked once, before the first `Open`.

The app lists its targets first and resolves each one's credentials inside `Open`, so a failure to list is the app's own
error, and a credential is read only when its turn comes.

Sequential is enough until a real fleet shows otherwise: a target with nothing pending costs one connection and a few
queries.

### 9. Results and errors

`Result{Applied []int64}` holds the versions a run applied, in order, and comes back beside an error too. A failed file
is a `*MigrationError{Set, File string, Version int64, Err error}`, unwrapping to the driver's error, so a caller reads
the version for an API response and `errors.AsType` still finds the database's own error. A context that ended also
matches through it.

goose's `PartialError` carries the same facts and is translated, not exposed. After the last file, goose reads the
current version, and when that read fails, as when the context has just ended, it returns that error alone and no
results. `Applied` then comes from the completed files Decision 11's handler has seen, so a recorded file is never
missing from the result or the counter. goose's own results are used whenever it returns them, so nothing depends on a
log message in the ordinary case.

An error can quote SQL. goose quotes a statement it can't finish parsing, and a server's error can repeat a value. That
text is what makes the error useful, and no rule could clean it for every dialect, so it's returned as it is and the
README says that a failed run's error may show what the file holds.

goose's out-of-order and parse errors have no types. They're wrapped with the set's name and keep goose's text, which
names the version or the file.

`errors.go` holds `ErrInvalidName` and `ErrInvalidBuild`, re-exported from fxwiring, `ErrInvalidFile`,
`ErrDuplicateVersion`, `ErrNoMigrations`, `ErrInvalidTable`, `ErrUnknownDialect`, `ErrDuplicateSet`, `ErrMixedDialects`,
`ErrNoLocker`, `ErrNothingToMigrate`, `ErrLockWait`, `ErrSkip` and `MigrationError`.

### 10. Reading versions

`Versions{Current, Head int64}`. goose's own `GetVersions` and `Status` create the version table when it's missing, so
`Versions` goes through goose's exported `database.Store` instead: it asks whether the table exists, through the store's
`StoreExtender` methods, returns 0 when it doesn't, and reads the latest version otherwise, taking the store's
`ErrVersionNotFound`, for a table with no rows, as 0 too. goose can check for the table on Postgres, MySQL and Aurora
DSQL. On another dialect, such as SQLite, it reads the latest version directly, so a database never migrated returns the
driver's error.

`Current` above `Head` is a database migrated by newer code, as after rolling an app back. That's normal, and a run then
applies nothing.

### 11. Logging and telemetry

goose's verbose log is the only live progress it offers, and it includes every statement. The Migrator gives goose a
small `slog.Handler` of its own that lets nothing through as it is. It recognises two of goose's records and writes the
module's own in their place, with typed attributes for the set, the version and the file, and the database's name when
there is one:

- goose's "executing statement", the first time for a version, becomes "applying migration" at info;
- "migration completed" becomes "migration applied" at info, with its duration.

A run with nothing to apply logs "up to date" with the set and its current version, so a quiet command can't be mistaken
for one that did nothing. goose returns no version then, so it's read with the store's `GetLatestVersion`, as in
Decision 10. The Provider's `GetDBVersion` would wait for the lock. That's at info from `Up` and `UpAll`, and at debug
from `UpEach`, which would otherwise write a line per tenant on every deploy; `UpEach` ends with one info line holding
its counts.

The handler reports itself enabled at info whatever the app's logger accepts, and asks the app's logger only when it
writes a line of its own. slog drops a record before a handler sees it otherwise, and Decision 9's fallback needs the
completed files even in an app that logs from warn up, or not at all.

Everything else is dropped, so a statement can't reach the log through a record this module didn't expect. If a goose
release renames a message, progress lines disappear and a test fails; nothing leaks.

With providers injected, each run of a set has:

- a `migrate.up` span with `migrate.set`, `migrate.database` when known, and `migrate.files.applied`;
- `migrate.run.duration`, a histogram in seconds by `migrate.set` and `migrate.outcome` (`succeeded`, `failed`,
  `lock_timeout`, `stopped`), with buckets from 10ms to an hour;
- `migrate.files.applied`, a counter by `migrate.set`;
- `migrate.targets`, a counter by `migrate.outcome` (`migrated`, `skipped`, `failed`), from `UpEach` only.

A failed run's span has an error status and its outcome, with no message and no recorded error, since a database's error
often repeats a row's value. The clients' own spans follow the same rule.

Database and target names stay off metrics: there can be one per tenant. The pools' own instrumentation already traces
the queries, with each statement's text, so an app that instruments the pool it migrates with sends its migrations' SQL
to its trace backend. The README says so.

### 12. Tests

- **One suite on three databases.** The scenarios that apply files (order, history per set, taking over goose's table,
  results, versions, the runner, `UpEach`) are written once, against a small `testDB` helper that hands each test a new
  empty database, its dialect and its locker, and run on all three. Their files use SQL all three accept.
  - **SQLite in memory** (`modernc.org/sqlite`, no cgo), with `NoLock`. It runs under `-short`, so the whole suite has
    a fast form. Each test's database is a named one, `file:<test>?mode=memory&cache=shared`, which the
    helper keeps alive on a connection of its own, so a test can still look inside after `UpEach` has closed its handle.
    The pool under test is limited to one connection, which holds the module to needing only one.
  - **Postgres and MySQL in testcontainers**, on the images the clients' tests use (`postgres:17-alpine`, `mysql:8.4`),
    skipped under `-short`. Postgres runs through a `pgxpool.Pool` wrapped with `stdlib.OpenDBFromPool`, as an app would.
    One parent test per server starts its container and runs the rest as parallel subtests, each on a database it
    creates, so there are two containers in all.
- **Integration tests only a server can answer**, on the same two containers: six runners at once on a new database,
  the lock wait, a killed holder, two databases on one server, `CREATE INDEX CONCURRENTLY` with a second runner waiting,
  what each server keeps of a file failing half way, a lock wait that runs out leaving no version table, `Versions`
  leaving an empty database empty, and no connection left after `UpEach`.
- **Without a database:** file checks, wiring errors, and the log and telemetry records.
- **The lock adapter** on its own, with a hand-written `Locker` under `testing/synctest`, so waiting takes no real time.
- goose is only driven through the module. A test asserting a goose behaviour the design relies on says which one.

## Risks / Trade-offs

- [A set is renamed, or a service moving to this module forgets `Table`, so its history starts again] → its first
  file runs again and normally fails on a table that exists, with nothing else applied. The README warns beside both
  fields. A first file written with `IF NOT EXISTS` would hide the mistake, and the README advises against that.
- [MySQL keeps the statements before a failure, so running the corrected file again can fail on what already exists] →
  the README recommends one statement per file on MySQL, marked `NO TRANSACTION` so the file doesn't promise otherwise.
- [Two branches merge out of version order, and the later deploy fails] → deliberate: the error names the file, and
  renaming it to a newer version fixes it. Allowing any order would let a file run against tables it wasn't written for.
- [An interrupted `NO TRANSACTION` file has run in part and isn't recorded] → the same as a failed one, and documented
  with it.
- [A session lock does nothing through a transaction-mode pooler] → documented. It can't be detected from here.
- [A run cancelled between two statements of a `NO TRANSACTION` file, over a pgx pool, leaves its lock held] → pgx
  reports the statement it didn't send as a bad connection, so `database/sql` drops the `*sql.Conn`, and the live session
  goes back to the pgx pool with the lock, out of the unlock's reach. The window is tiny, the failed unlock is logged at
  warn, and closing the pool frees the lock. The README says so, and that a long-lived process avoids it by migrating
  through a pool of its own that it closes afterwards.
- [goose changes its log messages] → Decision 11: progress lines vanish and a test fails.
- [A crash on MySQL between creating the version table and inserting its first row leaves a table no run accepts] → only
  a set's first run on a database can hit it. The README gives the repair: drop the empty table and run again.
- [goose's module file lists drivers this module never imports] → Go's module graph pruning keeps them out of a
  consumer's build. Checked: a program importing goose gains three small modules.

## Migration Plan

One pull request: `migrate` at 0.1.0, and `cmd/pkg` with a patch bump for its regenerated index. Merging publishes both.

A service that already runs goose moves by:

1. making its files a `Set` with `Table: migrate.DefaultTable`, so its history carries on;
2. replacing its runner with `ProvideDatabase` and `ProvideRunner`, or with `Up` and `UpEach` for databases found at run
   time;
3. giving `Settings.Lockers` its previous lock for one release, if the old and new versions could migrate at the same
   moment, since two different locks don't exclude each other.

Going back is the reverse: the version table is goose's own, unchanged.

The scaffold `pkg new` writes has no migrate command yet; adding one is a change of its own.

## Docs rollup at archive

A new `docs/migrate.md`, linked from the root README, with the durable reasons from Decisions 2 (why a function
returning an `fs.FS` is the contract), 3 (a table per set), 4 (why skipped files are errors), 6 (why the lock lives in
the database, and why it tries rather than blocks) and 11 (why goose's log is filtered).

## What happened

migrate 0.1.0 was built as designed: 12 planned tasks, then 17 from four review rounds, which the Review record below
lists. The suite runs on in-memory SQLite, Postgres 17 and MySQL 8.4 in about 13 seconds. What differs from the design as
first reviewed:

- **Export added:** `ErrNotCommitted`, for a file that begins a transaction and never commits it. A run that applied files
  reads the recorded versions back, and reports only those the database kept (round 2).
- **The end of a run** (Decision 6): it ends any transaction its files left open before unlocking, on every dialect; the
  MySQL release drops every user-level lock the session holds; and a connection lost at the unlock doesn't fail a run
  whose files are applied (rounds 1 and 2).
- **An empty version table is repaired** under the lock, so the crash window named in Risks is gone (round 3).
- **The file check** (Decision 4) also reads a linked folder at the top level, and leaves `lost+found` and versioned Go test
  files alone (rounds 1, 2 and 4).
- **Decision 3's advice** on a version table in another schema was wrong, and the README says to move the table (round 2).
- **Dialects** other than Postgres, MySQL and SQLite are passed to goose untested, and Aurora DSQL isn't supported
  (round 1).

Follow-ups left open:

- **Named groups and start hooks:** one command migrates every database it lists, and nothing can migrate as an app starts.
  A service with several commands, each for its own databases and sets, and a CLI tool that keeps its state in a database,
  both need more. That's a change of its own, and it replaces `ProvideDatabase`.
- **A migrate command in the scaffold** `pkg new` writes.
- **The lock a cancelled run can leave** in a pgx pool the app keeps open, documented in Risks.

## Review record

### Round 1

1. **A linked subfolder was skipped without an error** (Decision 4). `fs.WalkDir` doesn't follow links, and a ConfigMap
   whose items put a file in a subfolder mounts it as a link, `routines` to `..data/routines`. The check now walks a link
   at the top level that points to a folder and isn't hidden, and none further inside, so a cycle of links ends.
2. **A file could leave the database's lock held** (Decision 6). "The lock doesn't outlive it" is true only of a broken
   connection: goose hands a healthy one back to the app's pool, and in a long-lived process the lock then blocks every
   other run on that database.
   - **MySQL:** the release worked the lock's name out again from `DATABASE()`, which a file's `USE` changes. It's now
     `RELEASE_ALL_LOCKS()`, which also drops a user-level lock a file took itself.
   - **Postgres:** found while fixing the first. A `NO TRANSACTION` file whose own `BEGIN` is followed by a failing
     statement leaves the session refusing everything, the unlock included. A pgxpool closes such a connection and a
     plain `database/sql` pool keeps it. When the unlock fails it now runs `ROLLBACK` and tries again.
   - A custom `Locker` whose unlock fails on a healthy connection still leaves its lock held until the pool closes it.
     The godoc, the log message and the README say so.
   - The README says not to change the session's database or schema in a file, since goose records the version on the
     same connection.
3. **"Any other dialect goose knows" promised too much** (Decision 2). Postgres, MySQL and SQLite are the ones tested.
   goose's own docs say Aurora DSQL needs `WithIsolateDDL`, which this module doesn't set, so it isn't supported.
   Documentation only.
4. **A README example** had an empty line between a call and its `if err != nil`.

### Round 2

1. **A finished run could be reported as failed** (Decision 6). When the connection is lost as the lock is released, the
   next statement on it closes the `*sql.Conn`, and goose's own `Close` then fails with `sql.ErrConnDone`. goose returns
   results beside an error only when every file is applied and closing the connection fails, so that pair is taken for
   the lost unlock it is. The unlock's failure is still logged at warn.
2. **A file's own transaction could stay open in the app's pool** (Decision 6). On MySQL the app's next writes on that
   connection joined it, and nobody else saw them. The adapter now sends one `ROLLBACK` before the unlock, on every
   dialect, which replaces round 1's in the Postgres locker. It does so only when the run has started a file, since a
   Postgres server logs a warning for a `ROLLBACK` with nothing to end. A run that applied files still causes that one.
3. **A file that never committed its own transaction was reported as applied** (Decision 9). goose records the version
   inside that transaction, and it goes when the connection does. A run that applied files now reads the recorded
   versions back through the store, once goose has released the connection and even when the run's context has ended, for
   up to 10 seconds. A version that isn't there leaves `Result.Applied`, and the run fails with a `*MigrationError`
   wrapping the new `ErrNotCommitted`, joined before a later file's own failure when there is one. A read that fails is
   logged at warn and leaves goose's answer. The file's "migration applied" line is written before any of this, so the
   log can hold one for a file that wasn't kept.
4. **An unreadable `lost+found` refused a folder** (Decision 4). The root of an ext volume holds one that only root can
   read. A top-level folder of that name is skipped, as hidden ones are. Any other unreadable folder may hold migrations,
   so it still fails the check.
5. **Decision 3 is wrong to say a service with `schema.table` can set the connection's schema before moving.** goose looks
   for its table in the first schema of `search_path` only, and the migrations' own unqualified tables are created there
   too. The README now says to move the version table, and that `search_path` works only when those tables live in that
   schema as well.

### Round 3

1. **An interrupted first run on MySQL left a version table no run accepted** (Decision 5, and Risks). A context ending
   between goose's `CREATE TABLE` and its first row did it, not only a crash. A run that has taken the lock now looks for
   that row through goose's store, on the locked connection, and inserts it when the table exists without any. Under the
   lock, a run still creating the table is never mistaken for one that died. The table is looked up again there rather
   than remembered from before the wait, so a run that waited while another died creating it repairs it too. goose
   doesn't release a lock whose taking failed, so the adapter does when this check fails.
   - The risk "A crash on MySQL between creating the version table and inserting its first row leaves a table no run
     accepts" is gone, and so is the README's manual repair.
   - A run with something to apply makes two more small queries, each time it takes the lock.
2. **A file's session settings stay in the app's pool.** Checked on MySQL, SQLite and Postgres, with and without a
   pgxpool: none of the drivers resets them, and a file that fails can't put them back. Documentation only: the README
   says to put a setting back, and to migrate from a long-lived process through a pool of its own. The module doesn't
   close the connection itself, which would destroy an in-memory SQLite database, and only hands it back when a pgx pool
   is beneath.

### Round 4

1. **A versioned Go test file was refused** (Decision 4). goose skips names ending in `_test.go`, so `12_a_test.go` is now
   left alone. The spec delta says "that isn't a test".
2. **A cancelled run can leave the lock in a pgx pool** (Decision 6). Documentation only, in the README and in Risks above.
   Reproduced on Postgres with a run cancelled exactly between two statements of a `NO TRANSACTION` file. The warning and
   the lock coming free when the pool closes were checked too.

Noted, not acted on, since neither reproduced on Postgres:

- a run cancelled just as `TryLock` is granted, tried 40 times;
- a connection lost at the unlock of a run that applied nothing, such as the one that creates the version table.
