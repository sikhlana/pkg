# migrate

Applies SQL migrations with [goose](https://github.com/pressly/goose) to any database reached through a `*sql.DB`: named sets of `.sql` files, an app's own and its libraries', each with its own version table, one run at a time per database. An app defines named groups, each a database or a list of them found at run time, such as one per tenant, and the sets that go there, and a one-shot command or a start hook applies the groups it names.

## Configuration

None. Which sets go where, and which groups a command applies, is what code relies on, and the lock wait is the same in every environment, so all of it is developer wiring, through ProvideGroup, ProvideRunner, ProvideStartHook and WithSettings. Each database's own config belongs to the module that builds its pool, such as [postgresclient](../postgres/postgresclient/README.md) or [mysqlclient](../mysql/mysqlclient/README.md), and a folder of migrations an operator chooses is a key of the app's own.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides one Migrator, built with the Settings WithSettings or AsSettings give, or the defaults without them. Listing it migrates nothing. |
| Migrator | Applies sets of migration files to databases. Holds no database, so building it connects to nothing. Safe for concurrent use. |
| New | Builds a Migrator from Settings and Params, failing for a negative LockWait under its field path. |
| Migrator.Up | Applies every file of one set that one database hasn't recorded, in version order, and returns the versions it applied, beside an error too. Needs one connection and doesn't close the database. |
| Migrator.UpAll | Applies groups in the order given, each one's sets in order. Checks every group before it uses a database. The first group that fails stops the later ones, and the error names it and the groups not run. In a group that lists its databases, one that fails doesn't stop the rest. |
| Migrator.UpEach | Applies one list of sets to each database of a list found at run time, one at a time in the order given, opening each before its turn and closing it after. A database that fails doesn't stop the rest. Returns a Summary, beside an error too, which joins every failure, each naming its database. |
| Migrator.Versions | Reads how far one database is through one set, without the lock and without creating or changing anything. |
| ProvideGroup | Defines a named group, from a constructor taking anything fx can supply and returning a Spec, optionally followed by an error. Annotations go after it, such as fx.ParamTags to take a named pool. The constructor runs only in a command that names the group. |
| Spec | Where a group's migrations go and the sets that go there, which ProvideGroup's constructor returns. Exactly one of DB and Targets is set. |
| Spec.DB | The group's one database. It stays the app's to close. |
| Spec.Targets | Lists the group's databases, when they're found at run time. |
| Spec.Sets | The sets, applied to each database in order. They share one dialect and have distinct names and version tables. |
| TargetsFunc | A function returning the databases of a group. It's called when the group's turn comes, and an error fails the group. |
| Group | A Spec under the name that runners, start hooks, errors and logs give it. |
| Group.Name | The group's name, and its database's in logs and spans when it has only one. |
| Group.Spec | The group's destination and sets. |
| NameTag | The fx name tag ProvideGroup provides a group under, as a pointer to a Group. |
| ProvideRunner | Makes the command it's listed in migrate the groups it names, in that order, through UpAll, and then end. Only those groups are built. An unknown name, and whatever UpAll refuses, fails the app's build. |
| DefaultRunnerName | migrate, the kernelrun runner name ProvideRunner registers under. |
| ProvideStartHook | Makes the app migrate the groups it names, in that order, while it starts, before any runner's work. In the options every command shares it covers each command, and in one command's only that one. Stops a second before the app's start timeout, logs databases already up to date at debug, and otherwise builds, checks and fails as ProvideRunner does. |
| Target | A database found at run time, such as a tenant's. |
| Target.Name | Names the database in errors, logs and spans, never on a metric. |
| Target.Open | Opens the database. |
| OpenFunc | A function returning a database and what to release after the run has closed it, or nil. An error matching ErrSkip leaves the database out. |
| Summary | How many databases of an UpEach ended which way. Those it didn't reach before its context ended aren't counted. |
| Summary.Migrated | The databases migrated, those already up to date included. |
| Summary.Skipped | The databases whose Open returned ErrSkip. |
| Summary.Failed | The databases that couldn't be opened or migrated. |
| Versions | How far a database is through a set. |
| Versions.Current | The newest version the database has recorded, or 0 when the set never ran there. Above Head on a database newer code migrated. |
| Versions.Head | The newest version among the set's files. |
| Result | What a run of a set did. |
| Result.Applied | The versions the run applied and recorded, in order. A run that fails part way has them too. |
| Params | New's input: an fx.In struct that can also be filled by hand. |
| Params.Logger | Optional. Logs each file as it starts and completes, a wait for the lock, and databases already up to date, never a file's SQL. |
| Params.TracerProvider | Optional. Records a span per run of a set. |
| Params.MeterProvider | Optional. Records each run's duration, the files it applied, and how each database of a list ended. |
| Set | A named set of .sql migration files for one dialect, with a history of its own in each database it migrates. |
| Set.Name | Names the set in errors, logs, spans, metrics and its version table: lowercase letters, digits, - and _, at most 46 bytes. Permanent once the set has run. |
| Set.Dialect | The SQL the files are written in. |
| Set.Files | A function returning the file system that holds the .sql files at its top level, such as an embedded folder through fs.Sub or os.DirFS. Each call of a method taking the set calls it once. |
| Set.Table | The set's version table: lowercase letters, digits and _, not starting with a digit, at most 63 bytes. Empty means goose_db_version_ and the name, each - turned into _. |
| Set.Check | Returns every problem with the set that can be found without a database, joined, so a test or CI can call it. A run makes the same checks before it uses a database. |
| Dialect | A SQL dialect, by goose's name for it. The module is tested on Postgres, MySQL and SQLite. Any other dialect goose knows, such as tidb or mssql, is passed on to goose untested, and needs a Locker. Aurora DSQL (dsql) isn't supported: it refuses a transaction mixing schema changes with other statements, which is how goose creates its version table here. |
| Postgres | The dialect of PostgreSQL. |
| MySQL | The dialect of MySQL. |
| SQLite | The dialect of SQLite. |
| Settings | migrate's developer settings, which New checks. |
| Settings.LockWait | How long one run waits for its database's lock before it fails with ErrLockWait. Zero means DefaultLockWait; a negative wait fails startup. |
| Settings.Lockers | Adds a lock for a dialect without a built-in one, or replaces the one built in for Postgres or MySQL. |
| WithSettings | Supplies the app's Settings. |
| AsSettings | Annotates a Settings value, or a constructor returning one first, to provide the app's Settings. Panics on anything else, such as a constructor returning a pointer. |
| DefaultLockWait | 5 minutes, the lock wait when Settings.LockWait is zero. |
| Locker | A lock held in the database being migrated, on the one connection a run keeps, so one run at a time applies files there. |
| Locker.TryLock | Takes the lock and reports whether it did, returning false at once when another run holds it. An error means the lock couldn't be asked for, and ends the run. |
| Locker.Unlock | Releases the lock, whatever the run's files have done to the session since. A failure is logged at warn and doesn't fail the run, but a lock left on a connection that still works is held until the pool closes it. |
| NoLock | A Locker that locks nothing, for a dialect without a built-in lock, such as SQLite, whose databases can do without one. Two runs at the same moment with the same files to apply get in each other's way, and the one that fails has to be run again. |
| NoLock.TryLock | Reports true. |
| NoLock.Unlock | Does nothing. |
| DefaultTable | goose's own version table, goose_db_version. A set names it to continue the history of a database goose already migrates. |

### Errors

| Name | Description |
|------|-------------|
| ErrInvalidName | A set's or a group's name that's empty or holds a character other than a lowercase letter, a digit, - or _, or a set's name longer than 46 bytes. |
| ErrInvalidBuild | A ProvideGroup constructor that isn't a func returning a Spec, optionally followed by an error. |
| ErrUnknownGroup | A name given to ProvideRunner or ProvideStartHook that no ProvideGroup defined. |
| ErrInvalidGroup | A group with both a DB and Targets, or neither. |
| ErrInvalidFile | A file its author would expect to run and goose wouldn't: a .sql file with no version or in a subfolder, or a .go file with a version that isn't a test. |
| ErrDuplicateVersion | Two files of a set with one version. |
| ErrNoMigrations | A set with no migration files: an empty or missing folder, or no Files. |
| ErrInvalidTable | A version table that's longer than 63 bytes, starts with a digit, or holds a character other than a lowercase letter, a digit or _. |
| ErrUnknownDialect | A dialect goose doesn't know, or none. |
| ErrDuplicateSet | Two sets given to one database with one name or one version table, such as a-b and a_b. |
| ErrMixedDialects | Two sets given to one database with different dialects. |
| ErrNoLocker | A set whose dialect has no built-in lock and none in Settings.Lockers. |
| ErrNotCommitted | A file that began a transaction of its own and never committed it, so what it did there, its version included, was rolled back. Matched by the file's MigrationError. |
| ErrLockWait | A run that gave up waiting for its database's lock, having applied nothing. |
| ErrSkip | What an OpenFunc returns, wrapped or not, for a database to leave out, such as a tenant not provisioned yet. |
| ErrNothingToMigrate | A group or an UpEach given no sets, an UpAll given no groups, or a ProvideRunner or ProvideStartHook given no names. |
| MigrationError | A run whose file failed. Matches the database's own error, so errors.AsType still finds the driver's type. |
| MigrationError.Set | The set's name. |
| MigrationError.File | The name of the file that failed. |
| MigrationError.Version | The file's version, which the database hasn't recorded. |
| MigrationError.Err | What applying the file failed with. |
| MigrationError.Error | Returns the set and the file, followed by the error. |
| MigrationError.Unwrap | Returns the error applying the file failed with. |

## Usage

### Standalone

New builds a Migrator from Settings and a hand-filled Params, and Up applies one set to one database:

```go
//go:embed migrations/*.sql
var files embed.FS

func migrateOrders(ctx context.Context, logger *slog.Logger, pool *pgxpool.Pool) error {
	m, err := migrate.New(migrate.Settings{}, migrate.Params{Logger: logger})
	if err != nil {
		return err
	}

	db := stdlib.OpenDBFromPool(pool)
	defer db.Close() // the pool stays open

	res, err := m.Up(ctx, db, migrate.Set{
		Name:    "orders",
		Dialect: migrate.Postgres,
		Files:   func() (fs.FS, error) { return fs.Sub(files, "migrations") },
	})
	if err != nil {
		return err
	}

	logger.Info("orders migrated", slog.Any("versions", res.Applied))

	return nil
}
```

Any `*sql.DB` will do: a [mysqlclient](../mysql/mysqlclient/README.md) pool is one already, and pgx's `stdlib.OpenDBFromPool` turns a [postgresclient](../postgres/postgresclient/README.md) pool into one. A run needs one connection, and leaves the pool open.

A file that fails ends the run. The files before it stay applied, and are in the result beside the error, which carries the file and still matches the driver's own:

```go
if failure, ok := errors.AsType[*migrate.MigrationError](err); ok {
	return fmt.Errorf("version %d didn't apply: %w", failure.Version, failure)
}
```

A deadline on the context covers the whole run, not only the wait for the lock, so it can stop a migration half way. Bound the wait with Settings.LockWait instead.

### With fx

Keep each of the app's sets in a function, so the command, a test and a readiness check all use the same one:

```go
package schema

//go:embed orders/*.sql
var orders embed.FS

// Orders returns the orders database's migrations.
func Orders() migrate.Set {
	return migrate.Set{
		Name:    "orders",
		Dialect: migrate.Postgres,
		Files:   func() (fs.FS, error) { return fs.Sub(orders, "orders") },
	}
}
```

List the Module once, and define each thing the service migrates once, as a named group: where the migrations go, and the sets that go there. ProvideGroup's constructor takes what it needs from the graph and returns both:

```go
var Migrations = fx.Options(
	migrate.Module,

	// A postgresclient pool, wrapped as a *sql.DB. outbox comes first, since the app's tables refer to its own.
	migrate.ProvideGroup("main", func(pool *pgxpool.Pool) migrate.Spec {
		return migrate.Spec{
			DB: stdlib.OpenDBFromPool(pool),
			Sets: []migrate.Set{
				{Name: "outbox", Dialect: migrate.Postgres, Files: outbox.Migrations},
				schema.Orders(),
			},
		}
	}, fx.ParamTags(postgresclient.NameTag("orders"))),

	// A database per tenant, listed when the group's turn comes.
	migrate.ProvideGroup("tenants", func(t *Tenants) migrate.Spec {
		return migrate.Spec{Targets: t.Targets, Sets: []migrate.Set{schema.Tenant()}}
	}),
)
```

[One database per tenant](#one-database-per-tenant) has `Targets`. Defining a group migrates nothing: a command does, by naming the groups it applies. With [kernel](../kernel/README.md):

```go
app := kernel.New(kernel.Options{Shared: fx.Options(Pools, Migrations)})

root.AddCommand(
	app.Command("serve", "Serve the API", httpserver.ProvideRunner("api")),
	app.Command("migrate", "Migrate the main database", migrate.ProvideRunner("main")),
	app.Command("migrate-tenant", "Migrate every tenant's database", migrate.ProvideRunner("tenants")),
	app.Command("migrate-all", "Migrate every database", migrate.ProvideRunner("main", "tenants")),
)
```

Each command builds only the groups it names, so `migrate` never connects to a tenant's database, and `serve` doesn't call a constructor at all. A misspelt name, a badly named file or a group without sets fails the command before anything runs on a database.

Groups run in the order named, and a group's sets in the order listed. The first group that fails ends the command, because a later one can depend on it, as a list of tenants kept in the main database does: the error names the group that failed and those not run. Give groups that don't depend on each other a command each. A command stopped before its last group is done starts no further file, and fails with kernelrun.ErrInterrupted. List ProvideRunner once per command, with all of its groups, since kernelrun refuses two runners under one name.

Two groups can use one pool, for commands that apply different sets to one database:

```go
migrate.ProvideGroup("reports", func(pool *pgxpool.Pool) migrate.Spec {
	return migrate.Spec{DB: stdlib.OpenDBFromPool(pool), Sets: []migrate.Set{schema.Reports()}}
}, fx.ParamTags(postgresclient.NameTag("orders")))
```

Such sets need names and version tables of their own, whichever groups they're in. Two sets of one group that share a table are refused, but nothing notices two groups reaching one database: the second set would find its versions recorded already and run nothing. The same set in two groups is fine, and its files are applied once.

The constructor returns the sets with the pool because they can depend on config too, such as a folder of migrations the operator names. A mysqlclient pool is a `*sql.DB` already:

```go
migrate.ProvideGroup("plugins", func(c Config, db *sql.DB) migrate.Spec {
	files := func() (fs.FS, error) { return os.DirFS(c.Plugins.Migrations), nil }

	return migrate.Spec{DB: db, Sets: []migrate.Set{
		{Name: "plugins", Dialect: migrate.MySQL, Files: files},
	}}
}, fx.ParamTags("", mysqlclient.NameTag("plugins")))
```

### Migrating before a command

A CLI tool that keeps its state in a database needs its tables there before whatever command the user runs. ProvideStartHook names groups as ProvideRunner does, and applies them while the app starts, before any runner's work:

```go
app := kernel.New(kernel.Options{Shared: fx.Options(
	migrate.ProvideStartHook("state"), // first, ahead of modules that read the tables as they start
	migrate.Module,
	migrate.WithSettings(migrate.Settings{
		Lockers: map[migrate.Dialect]migrate.Locker{migrate.SQLite: migrate.NoLock{}},
	}),
	fx.Provide(openState),
	migrate.ProvideGroup("state", func(db *sql.DB) migrate.Spec {
		return migrate.Spec{DB: db, Sets: []migrate.Set{schema.Notes()}}
	}),
)})

root.AddCommand(
	app.Command("add", "Add a note", kernelrun.ProvideOneShot("add", newAdd)),
	app.Command("list", "List the notes", kernelrun.ProvideOneShot("list", newList)),
)
```

`openState` opens the tool's file, with a busy timeout so a command waits for another that's writing:

```go
func openState(lc fx.Lifecycle) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:notes.db?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}

	lc.Append(fx.StopHook(db.Close))

	return db, nil
}
```

In the shared options, the hook covers every command, and builds its groups' pools for each, one that needs no database included. To spare such a command, list the hook in the commands that need it instead. Start hooks run in the order their modules are listed, so a module listed ahead of this one that reads its tables as it starts finds none. That's why it comes first above. One listed for a single command comes after the shared options, and so after the start hooks of the modules there.

A migration that fails ends the command with its error before any work is done. A signal while one runs ends it too, and a one-shot command then fails with kernelrun.ErrInterrupted. The hook logs the files it applies as a runner does, and says nothing at info when there are none. An app can have several start hooks and a runner, each with groups of its own.

- **The start limit:** the hook has the app's start timeout, 15 seconds unless kernel's Options.StartTimeout says otherwise, for itself, its wait for a lock and every other start hook. It stops a second before the timeout, or half way there when less than two seconds are left, and the command fails with an error that names the group, and the file if one was running, and matches context.DeadlineExceeded. The timeout is the whole program's, so a hook in the shared options puts a `migrate` command under it as well. A tool with slow migrations raises it, or lists the hook in each command that needs it and leaves it off the one that migrates. On MySQL, a schema change the limit cuts off can still finish on the server without being recorded, and raising the timeout afterwards doesn't help: [Files that fail half way](#files-that-fail-half-way) says how to recover. A slow schema change on MySQL therefore belongs in a command that isn't under the start limit, not in a start hook.
- **The pool:** the hook usually migrates through the pool the command then uses, so a session setting a file changes and doesn't put back stays for the app's own queries. A CLI tool can accept that, with files that put back what they change. A server gives the hook a pool of its own instead, as below.
- **SQLite:** it has no built-in lock, so when two commands start at the same moment on one file with something to migrate, one can fail with `database is locked` or `table already exists`. Each file runs in a transaction, so running that command again works. The busy timeout makes it rare.

A server is better off with a `migrate` command that runs before its rollout. The lock keeps replicas with a start hook from racing, but a slow migration runs into the start limit on every one of them, and none is ready meanwhile. A server that uses a hook anyway, with migrations known to be quick, names a group whose `Targets` returns one database, which is opened for the hook and closed after it:

```go
migrate.ProvideGroup("main", func(c Config, build postgresclient.Provider) migrate.Spec {
	open := func(context.Context) (*sql.DB, func(), error) {
		pool, err := build(postgresclient.Spec{Config: c.DB})
		if err != nil {
			return nil, nil, err
		}

		return stdlib.OpenDBFromPool(pool), pool.Close, nil
	}

	return migrate.Spec{
		Targets: func(context.Context) ([]migrate.Target, error) {
			return []migrate.Target{{Name: "orders", Open: open}}, nil
		},
		Sets: []migrate.Set{schema.Orders()},
	}
})
```

### Writing migrations

A set's files sit at the top level of the file system Files returns, each named for its version: a number of 1 or more, an underscore and a name, such as `20260315093000_add_orders.sql`. Each starts with goose's `-- +goose Up` line:

```sql
-- +goose Up
CREATE TABLE orders (id uuid PRIMARY KEY, placed_at timestamptz NOT NULL);
```

A `-- +goose Down` section is allowed, for goose's own CLI; this module never runs it. A run refuses the files goose would skip without a word, such as `add_orders.sql` or `routines/3_trigger.sql`, and Set.Check finds them in a test, with no database. Files of other kinds, hidden folders and a volume's `lost+found` are left alone:

```go
func TestMigrations(t *testing.T) {
	require.NoError(t, schema.Orders().Check())
}
```

A set with no `Table` starts its own history in a table named after it. Don't write a set's first file with `IF NOT EXISTS`: a set renamed by mistake, or one that should have named DefaultTable, starts a new history and runs its files again, and the first one failing on a table that exists is what gives the mistake away.

A run applies files in version order only. When a file arrives that's older than the newest one a database has recorded, as after two branches merge out of order, the run fails naming its version, with nothing applied: rename the file to a version newer than the last one deployed. Each set has a history of its own, so this never crosses from one set to another.

Don't change the session's database or schema in a file (`USE`, `SET search_path`): goose records the version on the same connection, so it would look for the version table in the wrong place. Qualify the names instead, as in `CREATE TABLE reporting.orders`.

Any other session setting a file changes, such as `SET FOREIGN_KEY_CHECKS=0` or `SET autocommit=0` on MySQL, `SET statement_timeout` on Postgres or `PRAGMA foreign_keys=OFF` on SQLite, stays on the connection when it goes back to the app's pool, where the app's own queries then run with it. A file must put back what it changes. One that fails can't, so a long-lived process migrates through a pool of its own and closes it afterwards, the pgx pool beneath a `*sql.DB` included. A group with `Targets` closes each database it opened, as UpEach does, and a migrate command's connections end with it. A start hook over a group with a `DB` leaves its connection to the command that follows, as [Migrating before a command](#migrating-before-a-command) says.

A file that says `-- +goose ENVSUB ON` has goose replace `${NAME}` from the process's environment. The file then means different SQL in different places, and a failed run's error can show the value filled in. An app that doesn't want it refuses the line in its own test.

#### Files that fail half way

Each file runs in a transaction unless it says `-- +goose NO TRANSACTION`, as `CREATE INDEX CONCURRENTLY` needs. Postgres and SQLite roll a failed file back whole, so the corrected file runs from its start. A failed or interrupted `NO TRANSACTION` file keeps what it had run, and isn't recorded.

A `NO TRANSACTION` file that begins a transaction of its own must `COMMIT` it. One still open when the run ends is rolled back, because the connection goes back to the app's pool, where it would swallow the app's own writes. goose records a file's version inside that transaction, so a file that forgot its `COMMIT` loses its version with its work: the run reads the recorded versions back, fails with a MigrationError matching ErrNotCommitted, and leaves the file pending, though its `migration applied` line is in the log by then. Ending every run that started a file with a `ROLLBACK` makes a Postgres server log a harmless warning, `there is no transaction in progress`, when there was none.

MySQL commits each schema change as it runs, whatever the file says, so the statements before a failure stay, and running the corrected file again can fail on what already exists. Write one statement per file on MySQL, and mark it `NO TRANSACTION` so it doesn't promise otherwise.

A run on MySQL that's stopped during a schema change, by a deadline, an interruption or the start limit of a start hook, can leave the change to finish on its own. The driver only closes its connection, so the server completes the `ALTER` with the file's version never recorded, and every later run then fails on what already exists, however long it's given. The server keeps the migration lock until it's done, and `SHOW PROCESSLIST` lists the statement meanwhile. Once it has finished, either undo the change by hand and run again, or, when the change was all the file had left to do, record the file's version in the set's version table, and the next run carries on with the files after it:

```sql
-- The set orders, stopped in 20260315093000_add_note.sql. A set that names a Table uses that one.
INSERT INTO goose_db_version_orders (version_id, is_applied) VALUES (20260315093000, TRUE);
```

### Moving a service that already runs goose

Give the set goose's own table, and the first run carries on from the versions it holds:

```go
migrate.Set{Name: "orders", Dialect: migrate.Postgres, Files: files, Table: migrate.DefaultTable}
```

Without `Table` the set would start a history of its own and run the first file again, which normally fails on a table that exists, with nothing else applied. The table stays goose's, unchanged, so going back is a matter of running the old code.

- **Another table name:** set `Table` to it. One with capital letters can't be taken over, so rename that table first.
- **A table in another schema:** one such as `ops.goose_db_version` can't be named either, so move it first, with `ALTER TABLE ops.goose_db_version SET SCHEMA public` on Postgres. Putting `ops` first in the connection's `search_path` instead works only when the migrations' own tables live there too: goose looks for its table in the first schema alone, and an unqualified `CREATE TABLE` goes to that one as well.
- **Another lock:** a run excludes goose's own Postgres session locker, but no other. When the old version and the new one could migrate at the same moment, give Settings.Lockers the old lock for one release.
- **Go migrations:** they aren't supported, and one registered in goose's global registry never runs.

### One run at a time

A run with something to apply holds a lock in the database it migrates, so replicas and overlapping deploys apply each file once; one with nothing pending returns without it. A lock on one database never holds up another on the same server. The lock belongs to the run's connection, so a crashed run's goes when the database ends its session, with nothing to expire or clean up.

In rare cases, a run cancelled between two statements of a `NO TRANSACTION` file leaves the lock on a session that a pool the app keeps open still holds, and logs at warn that releasing it failed. Closing the pool frees it, so a long-lived process, a server with a start hook included, avoids this by migrating through a pool of its own that's closed afterwards.

- **Postgres:** a session-level advisory lock, on the ID goose's own session locker uses.
- **MySQL:** a user-level lock (`GET_LOCK`) named for the database. A run ends by releasing every user-level lock its session holds, one a file took included.
- **Any other dialect:** refused with ErrNoLocker until the app supplies a Locker, or writes down that it runs without one, so two runs at once can get in each other's way:

```go
migrate.WithSettings(migrate.Settings{
	LockWait: 30 * time.Second,
	Lockers:  map[migrate.Dialect]migrate.Locker{migrate.SQLite: migrate.NoLock{}},
})
```

A run that finds the lock taken logs it once and tries again every 500ms, for five minutes unless LockWait says otherwise, then fails with ErrLockWait, having applied nothing. An app whose callers can't wait that long, such as an HTTP handler, sets a shorter LockWait. In a start hook the app's start limit usually comes first, and the error then matches context.DeadlineExceeded rather than ErrLockWait.

Both built-in locks need a real session from the lock to the unlock. Through a connection pooler in transaction mode, such as PgBouncer's, each statement can land on another session, so two runs can both think they hold the lock, and nothing here can detect it. Migrate over a direct connection to the database.

### Shipping migrations from a library

A library with a table of its own embeds its files and exports a function returning them. `fs.Sub` takes off the embedded folder's name, which would otherwise leave the files in a subfolder, and the library imports neither this module nor goose:

```go
package outbox

//go:embed migrations/*.sql
var files embed.FS

// Migrations returns outbox's Postgres migrations.
func Migrations() (fs.FS, error) {
	return fs.Sub(files, "migrations")
}
```

The app names the set, says which dialect it is, and lists it in the groups that need it:

```go
migrate.Set{Name: "outbox", Dialect: migrate.Postgres, Files: outbox.Migrations}
```

SQL isn't portable, so a library supporting two databases exports a function for each. The set's history is its own, so a later release of the library can add files dated before the app's newest one.

A set's name never changes once it has run anywhere, because its version table is named after it: under a new name the set would start again from its first file. To rename one, set `Table` to the old table, `goose_db_version_outbox` here. A library documents the name it suggests, so every app and every version of an app gives the same one.

### One database per tenant

A group with `Targets` applies its sets to a list of databases the app looks up when the group's turn comes, so the list can come from a table an earlier group's migrations create. Each database is opened just before its turn and closed after, so its credentials are read only then, and a fleet of any size holds one connection at a time:

```go
// Targets lists the tenants' databases, for the group tenants.
func (t *Tenants) Targets(ctx context.Context) ([]migrate.Target, error) {
	tenants, err := t.list(ctx)
	if err != nil {
		return nil, err
	}

	targets := make([]migrate.Target, 0, len(tenants))

	for _, tenant := range tenants {
		targets = append(targets, migrate.Target{
			Name: tenant.ID,
			Open: func(ctx context.Context) (*sql.DB, func(), error) {
				password, err := t.password(ctx, tenant)
				if errors.Is(err, ErrNotProvisioned) {
					return nil, nil, fmt.Errorf("%w: %w", migrate.ErrSkip, err)
				}

				if err != nil {
					return nil, nil, err
				}

				pool, err := t.open(tenant, password) // a postgresclient Provider
				if err != nil {
					return nil, nil, err
				}

				return stdlib.OpenDBFromPool(pool), pool.Close, nil
			},
		})
	}

	return targets, nil
}
```

The run closes the `*sql.DB` and then calls the function returned beside it. Closing a `*sql.DB` over a pgx pool leaves the pool open, so without `pool.Close` every tenant would leave a pool behind. A pool that's a `*sql.DB` itself, such as a mysqlclient one, returns nil there.

A tenant that can't be opened or migrated doesn't stop the rest of its group: the error joins every failure, each naming its tenant, and the groups after it don't run. A set that fails stops that tenant's later sets. A tenant whose Open returns ErrSkip is logged at warn, counted as skipped, and isn't a failure. When the context ends, no further tenant is opened, and the error matches the context's and says how many weren't reached. An error from `Targets` fails the group with no tenant opened, and an empty list succeeds.

Without fx, UpEach does the same with a list the caller has, and returns the counts in a Summary, beside an error too:

```go
summary, err := m.UpEach(ctx, []migrate.Set{schema.Tenant()}, targets)
```

To migrate one tenant, as when it's created, call Up with its database.

### Failing readiness while a database is behind

Versions reads a database's newest version and the set's without changing either, so a server can hold back its traffic until a migrate command has run. With [httphealth](../http/httphealth/README.md):

```go
httphealth.ProvideCheck("orders-schema", func(p struct {
	fx.In

	Migrator *migrate.Migrator
	Pool     *pgxpool.Pool `name:"postgresclient:client:orders"`
}) httphealth.CheckFunc {
	db, set := stdlib.OpenDBFromPool(p.Pool), schema.Orders()

	return func(ctx context.Context) error {
		v, err := p.Migrator.Versions(ctx, db, set)
		if err != nil {
			return err
		}

		if v.Current < v.Head {
			return fmt.Errorf("database at version %d, behind %d", v.Current, v.Head)
		}

		return nil
	}
})
```

`Current` above `Head` is a database newer code has migrated, as after rolling the app back, and a run then applies nothing. A database the set never ran on reads as 0 on Postgres and MySQL. On a dialect goose can't look tables up for, such as SQLite, reading it fails with the database's own error.

### Logs, spans and metrics

A run logs `applying migration` and `migration applied` for each file, with its set, version and file name, and `up to date` with the version when there was nothing to apply, all at info. A group's one database goes by the group's name, and each database a group lists goes by its own, with the group's beside it. A list of databases, a group's or UpEach's, says `up to date` at debug instead, so a deploy over a thousand tenants doesn't write a line for each, and ends with one line at info holding its counts. A start hook says `up to date` at debug for every database, and the counts too when it applied no file and none failed, so a tool whose every command has one stays quiet. A run logs `waiting for the migration lock` once, at info. At warn it logs a lock it couldn't release, and applied versions it couldn't read back, which it then reports as goose told them. It never logs a file's statements, whatever the logger's level.

SQL can still show up in two places:

- **A failed run's error.** goose quotes a statement it can't finish parsing, and a database's error can repeat a value, so an app that logs the error logs that text.
- **An instrumented pool's spans.** They carry each statement's text, so migrating through one sends the migrations' SQL to the trace backend.

With a trace.TracerProvider or metric.MeterProvider, a run records:

- migrate.up, a span carrying migrate.set, migrate.database when the database has a name, migrate.files.applied and migrate.outcome: succeeded, failed, lock_timeout, or stopped when its context ended. Every outcome but succeeded marks it failed, with no message, since a database's error often repeats a row's value.
- migrate.run.duration, a histogram in seconds by migrate.set and migrate.outcome, waiting for the lock included.
- migrate.files.applied, a counter by migrate.set.
- migrate.targets, a counter of the databases in lists, a group's or UpEach's, by migrate.outcome: migrated, skipped or failed.

Metrics never carry a database's or a group's name, since there can be a database per tenant. Without the providers nothing is recorded, and OpenTelemetry's globals are never read.
