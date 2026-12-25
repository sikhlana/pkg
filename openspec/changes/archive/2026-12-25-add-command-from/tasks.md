# Tasks

One pull request (design, Migration Plan): `kernel`, `cmd/pkg` and `cli`. No mocked interface changes, so there's no
`go generate` task. No README overview paragraph changes, so `cmd/pkg`'s baked index stays as it is (checked in 4.4).

## 1. kernel: CommandFrom

- [x] 1.1 Add `App.CommandFrom` (design Decisions 1, 2 and 4) and build `App.Command` on it (Decision 5), with godoc
  saying that it changes and returns the command it's given, that a nil `Args` becomes no arguments, that the options
  are fixed before the flags are parsed, and that a command whose options depend on its arguments or flags calls `Run`.
  Reword `Command`'s godoc to the same rule: today it sends any command with arguments or flags of its own to `Run`.
  Write the tests first: one per scenario of the spec's "A command the program describes runs a fixed app", and one that
  the pointer returned is the one given. Done when they pass, `TestCommandTakesNoArguments` and every other existing
  test pass unchanged, and neither godoc sends a command to `Run` for merely having arguments or flags.
- [x] 1.2 Add `ErrRunSet` to `errors.go` and the panic (Decision 3), with a test for the spec's "A command with work of
  its own" covering `Run` and `RunE`. Done when the panic's error matches `ErrRunSet` and names the command in both.
- [x] 1.3 Update `kernel/README.md`: Exported Members rows for `App.CommandFrom` and `ErrRunSet`; the `App.Command` row
  calling it the short form of `CommandFrom`; the `App.Run` row saying it's for a command whose options depend on its
  arguments or flags; and the With fx section recommending `App` over hand-written commands, with the rule and its
  reason from design Decision 6, showing a command made with `CommandFrom`, saying when to use each of `Command`,
  `CommandFrom` and `Run`, warning about values bound to flags, and saying that a program with one job can give
  `CommandFrom` its root. Leave the overview paragraph alone, since `cmd/pkg` bakes it in. Done when
  `make -C kernel lint` passes its README check, and the README's program compiles in a copy under `.scratch/` with
  stubs for the names it leaves to the reader (`Config`, `newAPIServer`, `ImportPath` and `importer`).
- [x] 1.4 Bump `kernel/VERSION` to 0.7.0 (minor: new exports).

## 2. cmd/pkg: the layout text and the scaffolds' comment

- [x] 2.1 In `cmd/pkg/internal/docs/layout.md`, reword the "A command" recipe to one rule (design Decision 6): make a
  command with `k.CommandFrom`, or `k.Command` when a use line and a short description are enough, rather than by hand;
  write one by hand only when its options depend on its arguments or flags, and call `k.Run` from its `RunE`. Its first
  sentence today sends any command with arguments or flags to `k.Run`. Done when `go run ./cmd/pkg docs layout` prints
  the new rule and not the old one, and `TestDocsLayout` passes.
- [x] 2.2 In the `internal/app/app.go.tmpl` of both the cli-tool and http-service templates, replace "Its Command and
  Run are the one way every command runs an app." in `New`'s godoc with "Every command runs its app through it." Done
  when the old sentence appears nowhere under `cmd/pkg` and `git diff` shows only that comment changed in each.
- [x] 2.3 Bump `cmd/pkg/VERSION` to 0.1.3 (patch: text and comments only).

## 3. cli: the README's recommendation

- [x] 3.1 Open the With fx section of `cli/README.md` by recommending `kernel`'s `App` for a program that runs fx apps
  (`RootCommand`, `CommandFrom`, `Command`), with the reason from design Decision 6 and a link to `kernel`'s README, and
  introduce the hand-written example as what a program without `kernel` writes. Drop the section's closing sentence
  about `kernel` once the opening covers it. Leave the overview paragraph alone, since `cmd/pkg` bakes it in. Done when
  `make -C cli lint` passes its README check.
- [x] 3.2 Bump `cli/VERSION` to 0.6.1 (patch: README only).

## 4. Verification

- [x] 4.1 Run the constitution's chain on `kernel`: `make -C kernel fix`, `lint` (rerun without fixes if files
  changed), `test` (the full suite under `-race`) and `vulncheck`. Done when each passes; failures are fixed and the
  chain rerun from `fix`.
- [x] 4.2 Run the same chain on `cmd/pkg`. Done when each passes.
- [x] 4.3 Run the same chain on `cli`. Done when each passes.
- [x] 4.4 Run `make check-generated`, so `cmd/pkg`'s baked index is confirmed unchanged. Done when it passes.
- [x] 4.5 Run `make check-scaffold`, which builds and tests every scaffold against the modules' sources and needs the
  network, since 2.2 edits templates. Done when it passes.
- [x] 4.6 Run `make sweep` from the repository root. If it fails, fix it and repeat 4.1 to 4.6 until they all pass.

## Workflow follow-up

- Before opening the pull request, archive the change on the branch, recording in design.md what actually happened and
  moving the reasons in Decisions 1, 3 and 6 into `docs/kernel.md`.
