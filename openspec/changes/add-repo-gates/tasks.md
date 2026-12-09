# Tasks

## 1. Tidy module files

- [ ] 1.1 In `make/module.mk`, `fix` runs `go mod tidy` before `modernize -fix`, and `lint` runs `go mod tidy -diff` after golangci-lint. Verify in a scratch copy of one module: an unused requirement added to go.mod fails `make lint` showing the diff, and `make fix` removes it.
- [ ] 1.2 Run `make lint` on every library module and `tools/release`, and confirm none reports a tidy diff (all were tidy on 2026-12-09).

## 2. go.work generation

- [ ] 2.1 Write tests first for `release gowork`: it lists exactly the go.mod directories outside `tools/` as `./<dir>` entries in one sorted `use` block, skipping what the go command skips; it writes the go directive from `.go-version`; it drops any other directive; it leaves an up-to-date go.work byte for byte unchanged; it regenerates a go.work that doesn't parse; its output for a fixture mirroring the repo equals the committed go.work's layout; and the file it writes passes `workspace.Workspace.Check`'s go.work and Go version checks. Verify the new tests fail before the command exists.
- [ ] 2.2 Implement the `gowork` command from `workspace`'s module discovery (design.md Decision 4), writing go.work only when its bytes change. Verify the tests from 2.1 pass.
- [ ] 2.3 Add a `gowork` target to the root Makefile running `go run -C $(REPO_ROOT)/tools/release . gowork`, and add it to `.PHONY`. Verify `make gowork` on the current tree leaves `git status` clean.

## 3. Licence gate

- [ ] 3.1 Add `github.com/google/licensecheck` v0.3.1 to `tools/release/go.mod`. Verify `go mod tidy -diff` is clean and `make -C tools/release vulncheck` passes.
- [ ] 3.2 Write tests first for the classifier, over plain fixture directories holding licence texts: GPL-3.0, LGPL-2.1, AGPL-3.0, SSPL-1.0 and the Commons Clause each fail as not accepted, naming the licence; a directory with no licence file, or text below 75% coverage, fails as unrecognised; MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0 and MPL-2.0 pass; `LICENCE.md` and `copying` are found. Verify the new tests fail before the classifier exists.
- [ ] 3.3 Write tests first for the pass with an injected fake lister: problems name the dependency and version against the library module's go.mod, with its directory in `Module`; `tools/release`'s carry an empty `Module` and `tools/release/go.mod`; a module whose path is the repository's path or under it followed by `/` is skipped, and one that merely shares the prefix (`<repo>x`) isn't; a lister failure, whether a non-zero exit or a listed package with an error and no module, becomes a problem on that module's go.mod with the errors as `Detail`, and the other modules' problems are still reported. Then integration tests of the real lister over fixture modules: a test-only import isn't listed, a `_windows.go` import is, the repository's own modules are skipped, and a fixture whose go.sum lacks a dependency's entry yields a listing failure, not a pass. Verify the new tests fail before the pass exists.
- [ ] 3.4 Implement the classifier, the lister (`go list -e -deps` per `GOOS` linux, darwin and windows, `GOWORK=off`) and the pass (design.md Decision 3), and run the pass from `check.Run` over the changed library modules and `tools/release`. Verify the tests from 3.2 and 3.3 pass and the existing check tests still pass. The missing-go.sum integration test, not gorelease's "Unpublished sibling requirement" check, is what shows the licence pass fails closed.
- [ ] 3.5 Run the pass over every library module and `tools/release`, and confirm no dependency today has an unaccepted or unrecognised licence. If one does, stop and put it to Saif before adding an exception. Record the result in design.md.

## 4. Written rules

- [ ] 4.1 In `openspec/config.yaml`: the Verification bullet starts with `make generate` when a mocked interface changed and says `make fix` tidies module files; the Tooling bullet lists `gowork` among the root Makefile's targets; the Documentation bullet's "registers in go.work" and the tasks rule's "go.work registration" task both say `make gowork`; Code standards gains the `net/http` decorator rule with the Echo exemption, the consumer-declared interface rule with the contract-module exception, and `[Name]` links in the Godoc bullet, worded as design.md Decision 5 sets out. Verify `openspec validate add-repo-gates --strict` passes and `grep -n 'go.work' openspec/config.yaml` shows no hand-registration wording.
- [ ] 4.2 In `README.md`, "Adding a module" runs `make gowork` instead of editing go.work by hand. Verify the step reads correctly and the Modules table is untouched.
- [ ] 4.3 In `AGENTS.md`, the build and test block lists `make gowork` for a new module, notes that `make lint` checks go.mod tidiness, and the `make -C <module> fix` comment says it runs `go mod tidy`, then `modernize -fix`, then `golangci-lint run --fix`. Verify the "Read these first" table is unchanged.
- [ ] 4.4 In `tools/release/README.md`, document the `gowork` command and the licence pass under `check` (the accepted list, what's listed and on which platforms, what's skipped, what a listing failure reports). In `docs/release.md`, say why the tidy check is in `make lint`, why licences are checked in the release tool and why an allowlist. In `docs/middleware.md`, say why `net/http` decorators share one shape and why Echo middleware is exempt. Verify every Markdown table keeps its column count and has no backticks in cells.

## 5. Verification

- [ ] 5.1 Run `make -C tools/release fix lint test vulncheck` (full tests, not `-short`, with mise's gorelease on PATH). Verify each passes and the new tests ran (`go test -run 'Gowork|Licen|Classif' -v ./...` lists them).
- [ ] 5.2 Run `make lint-ci` and `make sweep`. If the sweep fails, fix and repeat 5.1 and 5.2 until both pass.

## Workflow follow-up

- After merge, a new module's author runs `make gowork`; the release check's go.work invariant still catches a go.work nobody regenerated.
