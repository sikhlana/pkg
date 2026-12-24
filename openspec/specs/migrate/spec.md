# migrate Specification

## Purpose

Applies named sets of SQL migration files, the app's own and its libraries', to one or many databases, each file once
per database and one run at a time, whatever the database is, as long as it's reached through database/sql.

## Requirements

### Requirement: A run applies a set's pending files in version order

A run of a set on a database SHALL apply every file the database hasn't recorded, in ascending version order, record
each one as it succeeds, and report the versions it applied. A database already at the set's newest version SHALL be
left unchanged.

#### Scenario: A new database gets every file

- **WHEN** a set of three files runs on an empty database
- **THEN** all three are applied in version order, and the run reports the three versions

#### Scenario: Only pending files run

- **WHEN** a fourth file is added to a set whose first three a database has recorded, and the set runs again
- **THEN** only the fourth is applied

#### Scenario: Nothing pending

- **WHEN** a set runs on a database that has recorded all of its files
- **THEN** the run succeeds, reports no versions and changes nothing

### Requirement: Migration files come from any file system

A set SHALL read its files from any `fs.FS`, embedded files and a folder on disk included, returned by a function the
set names, so a package can offer its migrations without depending on this module, and an app can choose a folder from
its config. When that function fails, the run SHALL fail with its error before using a database.

#### Scenario: A library's embedded files

- **WHEN** a library exports a function returning its embedded `migrations` folder, holding `1_create_outbox.sql`, and
  an app makes a set of it
- **THEN** a run applies that file

#### Scenario: A folder on disk

- **WHEN** a set reads a folder through `os.DirFS`
- **THEN** a run applies the folder's files as they are when it starts

#### Scenario: A folder named by operator config

- **WHEN** a group's set reads the folder the app's config names
- **THEN** a command naming the group applies the files in that folder

#### Scenario: The files can't be opened

- **WHEN** a set's function returns an error
- **THEN** the run fails with that error, naming the set, and no database is used

### Requirement: Each set keeps its own history

A set SHALL record its applied versions in a table of its own in the database it migrates, named after the set unless
the set names the table, so sets with different tables never affect each other's order or versions. Two sets in one
list, a group's or a call's, that share a table SHALL be refused before anything runs. Sharing one across groups isn't
detected, so an app SHALL give different sets for one database different tables.

#### Scenario: A library adds an older-dated file

- **WHEN** a library's new release adds a file whose version is lower than the newest one of the app's own set, already
  applied to the same database
- **THEN** the library's set applies it

#### Scenario: Two sets use the same version

- **WHEN** two sets on one database each hold a file with version 1
- **THEN** both files are applied

#### Scenario: Two sets name one table

- **WHEN** two sets of one group name the same table
- **THEN** the run fails, naming both sets, with nothing applied

### Requirement: A database goose already migrates carries on

A set that names goose's default table SHALL continue from the versions already recorded in it, and apply only the files
that table doesn't hold.

#### Scenario: Taking over an existing history

- **WHEN** a database's `goose_db_version` table records versions 1 to 3, and a set naming that table holds files 1 to 4
- **THEN** a run applies only version 4

### Requirement: A set's files are checked before any database is used

A set SHALL be refused, before using a database, for a `.sql` file goose would skip, other than in a hidden folder, a
versioned `.go` file that isn't a test, a version used twice, or no migration files at all, with one error naming every
offending file.
The check SHALL be callable on its own, with no database.

#### Scenario: A file without a version

- **WHEN** a set holds `add_orders.sql`
- **THEN** it's refused, naming the file, rather than the file being skipped

#### Scenario: A file in a subfolder

- **WHEN** a set holds `routines/3_trigger.sql`
- **THEN** it's refused, naming the file

#### Scenario: Every problem at once

- **WHEN** a set holds a file without a version and two files with version 2
- **THEN** the one error names all three files

#### Scenario: An empty folder

