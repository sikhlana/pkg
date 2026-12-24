# Migrate

[migrate/README.md](../migrate/README.md) says how to write sets, run them and move a service that already runs goose. This page says why the module makes the promises it does. The full discussion is in the [add-migrate](../openspec/changes/archive/2026-12-24-add-migrate/design.md) and [add-migrate-groups](../openspec/changes/archive/2026-12-24-add-migrate-groups/design.md) changes.

## goose, behind an API of its own

Splitting SQL into statements, version tables for each dialect and a transaction per file are fiddly and solved, and goose does them over any `*sql.DB`, with no driver of its own. It records every version it applies rather than only the newest, so a missed file is noticed. Its types stay out of the exported API, so a goose release can change them without breaking a consumer, and its package-level functions, which keep global state, aren't used.

## A function returning an fs.FS is the whole contract

A library that needs a table exports one function returning its embedded files. It imports neither this module nor goose, and `fs.Sub` returns exactly that type, so the app never learns how the library lays out its folders. The app names the set, says which dialect it is and lists it where it should run, so the compiler checks the list. Letting libraries register their own sets would have made each of them depend on goose to offer a few files, and would have needed a rule for a set nobody picked.

## A version table per set

goose refuses a file older than the newest version it has recorded. With one table for the app and its libraries, a library's next release would fail as soon as it added a file dated before the app's newest one. So each set has a table of its own, named after it. The name comes from the set by default, rather than being goose's own, because of which mistake each choice allows: a set that should have continued goose's table fails loudly on a table that exists, while a library's set falling into the app's table would mix two histories without a word.

## Groups are defined once and named where they run

What an app migrates, and where, is one definition: a group with a database, or a function listing databases, and the sets that go there. A command or a start hook names the groups it applies, so a `migrate` command never connects to a tenant's database, and two commands can apply different sets to one. Only the groups named are built. A name nobody defined is checked for before anything is built, because fx passes nil for an optional value whether it's missing or can't be built, and a missing pool would otherwise read as an unknown group.

Groups run in the order they're named, and one that fails stops those after it, because naming an order says it matters: a list of tenants often lives in the main database. Inside a group of many databases nobody chose the order, so one failure doesn't stop the rest.

Two groups can reach one database, and the module can't tell when they do: a `*sql.DB` doesn't say which database it's for, and one version table named in two groups is often right, for two databases. So sharing a table across groups isn't detected, and the README asks for different names and tables.

## A start hook is for a tool that owns its database

A CLI tool that keeps its state in a database needs its tables before whatever command the user runs, so a start hook migrates while the app starts, before any of the command's work. It shares the app's start limit, and stops a second early, since fx drops the error of a hook that outlives the limit and runs no stop hook after it.

A server is better off with a command. A slow migration in a start hook would run into the limit on every replica, with none ready meanwhile, and on MySQL a schema change that's cut off can finish on the server without its version recorded, which stops every later start until someone repairs it.

## Files goose would skip are errors

goose skips a `.sql` file with no version, and everything in a subfolder, without saying so, and the author finds out in production. The check refuses them, and an empty folder too, since a mistyped path looks exactly like one. goose's own function decides which names carry a version, so the check and a run agree. What it leaves alone is what a real folder holds beside its files: a README, a Kubernetes ConfigMap mount's hidden folder, an ext volume's `lost+found`. It doesn't parse SQL, because goose parses every pending file before it applies the first, and a second parser could disagree with it.

## The lock is in the database, and is tried for

A lock held by the session in the database being migrated goes when the connection does, so a crashed run leaves nothing to expire, and a deploy depends on nothing but the database. A lock kept elsewhere could expire while a migration still runs.

A run asks for the lock and, when another holds it, asks again shortly after. It never waits inside a query, because on Postgres a waiting query holds a snapshot, and `CREATE INDEX CONCURRENTLY` waits for every older snapshot: the run and its waiter would wait for each other. Asking also keeps "someone else is migrating" apart from "the database is unreachable", which goose's own locker reports alike.

The lock, the history and the files share one connection, so a pool of one is enough.

## A run leaves the connection as it found it, as far as it can

The connection goes back to the app's pool, so what a file does to its session can reach the app. Before unlocking, a run ends any transaction a file left open, which would otherwise swallow the app's next writes. It then reads the recorded versions back, because goose records a version inside such a transaction, and a run mustn't report what the database has thrown away. It can't undo a changed session setting, and closing the connection would destroy an in-memory SQLite database and only return a pgx pool's connection, so a long-lived process migrates through a pool of its own. A start hook usually shares the command's pool, which a CLI tool can accept when its files put back what they change; a server gives the hook a group that opens a database for the purpose and closes it.

## goose's log is filtered, not forwarded

goose's verbose log is the only sign it gives of progress, and it holds every statement, passwords included. The module recognises two of its records, a file starting and a file completing, writes lines of its own in their place and drops the rest, so a record it doesn't expect can't leak a statement. An error is different: goose quotes a statement it can't parse and a database repeats values, and that text is what makes the error useful, so it's returned as it is. Spans carry neither.
