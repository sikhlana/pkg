# Design

## Context

See proposal.md for why. What shapes the approach:

- **Today** `ProvideDatabase(name, constructor, anns...)` adds a `Database` to one fx value group, and `ProvideRunner()`
  applies everything in it. An app separates two commands by listing each `ProvideDatabase` inside its command. Because
  the runner takes the whole group, a database in the shared options is built and migrated by every command with the
  runner.
- `UpEach` applies sets to databases found at run time, but only from code the app writes, so each app wraps it in a
  kernelrun runner of its own.
- **kernelrun** starts the app, waits for every OnStart hook, and only then starts runners. Hooks run in the order their
  constructors ran, under one limit, `StartTimeout`, 15 seconds unless the app sets it. A one-shot runner's return stops
  the other runners, so two of them in one command would cut each other off.
- **kernel** puts `Options.Shared` before a command's own options. fx runs the invokes of the modules listed before
  those of the app itself, and modules' in the order they're listed.
- `migrate` 0.1.0 isn't published, so its exported API can still change without a breaking release.

Checked with throwaway programs on 2026-12-24, over the module as it is: a start hook runs after the pool it uses is
built and before any runner; and picking groups by name through a private value group per helper keeps the order, builds
only the groups named, and turns an unknown name into a startup error. When the start context ends, fx returns its error
at once, without waiting for the hook that's running, and runs no stop hook on the ended context.

## Goals / Non-Goals

**Goals:**

- One definition per destination, reused by any command or start hook that names it.
- Commands and start hooks take the same names and run the same code, so they apply the same files in the same order.
- A command connects to nothing it doesn't migrate.

**Non-Goals:**

- Choosing groups, or turning a start hook on or off, through operator config. Which command migrates what is what the
  app's code relies on.
- A lock for SQLite (Risks).
- Migrating groups in parallel.
- Generating the commands themselves. The app names and describes them.
- A migrate command or a start hook in the scaffold `pkg new` writes.

## Decisions

### 1. A group is a name, a destination and its sets

`ProvideGroup(name string, constructor any, anns ...fx.Annotation) fx.Option` replaces `ProvideDatabase`. `constructor`
takes anything fx can supply and returns a `Spec`, optionally followed by an error:

```go
type Spec struct {
	DB      *sql.DB     // one database
	Targets TargetsFunc // or databases found at run time
	Sets    []Set       // applied to each, in order
}

type TargetsFunc func(ctx context.Context) ([]Target, error)
```

- Exactly one of `DB` and `Targets` is set. Both or neither fails with `ErrInvalidGroup`, naming the group.
- The built value is a `*Group{Name, Spec}`, provided under `NameTag(name)`, `name:"migrate:group:<name>"`, through
  `wiring.Instance`, as the clients provide their pools. A bad name, a repeated one and a constructor of the wrong shape
  fail as they do today.
- Two groups over one pool are how different commands apply different sets to one database. The check that refuses two
  sets sharing a version table sees one group's sets only, and it can't see further: whether two groups reach the same
  database isn't known from a `*sql.DB`, and one name in two groups is often right, as `main` and `tenants` both naming
  goose's own table for different databases. So different sets for one database need different names and tables
  whichever groups they're in. With one table, the second would find its versions recorded already and run nothing. The
  README says so beside the example. The same set in two groups is fine.

`Targets` is a function rather than a list because the list can come from a database an earlier group migrates, and
because a command that doesn't name the group shouldn't read it. `Target`, `OpenFunc`, `ErrSkip` and `UpEach` are
unchanged: `Targets` returns what an app passes to `UpEach` today.

"Group" is used rather than "source", which goose uses for a migration file, or "database", since a group can hold many.

Alternatives considered:

- Separate helpers for one database and for many. Rejected: the runner and the start hook would each need both, and a
  command listing both kinds would lose their order.
- Tagging sets with the commands that run them. Rejected: a set would know about commands, a library's set couldn't, and
  the destination would still need a name.

### 2. Runners and start hooks name their groups

`ProvideRunner(names ...string) fx.Option` and `ProvideStartHook(names ...string) fx.Option` pick groups by name.
`ProvideGroup` also supplies its name into a value group of names, as httpserver's servers and middleware do. A helper
first checks its names against that group, in an invoke of its own, then takes each `*Group` under its tag into a
private fx value group along with its position; the runner or the hook collects them and sorts by position.

- Only the groups named are built, so their pools are the only ones a command opens.
- A name no group has fails the build with `ErrUnknownGroup`, giving the name and the groups defined. A group that is
  defined but can't be built, such as one whose pool isn't listed, fails with fx's own error naming what's missing.
  Taking the group as optional would report both as unknown, since fx passes nil for either.
- An invalid name fails with `ErrInvalidName` when the helper is called, and no names with `ErrNothingToMigrate`. A name
  given twice is harmless: the second time finds nothing to apply.