- **WHEN** a set's folder holds no migration files
- **THEN** it's refused as having no migrations

#### Scenario: Other files are left alone

- **WHEN** a set's folder also holds `README.md` and `.gitkeep`
- **THEN** the set is accepted

#### Scenario: A folder mounted from a Kubernetes ConfigMap

- **WHEN** a set's folder holds links to files kept in a hidden folder beside them, as a ConfigMap mount does
- **THEN** the set is accepted, and each file runs once

#### Scenario: Checking in a test

- **WHEN** a test checks a set with no database available
- **THEN** it gets the same errors a run would give

### Requirement: A file that doesn't parse stops the run before anything is applied

When any pending file isn't a valid goose migration, a run SHALL fail naming the file, with none of the pending files
applied.

#### Scenario: The second of two files is malformed

- **WHEN** a set's second pending file has no `-- +goose Up` line
- **THEN** the run fails naming it, and the first isn't applied either

### Requirement: Files run only in version order

A run SHALL fail, applying nothing, when a file the database hasn't recorded is older than the newest version its set
has recorded there.

#### Scenario: An older file arrives late

- **WHEN** a database has recorded versions 1 and 3 of a set, and version 2 is added
- **THEN** the run fails naming version 2, with nothing applied

### Requirement: A failed file ends the run and keeps what succeeded

When a file fails, the run SHALL stop there, leave the files before it recorded, leave the failed one unrecorded, and
return an error that gives callers the set, the version and the file, matches the database's own error, and comes with
the versions the run did apply.

#### Scenario: The third file fails

- **WHEN** the third of four pending files fails
- **THEN** the error names the set, version 3 and its file, the first two are reported as applied, and the fourth isn't
  run

#### Scenario: A file leaves its own transaction open

- **WHEN** a file marked `NO TRANSACTION` begins a transaction and never commits it
- **THEN** the run fails naming that file, and doesn't report its version as applied

#### Scenario: The run is cut off after its last file

- **WHEN** a run's context ends just after its second and last file is recorded, and the run fails for it
- **THEN** both versions are still reported as applied

#### Scenario: Running again after a fix

- **WHEN** the failed file is corrected and the set runs again
- **THEN** the run starts from version 3

### Requirement: One run at a time per database

Runs with something to apply SHALL exclude each other per database, across processes, through a lock held in the
database itself, so each file is applied once however many replicas or deploys run together. A run that finds nothing
pending SHALL NOT wait for the lock. A lock on one database SHALL NOT hold up another on the same server.

#### Scenario: Several runners start together

- **WHEN** six processes run one set on the same new database at once
- **THEN** each file is applied once and all six succeed

#### Scenario: Nothing pending while another run holds the lock

- **WHEN** a set with nothing pending runs while the lock is held
- **THEN** it returns at once

#### Scenario: Two databases on one server

- **WHEN** one database's lock is held and a set runs on another database of the same server
- **THEN** the second run doesn't wait

#### Scenario: The process holding the lock dies

- **WHEN** a process is killed while it holds the lock
- **THEN** the next run gets the lock once the database ends the dead process's session

### Requirement: Waiting for the lock is bounded

A run SHALL wait for the lock up to the configured time, five minutes by default, or until its context ends, and then
fail with an error callers can match, having applied nothing. A lock that can't be asked for, such as an unreachable
database, SHALL fail with that cause instead.

#### Scenario: The wait runs out

- **WHEN** another run holds the lock for longer than the configured wait
- **THEN** the run fails with the lock-wait error and applies nothing

#### Scenario: The database goes away while waiting

- **WHEN** the connection fails while a run waits for the lock
- **THEN** the run's error carries the database's error and doesn't match the lock-wait error

### Requirement: A dialect without a built-in lock needs a choice

Postgres and MySQL SHALL be locked without any setup. A set for any other dialect SHALL be refused, before using a
database, until the app supplies a lock for that dialect or states that it runs without one. An app MAY also replace a
built-in lock.

