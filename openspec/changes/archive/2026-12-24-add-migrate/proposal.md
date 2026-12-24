# Proposal

## Why

Every service that owns a SQL database writes its own migration runner around goose: finding the files, keeping two
deploys from running at once, looping over one database per tenant, and deciding what a failure means. The copies drift
apart, some run without a lock, and a library that needs a table of its own has no way to ship the migration for it.

## What Changes

- New module `migrate` at 0.1.0: applies SQL migrations with goose to any database reached through a `*sql.DB`.
  - **Sets:** a named group of `.sql` files for one SQL dialect, read from any `fs.FS`, so embedded files and a folder
    work alike. A library offers its migrations by exporting a function returning one, with no dependency on this
    module, and the app decides which databases they run on.
  - **History per set:** each set records its applied versions in its own table, so a library's later release can add
    files without colliding with the app's. A set can keep goose's default table, so a database goose already migrates
    carries on where it is.
  - **Files checked first:** before using a database, a set refuses files goose would silently skip (no version
    number, or in a subfolder), repeated versions and an empty folder, listing every problem at once. The same check
    runs from a test or CI with no database.
  - **One run at a time:** a run with something to apply holds a lock in the database it migrates, so replicas and
    overlapping deploys apply each file once. Postgres and MySQL have one built in; for any other database the app
    supplies one or opts out by name.
  - **A one-shot runner:** the app names its databases and the sets each one takes, and a `migrate` command applies
    them all. Nothing migrates when a server starts.
  - **Databases found at run time:** the same sets applied to a list of databases, such as one per tenant, one at a
    time. A failure doesn't stop the rest; every failure is reported at the end.
  - **Reading versions:** a database's current version and the set's newest, without changing the database.
  - **Telemetry:** a span and a duration per run, files applied, and databases migrated, skipped or failed, when trace
    and meter providers are injected. Progress lines name the set, version and file, never the SQL.
- Migrations only go up. There's no down command, no migrations written in Go, and no way to mark a database whose
  tables predate its migrations as already migrated.

## Capabilities

### New Capabilities

- `migrate`: applying named sets of SQL migration files to one or many databases, each file once, one run at a time
  per database.

### Modified Capabilities

None.

## Impact

- `migrate` (new, 0.1.0): a singleton. It has a `Module` providing one Migrator, with developer `Settings` (the lock
  wait and the locks of other databases) through `WithSettings` and `AsSettings`, no `Config`, since nothing here
  differs between environments, and a one-shot runner opted in with `ProvideRunner`, registered with kernelrun under
  `DefaultRunnerName`.
- Dependencies: kernelrun, fx/fxwiring, configvalidator, fx, OpenTelemetry's trace and metric APIs, and one new
  third-party one, `github.com/pressly/goose/v3` v3.30.2, which imports no database driver. design.md makes the case for
  it. Tests also use testcontainers with pgx and go-sql-driver/mysql, to run against real Postgres and MySQL servers,
  modernc.org/sqlite, for SQLite in memory, and OpenTelemetry's SDK.
- `cmd/pkg`: a patch bump. Its generated module index gains the new module; no exported API or behaviour changes.
- No other module is touched. mysqlclient's pools are a `*sql.DB` already, and a postgresclient pool becomes one through
  pgx's own `stdlib.OpenDBFromPool`.
- Docs: the module's README, a root README row, and `docs/migrate.md` at archive for the rationale.