- The private value group belongs to one helper call, inside an `fx.Module` of its own, so a runner and any number of
  start hooks in one app don't see each other's groups.
- `DefaultRunnerName` stays `migrate`. A command has one migrate runner, naming all of its groups: kernelrun refuses a
  second under the same name, which is right, since the first to return would stop the other.

The value group `DatabaseGroup` goes, along with `Database`. A group nobody names is never built or checked, so a
mistake in it doesn't affect a command that doesn't use it; the `Set.Check` test the README recommends covers its files.

### 3. Groups run in order, and a failure stops the later ones

`Migrator.UpAll(ctx context.Context, groups ...*Group) error` applies them in the order given, for callers without fx
too.

- A group with a `DB` applies its sets in order and stops at the first that fails.
- A group with `Targets` calls it, then does what `UpEach` does with the result: one database at a time, a failure not
  stopping the rest, skips allowed, one line of counts at the end, which names the group. A failure to list is the
  group's failure. An empty list succeeds.
- The first group that fails ends the run. The error names it, wraps its cause, and lists the groups not run. So does a
  context that has ended before a group starts, which keeps an interrupted command from passing as a success.
- Before any group runs, every group is checked: its shape, its sets, their dialect and its locker. The runner's and the
  hook's constructors make the same checks, so a wrong setup fails the app's build.

Today a failed database doesn't stop the others. That fits a list nobody ordered. An app that names `main` before
`tenants` has said that one comes first, and a list of tenants read from a half-migrated `main` can't be trusted. Groups
that don't depend on each other can have a command each.

### 4. A start hook is an OnStart hook

`ProvideStartHook` builds its groups in an `fx.Invoke` and appends one OnStart hook that calls the same code as `UpAll`.

- **Order.** The groups' constructors run first, so a pool's own start hook, its ping, comes before the migration.
  Runners start after every hook. A module whose constructor ran earlier than the hook's has its start hook run earlier
  too, and finds no tables if it reads some, so the README says to list `ProvideStartHook` first in the shared options.
- **Failure.** The hook's error fails the start, kernelrun rolls back, and no runner starts.
- **The start limit.** fx gives up on a hook the moment the start context ends, so an error the hook returns after that
  is lost, along with the group and file it names, and the app's stop hooks don't run. So the hook ends its own work
  early, a second before the start's deadline, or halfway to it when less than two seconds are left, as queue's and
  schedule's stops keep a second for what follows them. The run then stops as any run whose context ends, and its error
  matches `context.DeadlineExceeded`. A statement the database takes longer than that second to give up still meets fx's
  limit; the last "applying migration" line names the file.
- **A signal.** There's no deadline to get ahead of, so fx returns at once, and the hook may still be winding down as
  the process exits. The database ends the session with it. kernelrun reports the start as interrupted when the command
  has a one-shot runner, and as a clean exit when it has none, as it does for any start a signal ends.
- **Time.** The hook runs under the start context, one `StartTimeout` for every hook together. That context bounds the
  wait for the lock too, so a wait it cuts off matches the context's error rather than `ErrLockWait`. `StartTimeout` is
  the whole program's, so a hook in the shared options puts a `migrate` command under it as well. A tool with slow
  migrations raises it, or lists the hook in each command that needs it and leaves it off the one that migrates.
- **Quiet.** A CLI tool has the hook in every command, so "up to date" is logged at debug, as `UpEach` does, and so is
  the line of counts of a group with `Targets` when it applied no file and none of its databases failed. A file applied,
  a skipped database and a wait for the lock are logged as any run's are.
- **Everywhere.** In the shared options the hook builds its groups' pools for every command, including one that needs no
  database. A command that shouldn't touch it is a reason to list the hook per command instead.

**The pool.** A hook usually migrates through the pool the command then uses, where the module's README asks a
long-lived process for a pool of its own: a session setting a file changes and doesn't put back stays for the app's
queries. A CLI tool accepts that, with files that put back what they change. A server that uses a start hook gives it a
group whose `Targets` returns one database it opens for the purpose, which is closed afterwards.

The lock keeps a server's replicas from racing. The README still recommends a command for a server: a slow migration
would run into the start limit on every replica, and each would be unready meanwhile.

Alternatives considered:

- Migrating in the constructor of the pool or the group. Rejected: it does work while the app is being built, with no
  context to end it, and in commands that only validate the graph.
- A runner that finishes before the others start. Rejected: kernelrun starts runners together, and ordering them is what
  OnStart is for.

### 5. What the exported API becomes

| Now | After |
|---|---|
| ProvideDatabase | ProvideGroup |
| Database, DatabaseGroup | Group, NameTag |
| Spec (DB, Sets) | Spec (DB, Targets, Sets) |
| ProvideRunner() | ProvideRunner(names...) |
| UpAll(ctx, []Database) | UpAll(ctx, groups...) |
| | ProvideStartHook(names...), TargetsFunc, ErrUnknownGroup, ErrInvalidGroup |

