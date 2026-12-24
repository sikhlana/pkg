# Tasks

One module changes, `migrate`. Its VERSION stays 0.1.0 while that version is unpublished; if `migrate/v0.1.0` exists
when this starts, 1.1 bumps it to 0.2.0 instead. `cmd/pkg` already carries the patch bump its regenerated index needs.
No mocked interface changes, so there's no go generate task for mocks.

## 1. Groups and commands

- [x] 1.1 `group.go` (replacing `database.go`), `pick.go`, `runner.go` and `errors.go` (design Decisions 1, 2 and 3):
  - `Spec` with `DB`, `Targets` and `Sets`, `TargetsFunc`, `Group`, `NameTag` and `ProvideGroup` through
    `wiring.Instance`, supplying its name into the value group of names;
  - the check of a group: exactly one of `DB` and `Targets` (`ErrInvalidGroup`), its sets as today, its locker;
  - `Migrator.UpAll(ctx, groups...)`: in order, stopping at the first group that fails, naming it and those not run,
    with the context checked before each group and each set;
  - a group with `Targets` applied through what `UpEach` does, with a failed listing failing the group and the group's
    name on its log lines;
  - the helper that checks names and picks groups by name into a private value group, with `ErrUnknownGroup`;
  - `ProvideRunner(names...)`;
  - `Database`, `DatabaseGroup` and `ProvideDatabase` removed.

  Check VERSION against the published tags first (`git ls-remote --tags origin 'migrate/*'`). Move `database_test.go` to
  `group_test.go` and test, on all three databases:
  - the scenarios of "A group is a destination and the sets that go there" and "A group can find its databases at run
    time", including tenants listed from a table the first group's migrations create;
  - "An earlier group fails" and "The command is stopped between groups" through `UpAll` called directly;
  - `ErrInvalidGroup` for both and for neither, an invalid and a repeated name, `ErrInvalidBuild`, and a constructor's
    own error.

  And through `kernelrun.Run` with the real `Module`:
  - the scenarios of "A command applies the groups it names", with constructors recording which groups were built;
  - the scenarios of "A wrong setup is refused before a database is used", and "Nothing migrates unless asked";
  - a defined group whose pool is missing failing with what's missing, not as unknown;
  - no names, an invalid name, and two migrate runners in one app refused, and a name given twice applied once;
  - an interrupted run matching `kernelrun.ErrInterrupted`, during a file and between groups.

  Update the README rows for every export added, changed or removed, and its With fx usage: groups defined once, a
  `migrate` and a `migrate-tenant` command, one command naming both, and two groups over one pool, whose sets need names
  and tables of their own. Rewrite "One database per tenant" around a group with `Targets`, keeping `UpEach` for callers
  without fx. Done when the tests run and pass and nothing in `migrate/` names the removed exports.

## 2. Start hooks

- [x] 2.1 `starthook.go` (design Decision 4): `ProvideStartHook(names...)`, using 1.1's picker and `UpAll`'s code, with
  "up to date" and an idle group's counts at debug, ending its work a second before the start's deadline. Test through
  `kernelrun.Run`:
  - on all three databases, the scenarios of "A start hook migrates before a command's work", "A start hook covers the
    commands it's listed for" and "A start hook is quiet when there's nothing to do";
  - on Postgres and MySQL, "A start hook keeps to the app's start limit", with a short `StartTimeout` and a statement
    that sleeps, the error naming the group and the file, and with a lock another run holds past the limit, the error
    naming the group; and two apps starting at once on one new database, each file applied once;
  - a signal during the hook, matching `kernelrun.ErrInterrupted` for a one-shot command, with every such test waiting
    for the hook to finish before it reads or closes the database;
  - a module listed before the hook running its own start hook first;
  - two start hooks and a runner in one app, each applying only its own groups;
  - an unknown group, no names, and a group refused by its checks failing the build.

  Add the README row and a "Migrating before a command" usage part, with a CLI tool on SQLite as the example: listing
  the hook first in the shared options, or for one command; the start limit, and that a hook in the shared options puts
  the migrating command under it too; the pool it shares with the command, and the one-database `Targets` group for a
  server; why a server is better off with a command; and SQLite's limit from design Risks, with the busy timeout. Bring
  "Writing migrations" and "One run at a time", which speak of pools and of the migrate command's connections, into
  line, and `NoLock`'s godoc and README row, which call an SQLite file one that only one process migrates. Done when the
  tests run and pass.

## 3. Docs check

- [x] 3.1 Update the README's overview paragraph and Configuration section, the package doc in `migrate.go`, the root
  README's `migrate` row and every godoc that mentions the old names, and describe a `Set` as a named set of files, not
  a named group, wherever it's described, then run `make gowork`. Done when `make check-readmes` and `make
  check-generated` pass, every exported symbol has a row, the tables have even columns with no backticks in cells, and
  each README example compiles in a scratch program against the working tree.

## 4. Verification

- [x] 4.1 Verification on `migrate`: `make -C migrate fix`, `make -C migrate lint`, `make -C migrate test` (race) and
  `make -C migrate vulncheck`, plus `make -C migrate test-short` with no Docker. Done when all pass, with nothing
  skipped in the full run.
- [x] 4.2 The first four on `cmd/pkg`, then `make check-generated`. Done when all pass.
- [x] 4.3 `make sweep` across every module. If it fails, fix it and repeat 4.1 to 4.3 until it passes.

## 5. Review fixes, round 1

- [x] 5.1 The README's "Files that fail half way" says that a schema change stopped on MySQL can still finish on the
  server without being recorded, and how to recover, with the `INSERT` that records a version checked against a real
  MySQL first. "The start limit" says so in a sentence with a link there, and that a slow schema change on MySQL belongs
  in a command that isn't under the limit. `ProvideStartHook`'s godoc mentions it.
- [x] 5.2 Record the round in design.md, with a Risks entry, then repeat 4.1 to 4.3 and `make check-readmes`. Done when
  all pass.

## Workflow follow-up

- Before archiving, record in design.md what actually happened, and roll the design's flagged rationale into
  `docs/migrate.md` (design, Docs rollup at archive).
