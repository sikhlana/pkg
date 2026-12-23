# Tasks

One pull request: the new module `migrate` at 0.1.0, and `cmd/pkg` with a patch bump for its regenerated module index.
Every sibling `migrate` requires is already published, so nothing waits on another release. No other module changes.
`migrate` declares no mocked interface (tests use a hand-written `Locker`), so there's no go generate task for mocks.

## 1. Scaffolding

- [x] 1.1 Create `migrate/` with:
  - a `go.mod` for `go.saifmahmud.name/pkg/migrate`, with the go directive from `.go-version`, requiring at their
    published versions:
    - kernelrun 0.7.0, fx/fxwiring 0.1.0 and config/configvalidator 0.4.0;
    - `github.com/pressly/goose/v3` v3.30.2;
    - go.uber.org/fx and OpenTelemetry's trace and metric APIs, at the versions schedule uses;
    - for tests: testify, OpenTelemetry's SDK packages at the versions schedule uses, `modernc.org/sqlite`, and pgx,
      go-sql-driver/mysql, testcontainers and its postgres and mysql modules at the versions postgresclient and
      mysqlclient use;
  - a `VERSION` of 0.1.0;
  - a `Makefile` including `make/module.mk`;
  - a `migrate.go` holding only the package doc;
  - a `README.md` from `go run ./cmd/pkg readme new migrate`, with the overview filled in and a Configuration section
    saying there is no operator config.

  Add the `migrate` row to the root README's Modules table between log and mysql/mysqlclient, run `make gowork`, and
  bump `cmd/pkg/VERSION` by a patch. Done when `go build ./...` passes in `migrate/`, `go.work` lists the module,
  `make check-generated` passes, and the root table's rows have even columns.

## 2. Sets and their checks

- [x] 2.1 `set.go`, `errors.go`, `module.go` (design Decisions 2, 3 and 4):
  - `Dialect` with `Postgres`, `MySQL` and `SQLite`, holding goose's names for them;
  - `Set` with `Name`, `Dialect`, `Files` (`func() (fs.FS, error)`) and `Table`, `DefaultTable`, and an unexported
    resolver for the table;
  - `Set.Check`, joining every problem, with goose's `NumericComponent` deciding which names carry a version;
  - the unexported check of several sets given to one database: distinct names and tables, one dialect;
  - `module.go` holding the package's `fxwiring.For("migrate")` only, until task 4.1.

  Write a table test over `fstest.MapFS` covering the spec's "A set's files are checked before any database is used",
  and:
  - `ErrInvalidFile` for `add_orders.sql`, `0_zero.sql`, `1.sql`, `1_a.SQL`, `routines/3_trigger.sql` and `2_seed.go`,
    each path in the error;
  - `ErrDuplicateVersion` naming both files; `ErrNoMigrations` for an empty folder, a folder that
    doesn't exist and a nil `Files`;
  - README.md, `.gitkeep`, `helpers.go` and an empty subfolder accepted;
  - an `os.DirFS` over a folder laid out like a ConfigMap mount, with a hidden `..<timestamp>` folder, a `..data` link
    to it and a link per file, accepted;
  - `ErrInvalidName` for an empty name, `Outbox` and a 47-byte one; `ErrInvalidTable` for `Goose`, `1table`, `a.b`,
    `a;b` and a 64-byte one; `ErrUnknownDialect` for an unknown dialect;
  - several problems at once, all matched on the one error;
  - an embedded folder through `fs.Sub`, the same one without it (refused, with the error suggesting `fs.Sub`), and an
    `os.DirFS`;
  - an error from `Files` coming back, naming the set;
  - `ErrDuplicateSet` for two sets with one name, with one table, and named `a-b` and `a_b`; `ErrMixedDialects`.

  Add the README rows for every export here, and the Usage part on shipping migrations from a library: embedding,
  exporting the function with `fs.Sub`, and why a set's name never changes. Done when the tests run and pass.

## 3. The lock

- [x] 3.1 `locker.go`, `settings.go`, `errors.go` (design Decision 6):
  - `Locker`, `NoLock`, and the unexported Postgres and MySQL lockers;
  - the adapter goose takes: a try every 500ms up to the wait, one log line when waiting starts, `ErrLockWait`, the
    error of `TryLock` as it is, and an unlock bounded by 10 seconds that logs a failure at warn and returns success
    without closing the connection;
  - `Settings` with `LockWait` (`validate:"gte=0"`) and `Lockers`, `DefaultLockWait`, `WithSettings`, `AsSettings`, and
    the lookup by dialect failing with `ErrNoLocker`.

  Test the adapter under `testing/synctest` with a hand-written `Locker`: acquired at once, acquired after a wait, the
  wait running out, two locks through one adapter sharing one wait and one log line, a context ending first, a failing
  `TryLock`, and a failing `Unlock` not failing the run. Test the lookup for a built-in, an added, a replaced and a
  missing dialect. Add the README rows for every export here. Done when the tests run and pass.

## 4. Applying a set