#### Scenario: SQLite with no choice made

- **WHEN** a set for SQLite runs and the app has said nothing about its lock
- **THEN** it's refused, naming the dialect

#### Scenario: Running without a lock on purpose

- **WHEN** the app states that SQLite runs without a lock
- **THEN** the set runs

#### Scenario: Replacing a built-in lock

- **WHEN** the app supplies its own lock for MySQL
- **THEN** MySQL runs use it instead of the built-in one

### Requirement: A run needs only one connection

A run SHALL work on a pool limited to one connection, with the lock, the history and the migrations all on it. The
module SHALL NOT close a pool the app gave it to migrate.

#### Scenario: A pool of one

- **WHEN** a set with pending files runs on a pool whose limit is one connection
- **THEN** it completes

### Requirement: A wrong setup is refused before a database is used

An app whose runner or start hook names a group SHALL fail to start, before it runs anything on a database, when no such
group is defined, the group can't be built, it has both one database and a list, or neither, it has no sets, its sets
don't share one dialect, or any of its sets is refused by the file check. A runner or start hook that names no group
SHALL fail startup too.

#### Scenario: A misspelt group

- **WHEN** a command names `mian` and the app defines only `main`
- **THEN** startup fails naming `mian` and the group that is defined

#### Scenario: A group whose pool is missing

- **WHEN** a command names `tenants`, which is defined with a pool the app doesn't list
- **THEN** startup fails naming the missing pool, and doesn't call the group unknown

#### Scenario: A bad file

- **WHEN** a set of a named group holds a file without a version
- **THEN** startup fails naming the group and the file, and nothing has run on any database

#### Scenario: Mixed dialects

- **WHEN** a group is given a Postgres set and a MySQL set
- **THEN** startup fails naming the group and both sets

#### Scenario: Nothing to migrate

- **WHEN** a command lists the runner without naming a group
- **THEN** startup fails rather than the command succeeding without doing anything

#### Scenario: A bad group nobody names

- **WHEN** a group with a bad file is defined and a command names only other groups
- **THEN** the command isn't affected

### Requirement: Nothing migrates unless asked

Providing the module, or defining groups, SHALL NOT migrate anything in a command that has no runner and no start hook
and doesn't call the module itself.

#### Scenario: The serving command

- **WHEN** a serving command lists the module and the app's groups, without a runner or a start hook
- **THEN** starting it runs no migration

### Requirement: One failing database doesn't stop the others

Applying sets to a list of databases found at run time SHALL take them one at a time in the order given, opening each
just before its turn and afterwards closing it and whatever the app opened beneath it. A database that can't be opened
or migrated SHALL count as failed without stopping the rest, and the result SHALL carry the counts and every failure,
each naming its database.

#### Scenario: One tenant of three fails

- **WHEN** sets are applied to three tenants' databases and the second fails
- **THEN** the third is still migrated, the counts are two migrated and one failed, and the error names the second

#### Scenario: A tenant's first set fails

- **WHEN** two sets are applied to each of two databases and the first set fails on the first database
- **THEN** that database's second set isn't run and it counts as failed once, and both sets run on the second database

#### Scenario: Connections don't pile up

- **WHEN** sets are applied to many databases, each a `*sql.DB` over a connection pool the app opened
- **THEN** at most one of them is open at a time, and none has a connection left at the end

#### Scenario: Stopping part way

- **WHEN** the caller's context ends during the second of three databases
- **THEN** the second counts as failed, the third isn't opened or counted, and the error matches the context's

### Requirement: A database can be skipped on purpose

When opening a listed database reports that it should be skipped, such as a tenant not provisioned yet, it SHALL count
as skipped, be logged, and not make the whole run fail.

#### Scenario: A tenant without credentials

- **WHEN** opening one of two tenants' databases reports a skip and the other migrates
- **THEN** the counts are one migrated and one skipped, and there's no error

### Requirement: Versions can be read without changing the database

