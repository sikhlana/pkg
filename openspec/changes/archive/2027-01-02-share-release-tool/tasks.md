# Tasks

One pull request (design, Migration Plan). Group 1 is the move alone and is committed on its own, so the rest can be
reviewed against it. No released module changes, so there's no `VERSION` bump; `cmd/release` starts at 0.1.0.

## 1. Move the tool to cmd/release

- [x] 1.1 Move `tools/release` to `cmd/release` with `git mv`, and its `cmd/` package to `internal/cmd` (design Decisions 1
  and 2). Change the module path, every import, and the fx.Module names that carry the old path. Add `cmd/release/VERSION`
  holding 0.1.0. Done when `make -C cmd/release test-short` passes and `go list ./...` there shows only the root package
  and packages under `internal/`.
- [x] 1.2 Point the root `Makefile`'s `gowork` and `tools-to-scan` and the `release-tool` action's build, working directory
  and cache key at `cmd/release`, then run `make gowork`. Done when `go.work` lists `./cmd/release`, `make tools-to-scan`
  prints the pinned tools, and `git status` shows no change under `cmd/pkg`.

## 2. Work in any repository

- [x] 2.1 Read the repository's path from `.module-path` in `workspace.Load` (design Decision 3), replacing
  `readRepoPath`'s go.mod lookup, `ToolModuleDir` and `ErrToolModule`. Add the root `.module-path` holding
  `go.saifmahmud.name/pkg`, and have the test fixture write one in place of `tools/release/go.mod`. Done when tests cover
  each scenario of the `release` spec's "The repository declares its module path", a surrounding blank line being
  trimmed, and `gowork` running without the file.
- [x] 2.2 Take the licence targets from `workspace.ToolDirs` (design Decision 5). Done when tests cover the "A tool under
  tools/" and "No tools" scenarios of the `release-ci` spec, and the existing licence and check tests pass with their
  `tools/release` cases renamed to `tools/gen`.
- [x] 2.3 Add the visibility lookup to `Releases` and its GitHub adapter, announce only for a public repository, and say so
  in the report (design Decision 4). Run `make -C cmd/release generate` for the changed interface. Done when tests cover
  each scenario of "A private repository's versions are never announced", the lookup not being sent when nothing was
  created, one warning for a failed lookup whatever the number of versions, and the adapter treating private, internal
  and missing visibility alike; and the publish wiring test checks that a private repository's run sends the proxy
  nothing.
- [x] 2.4 Check it outside this repository: in `.scratch/`, build the command, and run its `plan` and `check` against a
  throwaway repository with two modules, a `.module-path` of its own, and no `tools/` or `cmd/`. Done when a module
  changed without a bump fails, the same change with a bump passes, and both outputs are kept under `runs/`.

## 3. Share the mise-tools action

- [x] 3.1 Move `ci-mise-version` and `ci-go-patch` from the root `Makefile` into
  `.github/actions/mise-tools/versions.sh`, run through `GITHUB_ACTION_PATH`, and correct the comment in `mise.toml` (design
  Decision 6). Done when running the script at the root prints the same two versions the targets printed, running it in
  a directory whose `mise.toml` has no `min_version` fails naming the line, `grep -rn 'ci-mise-version\|ci-go-patch'`
  finds nothing outside `openspec/`, and `make lint-ci` passes.
- [x] 3.2 Fail the action when `mise which go` isn't the Go it installed, naming mise's `.go-version` setting (design
  Decision 6). Done when the check, run by hand at the root, passes, and fails naming the setting with
  `MISE_IDIOMATIC_VERSION_FILE_ENABLE_TOOLS` set empty, on a machine whose own Go is at the same patch.
- [x] 3.3 Add the `private-modules` input (design Decision 6) with the limits its description states, and say in both
  actions' descriptions which one another repository calls. Done when `make lint-ci` passes, and running the step's
  commands by hand with a throwaway `GOENV`, `GIT_CONFIG_GLOBAL` and a local repository sets all three Go variables and
  fails on a repository that can't be read.

## 4. CI, docs and constitution

- [x] 4.1 In `ci.yaml`, drop the `tools-release` job and its entry in `CI OK`, and install gorelease in the test job for
  `cmd/release` only; drop Dependabot's gomod entry (design Decision 7). Done when `make lint-ci` passes and every job
  name `CI OK` needs exists.