- [x] 4.1 `migrator.go`, `progress.go`, `instrument.go`, `module.go`, `errors.go` (design Decisions 1, 5, 9 and 11):
  - `Migrator`, `New`, `Params`, `Module`, `Migrator.Up`, `Result` and `MigrationError`, with goose's `PartialError`
    translated;
  - the handler that turns two of goose's records into the module's own and drops the rest;
  - the version table created under the lock when the database has none;
  - the "up to date" line, with the version read without the lock;
  - the span, histogram and counter, with a no-op for each absent provider, and no error message on a failed span.

  Start the suite of design Decision 12: the `testDB` helper, with in-memory SQLite under `NoLock` as its first database,
  and tests written against the helper so task 4.2 can run them on the servers. Cover:
  - "A run applies a set's pending files in version order", "Migration files come from any file system" and "Each set
    keeps its own history", including a library's older-dated file after the app's newer one;
  - "A database goose already migrates carries on", over a history written by goose's own Provider;
  - "A file that doesn't parse stops the run before anything is applied", "Files run only in version order", and "A
    failed file ends the run and keeps what succeeded", with `errors.AsType` finding both `*MigrationError` and the
    driver's error;
  - "A dialect without a built-in lock needs a choice";
  - a Go migration registered in goose's global registry not running;
  - "Progress is logged without SQL": the exact records of a two-file run and of one with nothing to apply, and a
    statement holding a secret absent from the log at debug level;
  - a context cancelled just after the last file is recorded still reporting every version, and counting it, with a
    logger at info, one at warn and none, so the test cancels from something other than a log line;
  - "Runs are traced and counted by set, never by database", with an in-memory span recorder and metric reader, for each
    outcome, including that a failed run's span doesn't hold its error's text, and with no providers.

  Add the README rows for every export here, the Standalone usage, and the parts on moving a service that already runs
  goose (with the version-table names it can't take over), on MySQL's implicit commits and the repair for a version table
  left without its first row, on fixing an out-of-order file, on a context's deadline covering the whole run, on
  goose's `ENVSUB ON` reading the environment for a file that asks, and on where SQL can still show up: a failed run's
  error, and an instrumented pool's spans. Done when the tests run and pass.

- [x] 4.2 Integration tests on Postgres and MySQL in testcontainers, skipped under `-short` (design Decision 12):
  - add both servers to the `testDB` helper, on `postgres:17-alpine` and `mysql:8.4`, one container each, a new database
    per test, and Postgres through a `pgxpool.Pool` wrapped with `stdlib.OpenDBFromPool`;
  - run task 4.1's suite on both;
  - add the tests only a server can answer: the scenarios of "One run at a time per database", "Waiting for the lock is
    bounded" and "A run needs only one connection"; `CREATE INDEX CONCURRENTLY` on Postgres while a second runner
    waits; a file failing half way, asserting what each server keeps; a lock wait that runs out on a new database
    leaving no version table; and a run starting while another holds the lock with the version table created but
    empty, succeeding once the lock is free and the row is there.

  Add the README part on transaction-mode poolers. Done when the suite passes on all three databases with none of it
  skipped, `make -C migrate test-short` passes with no Docker, and the full suite takes under a minute once the images
  are pulled.

## 5. Reading versions

- [x] 5.1 `versions.go` (design Decision 10): `Migrator.Versions` and `Versions`, through goose's `database.Store`. Test
  "Versions can be read without changing the database" on both containers, listing the tables afterwards; a migrated
  database and one ahead of the code on all three databases; and a version table with no rows reading as 0; and a SQLite
  database never migrated returning the driver's error. Add the README
  rows, and a Usage part on failing readiness while a database is behind. Done when the tests run and pass.

## 6. The migrate command

- [x] 6.1 `database.go`, `runner.go`, `errors.go` (design Decision 7): `Spec`, `Database`, `DatabaseGroup`,
  `ProvideDatabase`, `Migrator.UpAll`, `ProvideRunner` and `DefaultRunnerName`. Test through `kernelrun.Run` with the
  real `Module`, applying files on all three databases and checking the wiring without one:
  - the scenarios of "The migrate command applies every configured database", including a run interrupted
    during a file and one interrupted between two databases, both matching `kernelrun.ErrInterrupted`;
  - the scenarios of "The migrate command refuses a wrong setup before using a database", with a constructor whose pool
    records that nothing connected, plus `ErrNoLocker` and a database without sets;
  - "Nothing migrates unless asked";
  - `ErrInvalidName`, a repeated name and `ErrInvalidBuild` from `ProvideDatabase`, and a constructor taking a named
    pool through `fx.ParamTags`, returning an error, and building a set from a folder the app's config names;
  - `UpAll` called directly making the same checks.

  Add the README rows and the With fx usage: a postgresclient pool, a mysqlclient pool, a library's set listed before
  the app's, a folder from config, and the `migrate` command beside `serve`. Done when the tests run and pass.

## 7. Databases found at run time

- [x] 7.1 `target.go`, `instrument.go`, `errors.go` (design Decision 8): `Target`, `OpenFunc`, `Summary`, `ErrSkip` and
  `Migrator.UpEach`, with the targets counter. Test on all three databases:
  - the scenarios of "One failing database doesn't stop the others", tracking how many are open at once and that each
    `*sql.DB` is closed and then its `release` called, a failed one included, with a nil `release` allowed;
  - on both servers, no connection left to any target's database afterwards;
  - "up to date" at debug for each target and one info line with the counts;
  - the scenario of "A database can be skipped on purpose";
  - a refused set opening nothing;
  - the summary beside an error, the number of targets left after a cancellation, and an empty list;
  - no target's name on any metric.

  Add the README rows and a Usage part on one database per tenant. Done when the tests run and pass.

## 8. Docs check

- [x] 8.1 Read `migrate/README.md` against the constitution's library outline. Done when `make check-readmes` passes,
  every exported symbol, method and API field has a row, the tables have even columns with no backticks in cells, and
  each Usage example compiles in a scratch program against the working tree.

## 9. Verification

- [x] 9.1 Verification on `migrate`: `make -C migrate fix`, `make -C migrate lint`, `make -C migrate test` (race) and
  `make -C migrate vulncheck`. Done when all four pass.
- [x] 9.2 The same four on `cmd/pkg`, then `make check-generated`. Done when all pass.
- [x] 9.3 `make sweep` across every module. If it fails, fix it and repeat 9.1 to 9.3 until it passes.

## 10. Review fixes, round 1

- [x] 10.1 `Set.Check` refuses a `.sql` file in a subfolder that's a symbolic link, as a ConfigMap with a file in a
  subfolder is mounted. It follows only links at the top level that point to a folder and aren't hidden. Test that
  mount, a cycle of links, and that a hidden link, one that points nowhere and one to a folder without `.sql` files stay
  ignored.
- [x] 10.2 A run's built-in lock is free afterwards, whatever its files did to the session: MySQL's release drops every
  user-level lock the session holds, and Postgres's ends a failed transaction a file left open first. Test on MySQL a
  file running `USE` and one taking a lock of its own, and on Postgres one leaving a failed transaction and one changing
  the schema. Correct what the comments, the log message and the README say of a lock that isn't released, and add the
  README's line on not changing the session's database or schema.
- [x] 10.3 The README and the `Dialect` godoc say which dialects are tested, that others are passed on to goose with a
  `Locker`, and that Aurora DSQL isn't supported.
- [x] 10.4 README examples keep `if err != nil` directly under its call.
- [x] 10.5 Record the round in design.md, then repeat 9.1 to 9.3 and `make check-readmes`. Done when all pass.

## 11. Review fixes, round 2

- [x] 11.1 A run ends with no transaction open on its connection, on every dialect: the lock's adapter sends one
  `ROLLBACK` before the unlock when the run has started a file, in place of the one in the Postgres locker. Test on all
  three databases that the app's next write is seen by another connection after a file fails inside its own transaction,
  and that a run that started no file sends none.
- [x] 11.2 A run whose connection is lost as the lock is released succeeds, with the failed unlock logged at warn. Test
  it on all three databases, and on both servers with the session ended for real.
- [x] 11.3 The versions a run applied are read back once goose has released the connection. One that isn't recorded
  leaves `Result.Applied`, and fails the run with a `*MigrationError` matching the new `ErrNotCommitted`, before any
  other error; a read that fails is logged at warn and keeps goose's answer. Add the scenario to the spec delta and the
  shared suite, the error to `errors.go` and the README, and the README's part on a file's own transaction.
- [x] 11.4 `Set.Check` leaves a top-level `lost+found` alone. Test it unreadable, and any other unreadable folder still
  refused.
- [x] 11.5 The README's part on moving a version table out of another schema says to move the table, and when
  `search_path` works instead.
- [x] 11.6 Record the round in design.md, then repeat 9.1 to 9.3 and `make check-readmes`. Done when all pass.

## 12. Review fixes, round 3

- [x] 12.1 A run that holds the lock repairs a version table left without its first row, on the locked connection and
  through goose's store, and releases the lock itself when that check fails. Test it on both servers with a table left
  empty and with a check that fails, and on all three databases with a first run interrupted as it creates the table.
  The test of a run waiting while another creates the table stays. Drop the manual repair from the README.
- [x] 12.2 The README says a file must put back any session setting it changes, and that a long-lived process migrates
  through a pool of its own, since a file that fails can't.
- [x] 12.3 Record the round in design.md, then repeat 9.1 to 9.3 and `make check-readmes`. Done when all pass.

## 13. Review fixes, round 4

- [x] 13.1 `Set.Check` leaves a versioned Go test file (`12_a_test.go`) alone, as goose does. Test it, and say so in the
  spec delta, the godoc and the README.
- [x] 13.2 The README's part on the lock says that a cancelled run can in rare cases leave it on a session of a pool the
  app keeps open, what the log says then, and what prevents it. Record it in design.md's Risks.
- [x] 13.3 Record the round in design.md, with what was noted and not acted on, then repeat 9.1 to 9.3 and
  `make check-readmes`. Done when all pass.

## Workflow follow-up

- Before archiving, record in design.md what actually happened, roll the design's flagged rationale into a new
  `docs/migrate.md` (design, Docs rollup at archive), and link it from the root README's docs list.