Reading a set's versions on a database SHALL return the newest version recorded there, 0 for a database the set never
ran on, and the set's own newest version, and SHALL NOT create or change anything. On a dialect goose can't look up
tables for, a database the set never ran on MAY return the database's error instead of 0.

#### Scenario: A database never migrated

- **WHEN** versions are read on an empty Postgres database for a set whose newest file is version 4
- **THEN** they are 0 and 4, and the database still has no tables

#### Scenario: A database behind the code

- **WHEN** versions are read on a database at version 3 for a set whose newest file is version 4
- **THEN** they are 3 and 4

### Requirement: Progress is logged without SQL

A run SHALL log each file as it starts and as it completes, with its set, version and file name, log once when it starts
waiting for the lock, and say so when a database is already up to date. It SHALL NOT log the statements a file holds. An
error a run returns MAY quote SQL, as goose's and the databases' own errors do.

#### Scenario: A file that sets a password

- **WHEN** a file running `CREATE USER ... PASSWORD 'secret'` is applied with logging at its most detailed level, and
  succeeds
- **THEN** the log names the file and never contains `secret`

#### Scenario: Nothing to apply

- **WHEN** the migrate command runs on a database already at version 4 of a set
- **THEN** the log says that set is up to date at version 4

#### Scenario: Many databases already up to date

- **WHEN** sets are applied to a thousand databases that are all up to date
- **THEN** at the info level the log holds one line with the counts, not one per database

### Requirement: Runs are traced and counted by set, never by database

With a tracer provider in the graph, each run SHALL have a span. With a meter provider, runs SHALL record their duration
by set and outcome and the files they applied by set, and a list of databases SHALL count each one as migrated, skipped
or failed. Database names SHALL appear on spans and logs only, never on metrics, and a failed run's span SHALL carry its
outcome but not the error's message. Without providers, nothing is recorded.

#### Scenario: Many tenants

- **WHEN** a set is applied to a thousand tenants' databases
- **THEN** no metric carries a tenant's name

#### Scenario: A failed run's span

- **WHEN** a run fails with an error quoting a row's value
- **THEN** its span is marked failed and doesn't contain the value

#### Scenario: No telemetry in the app

- **WHEN** a run happens in an app without trace and meter providers
- **THEN** it works and records nothing

### Requirement: A command applies the groups it names

A command running the runner SHALL apply the groups it names, in the order it names them, each group's sets in the order
the group lists them, and then end. It SHALL NOT apply, build or connect to any other group. A group that fails SHALL
stop the groups after it, and the command SHALL fail with an error naming the failed group and those not run.

#### Scenario: Two commands, two groups

- **WHEN** an app defines the groups `main` and `tenants`, its `migrate` command names `main` and its `migrate-tenant`
  command names `tenants`
- **THEN** `migrate` migrates only `main`'s database, without connecting to a tenant's, and `migrate-tenant` only the
  tenants'

#### Scenario: One command, several groups

- **WHEN** a command names `main` and then `tenants`, and `main` has the sets `outbox` and `app`
- **THEN** `outbox` and `app` are applied to the main database, in that order, before any tenant's database is opened

#### Scenario: An earlier group fails

- **WHEN** a command names `main` and then `tenants`, and a set of `main` fails
- **THEN** `main`'s later sets and `tenants` aren't run, and the command fails naming `main` as failed and `tenants` as
  not run

#### Scenario: The command is stopped

- **WHEN** the command is interrupted while a file runs
- **THEN** no further file starts and the command fails as interrupted

#### Scenario: The command is stopped between groups

- **WHEN** the command is interrupted just after `main` finishes and before `tenants` starts
- **THEN** `tenants` isn't started, and the command fails as interrupted, naming `tenants` as not run

### Requirement: A group is a destination and the sets that go there

An app SHALL be able to define a named group from anything in its graph: one database, or a function listing databases,
and the sets applied to each. A group's name SHALL be unique in the app. One database MAY be in several groups, each
with its own sets, so different commands can apply different sets to it.