- [x] 4.2 Fit `cmd/release/README.md` to the command outline, correct its `version` and proxy setting text, and add "In
  another repository" with everything design Decision 8 lists. Done when `go run ./cmd/pkg readme lint cmd/release`
  reports nothing, and the section's check and publish jobs, as workflow files in `.scratch/`, pass actionlint with only
  the two messages ignored that `.github/actionlint.yaml` already ignores for `release.yaml`.
- [x] 4.3 Update `docs/release.md` with the sections the README gave up and with the tool's new place, dependencies,
  licence targets, announcements and CI layout; the root README's Commands table, release flow and links; and
  `AGENTS.md`'s table and build section. Done when the Commands table's rows have even columns and every relative link
  in the four files resolves.
- [x] 4.4 Amend `openspec/config.yaml` as design Decision 9 lists. Done when each item has its line, and
  `git grep -n 'tools/release' -- ':!openspec/changes' ':!openspec/specs' ':!cmd/pkg'` prints nothing.

## 5. Verification

- [x] 5.1 Verify `cmd/release`: `make fix`, `make lint`, `make test` with gorelease installed so its comparisons run, and
  `make vulncheck`, all with `-C cmd/release`. Done when each passes and `make fix` leaves no further change.
- [x] 5.2 `make sweep`, `make check-readmes` and `make check-generated` from the root. If one fails, fix it and repeat 5.1
  and 5.2 until they pass.

## 6. Review round 1

design.md, "Review fixes", says what changed and why.

- [x] 6.1 In `mise-tools`, add the git rule for the repository's lower-case URL too. Done when git, after the step runs for a
  repository named `Acme/libs`, reads both `Acme/libs` and `acme/libs` with the token, and leaves another repository's URL
  alone.
- [x] 6.2 Install Go, check it, set up private modules, and then install the tools. Done when running the action's steps in
  order, for a job that pins a `go:` tool under its own private path, asks a stand-in proxy for nothing under that path, and
  the active-Go check passes where mise has installed nothing but Go.
- [x] 6.3 Give `example.com/libs` as the pattern in the action's description and the README, and say what it covers. Done when
  6.2's run uses that form, and the README's workflows pass 4.2's actionlint check again.
- [x] 6.4 Keep the tests of `internal/cmd` out of the real job summary. Done when `TestTestsLeaveTheJobSummaryAlone` passes, and
  fails without `TestMain`, and the module's tests leave the summary and output files empty with `GITHUB_ACTIONS=true`.
- [x] 6.5 Say in the README which Go the command needs, pointing at its go.mod. Done when an older Go has been seen to refuse it.
- [x] 6.6 Describe an interruption before the visibility is read in the README and in `Run`'s godoc. Done when
  `TestInterruptionBeforeTheVisibilityLookupIsOneWarning` passes.
- [x] 6.7 Repeat 5.1 and 5.2, then `make lint-ci` and `openspec validate --strict`. Done when all pass.

## 7. Review round 2

- [x] 7.1 Put `runner.arch` after `runner.os` in `mise-tools`' cache key, as `release-tool`'s has it. Done when `make lint-ci`
  passes.
- [x] 7.2 In `publish_test.go`, move the comments about announcements from above the `Public` expectation to directly over the
  announcer. Done when no comment there sits above an expectation it isn't about.
- [x] 7.3 Repeat 6.7. Done when all pass.

## 8. Review round 3

- [x] 8.1 Fail `mise-tools`' private-modules step on any whitespace in the input, before it sets anything, and say so in the
  input's description. Done when running the step refuses a space, a tab and a newline with neither Go's nor git's
  configuration written, and still accepts one pattern and two separated by a comma.
- [x] 8.2 Name both settings and a `go` entry under `[tools]` in `check-go`'s message. Done when running it with the setting
  off, with a `go.work` at go 1.27.1, and with another Go pinned gives that message, and it still passes where it did.
- [x] 8.3 Say in the README what `check` wants of `make/module.mk` and what a copy of this repository's drops, and that the weekly
  scan isn't in the two workflows. Done when `readme lint` passes, the links resolve, and 4.2's actionlint check passes.
- [x] 8.4 Repeat 6.7. Done when all pass.

## Workflow follow-up

- Archive on the same branch before the pull request opens, recording what happened in `design.md` and rolling its
  durable decisions into `docs/release.md`.
- After merge, the checks in design.md's Migration Plan.