On logs and spans, a database's name is its group's when the group has one database, and the target's otherwise. A
target's lines carry the group's name beside it. Metrics don't change.

### 6. Tests

The scenarios join the suite that runs on in-memory SQLite, Postgres and MySQL.

- Runner and start-hook tests go through `kernelrun.Run` with the real `Module`, over groups whose constructors record
  that they ran, to show which groups a command builds.
- A start hook's order is tested with a runner that writes to the table the hook creates, and with a module built before
  the hook, so the README's advice stays true.
- The start limit is tested with a short `StartTimeout` and a statement that sleeps, on Postgres and MySQL. That test
  and the one for a signal wait for the hook to finish before they read or close the database.
- The module built before the hook is an `fx.Module` listed before it: an invoke of the app's own would run after the
  hook's.
- Two apps starting at once with a start hook on one Postgres and one MySQL database show that the lock covers hooks.

## Risks / Trade-offs

- [Two commands with a start hook start at the same moment on one SQLite file with something to migrate, and one fails]
  → SQLite has no built-in lock here, so an app runs it with `NoLock`. With six commands at once on a new file, 3 of 36
  failed with a 5-second busy timeout and 26 of 36 with none, each with "database is locked" or "table already exists".
  Each file runs in a transaction, so the one that lost can be run again. The README says this, and recommends the busy
  timeout. A lock made from a side file attached to the database was tried and still failed 3 times in 120, with long
  waits, so it isn't offered.
- [A slow migration in a start hook hits the start limit and fails every command, the one that migrates included] → the
  file is rolled back where the database can, and the error names the group and the file. The README gives the two ways
  out (Decision 4).
- [On MySQL, a schema change cut off by the start limit, or by any context that ends, still finishes on the server] → the
  driver only closes its connection, so the server completes the change without its version recorded, and every later
  run fails on what already exists, whatever the start limit is by then. Documentation only: the README says how to
  recover by hand, and that a slow schema change on MySQL belongs in a command that isn't under the start limit. The
  server keeps the migration lock until it's done, so a run started meanwhile waits for it rather than racing it.
- [A file's leftover session setting reaches the command's own queries through the shared pool] → documented, with the
  one-database `Targets` group for a server.
- [A module listed before the hook reads its tables too early] → documented, and tested so the advice stays true.
- [Stopping at the first failed group leaves independent groups unmigrated] → the error lists them, and separate
  commands keep them apart.

## Migration Plan

This goes on the branch that holds `migrate` 0.1.0, before it's merged, so the first published version has this API. If
0.1.0 is published first, this becomes 0.2.0, with the breaking change in its title.

An app written against the module as built replaces `ProvideDatabase` with `ProvideGroup`, names its groups in
`ProvideRunner`, and can turn a hand-written tenant runner into a group with `Targets`.

## Docs rollup at archive

`docs/migrate.md` gains a section on why groups are named and picked per command, why a failed group stops the later
ones, and why a start hook is meant for tools that own their database (Decisions 1, 3 and 4). Its part on leaving the
connection as a run found it says what a start hook's shared pool means, and its link to the full discussion covers both
changes.

## What happened

Built as designed, on the branch that holds `migrate` 0.1.0, before that version was published, so 0.1.0 has this API. Six
planned tasks and two from one review round, whose finding was documentation only. Details the design left open:

- The error of a run with groups left over joins the failed group's error with a line naming the groups not run.
- `ErrUnknownGroup` lists every unknown name at once, and the groups defined.
- A target's group is on its log lines only, not on its span.

Follow-ups left open:

- The READMEs of httphealth and httpserver show `migrate.ProvideRunner()` with no group, written before this module
  existed. It fails startup now. Fixing them bumps both modules, so it's a change of its own.
- A lock for SQLite, so two commands starting at once on one file don't get in each other's way (Risks).
- A migrate command or a start hook in the scaffold `pkg new` writes.

## Review record

### Round 1

1. **A schema change cut off on MySQL can still finish, unrecorded** (Decision 4, and Risks). Documentation only. The
   README gave a longer `StartTimeout` as the way out of a slow migration, which doesn't help once a change has been cut
   off: with a 1-second limit an `ALTER TABLE` was stopped and its column was there anyway, and the next start, given a
   minute, failed with "Duplicate column name".
   - "Files that fail half way" says when this happens and how to recover: once the server has finished, undo the change
     and run again, or record the file's version in the set's table, with the `INSERT` to use.
   - "The start limit" and `ProvideStartHook`'s godoc say that a slow schema change on MySQL belongs in a command that
     isn't under the limit.
   - Both ways back were checked on MySQL 8.4, for a change stopped by the start limit and by an interruption, in a file
     with a transaction and in one without. The next run then applied the files after it, and the one after that found
     nothing to do. Recording the version is right only when the change was the last thing the file did, which one
     statement per file, as the README advises on MySQL, makes certain.