#### Scenario: Different sets, one database

- **WHEN** the groups `main` (set `app`) and `reports` (set `reports`) use one pool, and one command names each
- **THEN** each command applies only its own group's set to that database

#### Scenario: One set in two groups

- **WHEN** two groups give one database the same set, and a command names both
- **THEN** its files are applied once, and the second group finds it up to date

#### Scenario: A repeated name

- **WHEN** an app defines two groups named `main`
- **THEN** startup fails naming it

### Requirement: A group can find its databases at run time

A group given a function listing databases SHALL call it when the group's turn comes, and apply the group's sets to each
database it returns, as a list of databases found at run time is. Failing to list SHALL fail the group with that error.
An empty list SHALL succeed.

#### Scenario: Tenants listed from the main database

- **WHEN** a command names `main` and then `tenants`, whose list is read from a table that `main`'s migrations create
- **THEN** `main` is migrated first, and then the tenants the table lists

#### Scenario: One tenant fails

- **WHEN** the second of three listed databases fails
- **THEN** the third is still migrated, and the command fails naming the group and the second database

#### Scenario: The list can't be read

- **WHEN** the function returns an error
- **THEN** the command fails with it, naming the group, and no listed database is opened

### Requirement: A start hook migrates before a command's work

An app with a start hook SHALL apply the groups the hook names while it starts, in the order named, after the pools they
use have been built and before any runner starts. When a group fails, the app SHALL fail to start, and none of the
command's work SHALL run.

#### Scenario: A command that needs the tables

- **WHEN** a CLI tool with a start hook runs its `add` command for the first time, on an empty database
- **THEN** the tables are created before `add` writes to them, and the command succeeds

#### Scenario: A migration fails

- **WHEN** a start hook's migration fails
- **THEN** the command fails with that error, and `add` never runs

#### Scenario: Interrupted while it migrates

- **WHEN** a signal arrives while the start hook of a one-shot command applies a file
- **THEN** the command fails as interrupted, and its work never runs

#### Scenario: Beside a runner

- **WHEN** a command has a start hook naming `state` and a runner naming `reports`
- **THEN** `state` is applied first, and then `reports`

### Requirement: A start hook covers the commands it's listed for

A start hook in the options every command shares SHALL run before each command. One listed for a single command SHALL
run before that command only.

#### Scenario: Every command

- **WHEN** the shared options hold a start hook naming `state`, and the app has the commands `add` and `list`
- **THEN** `state` is up to date before either does its work

#### Scenario: One command

- **WHEN** only `import` lists a start hook
- **THEN** running `list` migrates nothing and doesn't build the hook's groups

### Requirement: A start hook is quiet when there's nothing to do

A start hook that finds every database up to date SHALL log nothing at the info level, so a tool whose every command has
one doesn't print a line about migrations each time. A file it applies, a database it skips and a wait for the lock
SHALL be logged as any run's are.

#### Scenario: The second command

- **WHEN** a command runs with a start hook whose database is up to date
- **THEN** the log says nothing about migrations at info, and says the set is up to date at debug

#### Scenario: A group that lists its databases

- **WHEN** a start hook applies a group listing three databases that are all up to date
- **THEN** the log says nothing at info, and holds the counts at debug

### Requirement: A start hook keeps to the app's start limit

A start hook SHALL stop shortly before the app's time to start runs out, waiting for the lock included, and fail the
start with an error matching a passed deadline and naming the group, and the file when one was running.

#### Scenario: A migration longer than the start limit

- **WHEN** a start hook's file runs for longer than the app may take to start
- **THEN** the run stops, the app fails to start naming the file, and the file isn't recorded as applied

#### Scenario: Another run holds the lock

- **WHEN** a start hook waits for a lock another run holds past the start limit
- **THEN** the app fails to start with an error naming the group and matching a passed deadline, and nothing is applied
