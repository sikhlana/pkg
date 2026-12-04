# Tasks

Only `tools/release` changes. It has no VERSION, README layout or go.work entry, and no mocked interface changes, so there are no bump, module README or go generate tasks.

## 1. Released paths

- [x] 1.1 Write tests first in `check/check_test.go`, using the existing fixture repositories: a module whose go.mod at its last release tag declares another path is reported renamed, with that path; an unchanged module isn't; a module with no release has no released path. Verify they fail before the code exists
- [x] 1.2 Add the lookup to `check` (last release tag via the existing `lastRelease`, then `Repo.FileAt` and `modfile.ModulePath`) and verify `GOWORK=off go test -run Released -v ./check/...` passes

## 2. Path rule

- [x] 2.1 Write tests first in `workspace/check_test.go` for every path scenario under "Repo invariants hold on every pull request": not yet renamed passes, renamed to its directory passes, renamed to anything else fails naming the expected path, a new module under an old path fails, and the existing "doesn't match its directory" case still fails. Verify they fail first
- [x] 2.2 Make `Workspace.Check` take the released paths (directory to path) and accept either `RepoPath/Dir` or the module's released path. In `check.Run`, look up released paths for every workspace module and pass them in. Verify `GOWORK=off go test ./workspace/... ./check/...` passes

## 3. Renamed modules' version check

- [x] 3.1 Write tests first in `check/check_test.go` for "Renamed modules are validated without a base": renamed with a patch bump passes and gorelease ran with `-base=none`; renamed without a bump fails with the "must be newer" message; renamed with an unpublished sibling fails naming the version. The gorelease cases use the package's stand-in scripts and skip under `-short` like the existing ones. Verify they fail first
- [x] 3.2 In `apiMinimum`, set the base to `gorelease.BaseNone` and leave `since` empty for a renamed module, changing no other branch (design.md Decision 3: the existing floor can't misfire against `none`). Verify the 3.1 tests pass

## 4. Summary and docs

- [x] 4.1 Add `RenamedFrom` to `check.Module`, render the Base column as `<last release> (renamed from <path>)`, and extend the Markdown report test. Verify `GOWORK=off go test -run Markdown -v ./check/...` passes
- [x] 4.2 Update `tools/release/README.md`'s check rules (the module path invariant and the renamed-module version rule) and verify its tables keep equal column counts and no backticks in cells

## 5. Verification

- [x] 5.1 Run the chain in `tools/release` with `GOWORK=off`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `go tool govulncheck ./... tool`. Verify each passes
- [x] 5.2 Re-run the spike from `.scratch/2026-12-04-rename-release-tool/` against the built tool: in the local clone with `url/urlmask` renamed, `tools/release/go.mod` moved to `go.saifmahmud.name/pkg/tools/release` and VERSION bumped, run `release check --base <the clone's parent commit>` and verify urlmask passes as renamed, every unrenamed module passes the path rule, and the summary shows the rename
- [x] 5.3 Run `go test -short ./...` across every module in `go.work`; if it fails, fix and repeat 5.1 to 5.3
- [x] 5.4 Run `openspec validate release-renamed-modules --strict` and verify it passes
- [x] 5.5 Clarify Run's doc comment: a failed release lookup stops the run (review finding 4, design.md Review fixes)

## Workflow follow-up

- Archive on this branch once every task is ticked, then open the pull request as a draft, titled `ci(tools/release): accept renamed modules`.
- After merge, propose the rename change, one pull request per tier (tier 1: cli, config/configvalidator, config/configvalue, http/httpproblem, kernelrun, log, url/urlmask, plus `tools/release/go.mod`).
