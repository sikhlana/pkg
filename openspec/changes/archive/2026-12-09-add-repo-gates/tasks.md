# Tasks

## 1. Tidy module files

- [x] 1.1 In `make/module.mk`, `fix` runs `go mod tidy` before `modernize -fix`, and `lint` runs `go mod tidy -diff` after golangci-lint. Verify in a scratch copy of one module: an unused requirement added to go.mod fails `make lint` showing the diff, and `make fix` removes it.
  - Superseded by 6.3 and 7.1: `fix` runs `go mod tidy` first and again last.
- [x] 1.2 Run `make lint` on every library module and `tools/release`, and confirm none reports a tidy diff (all were tidy on 2026-12-09).

## 2. go.work generation

- [x] 2.1 Write tests first for `release gowork`: it lists exactly the go.mod directories outside `tools/` as `./<dir>` entries in one sorted `use` block, skipping what the go command skips; it writes the go directive from `.go-version`; it drops any other directive; it leaves an up-to-date go.work byte for byte unchanged; it regenerates a go.work that doesn't parse; its output for a fixture mirroring the repo equals the committed go.work's layout; and the file it writes passes `workspace.Workspace.Check`'s go.work and Go version checks. Verify the new tests fail before the command exists.
- [x] 2.2 Implement the `gowork` command from `workspace`'s module discovery (design.md Decision 4), writing go.work only when its bytes change. Verify the tests from 2.1 pass.
- [x] 2.3 Add a `gowork` target to the root Makefile running `go run -C $(REPO_ROOT)/tools/release . gowork`, and add it to `.PHONY`. Verify `make gowork` on the current tree leaves `git status` clean.

## 3. Licence gate

- [x] 3.1 Add `github.com/google/licensecheck` v0.3.1 to `tools/release/go.mod`. Verify `go mod tidy -diff` is clean and `make -C tools/release vulncheck` passes.
- [x] 3.2 Write tests first for the classifier, over plain fixture directories holding licence texts: GPL-3.0, LGPL-2.1, AGPL-3.0, SSPL-1.0 and the Commons Clause each fail as not accepted, naming the licence; a directory with no licence file, or text below 75% coverage, fails as unrecognised; MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0 and MPL-2.0 pass; `LICENCE.md` and `copying` are found. Verify the new tests fail before the classifier exists.
- [x] 3.3 Write tests first for the pass with an injected fake lister: problems name the dependency and version against the library module's go.mod, with its directory in `Module`; `tools/release`'s carry an empty `Module` and `tools/release/go.mod`; a module whose path is the repository's path or under it followed by `/` is skipped, and one that merely shares the prefix (`<repo>x`) isn't; a lister failure, whether a non-zero exit or a listed package with an error and no module, becomes a problem on that module's go.mod with the errors as `Detail`, and the other modules' problems are still reported. Then integration tests of the real lister over fixture modules: a test-only import isn't listed, a `_windows.go` import is, the repository's own modules are skipped, and a fixture whose go.sum lacks a dependency's entry yields a listing failure, not a pass. Verify the new tests fail before the pass exists.
- [x] 3.4 Implement the classifier, the lister (`go list -e -deps` per `GOOS` linux, darwin and windows, `GOWORK=off`) and the pass (design.md Decision 3), and run the pass from `check.Run` over the changed library modules and `tools/release`. Verify the tests from 3.2 and 3.3 pass and the existing check tests still pass. The missing-go.sum integration test, not gorelease's "Unpublished sibling requirement" check, is what shows the licence pass fails closed.
- [x] 3.5 Run the pass over every library module and `tools/release`, and confirm no dependency today has an unaccepted or unrecognised licence. If one does, stop and put it to Saif before adding an exception. Record the result in design.md.

## 4. Written rules

- [x] 4.1 In `openspec/config.yaml`: the Verification bullet starts with `make generate` when a mocked interface changed and says `make fix` tidies module files; the Tooling bullet lists `gowork` among the root Makefile's targets; the Documentation bullet's "registers in go.work" and the tasks rule's "go.work registration" task both say `make gowork`; Code standards gains the `net/http` decorator rule with the Echo exemption, the consumer-declared interface rule with the contract-module exception, and `[Name]` links in the Godoc bullet, worded as design.md Decision 5 sets out. Verify `openspec validate add-repo-gates --strict` passes and `grep -n 'go.work' openspec/config.yaml` shows no hand-registration wording.
- [x] 4.2 In `README.md`, "Adding a module" runs `make gowork` instead of editing go.work by hand. Verify the step reads correctly and the Modules table is untouched.
- [x] 4.3 In `AGENTS.md`, the build and test block lists `make gowork` for a new module, notes that `make lint` checks go.mod tidiness, and the `make -C <module> fix` comment says it runs `go mod tidy`, then `modernize -fix`, then `golangci-lint run --fix`. Verify the "Read these first" table is unchanged.
  - Superseded by 6.3 and 7.1: the comment says `go mod tidy`, `modernize -fix`, `golangci-lint run --fix`, then `go mod tidy` again.
- [x] 4.4 In `tools/release/README.md`, document the `gowork` command and the licence pass under `check` (the accepted list, what's listed and on which platforms, what's skipped, what a listing failure reports). In `docs/release.md`, say why the tidy check is in `make lint`, why licences are checked in the release tool and why an allowlist. In `docs/middleware.md`, say why `net/http` decorators share one shape and why Echo middleware is exempt. Verify every Markdown table keeps its column count and has no backticks in cells.

## 5. Verification

- [x] 5.1 Run `make -C tools/release fix lint test vulncheck` (full tests, not `-short`, with mise's gorelease on PATH). Verify each passes and the new tests ran (`go test -run 'Gowork|Licen|Classif' -v ./...` lists them).
- [x] 5.2 Run `make lint-ci` and `make sweep`. If the sweep fails, fix and repeat 5.1 and 5.2 until both pass.

## 6. Review fixes, round 1

- [x] 6.1 `licence.Classify` fails a dependency as unrecognised when any licence file is below 75% coverage, even beside an accepted one, naming the uncovered files in the problem; test with an MIT `LICENSE` beside an unrecognised `LICENSE.code`.
- [x] 6.2 Licence files are pkgsite's `internal/licenses.FileNames`, matched whole and ignoring case; test `LICENSE-APACHE-2.0.txt`, `LICENSE-MIT`, `MIT-LICENSE`, `COPYING.LESSER.markdown` and a `license.go` holding GPL text, which isn't a licence file. Rerun the pass over every module and confirm 0 problems. Update design.md Decision 3 and `tools/release/README.md`.
- [x] 6.3 `make fix` runs `go mod tidy` last; verify in a scratch module that an autofix dropping an import leaves `make lint` passing after one `make fix`. Update AGENTS.md, config.yaml's Verification bullet, docs/release.md, proposal.md and design.md Decision 1.
- [x] 6.4 The decorator rule in config.yaml, docs/middleware.md, proposal.md and design.md Decision 5 says a decorator takes the next `http.Handler` or `http.RoundTripper` and returns one wrapping it; design.md says why httphealth's `readiness` isn't one.
- [x] 6.5 The new code's godoc links the symbols it mentions with `[Name]`, and the `Classify` comment is rewrapped.
- [x] 6.6 Record the review fixes in design.md, and rerun 5.1 and 5.2.

## 7. Review fixes, round 2

- [x] 7.1 `make fix` runs `go mod tidy` first and again last; verify with a scratch module that imports a package go.mod doesn't require, and with one whose autofix drops an import, that `make lint` passes after `make fix`. Update AGENTS.md, config.yaml's Verification bullet, docs/release.md, proposal.md and design.md Decision 1.
- [x] 7.2 `licence.GoList` lists with `CGO_ENABLED=1` for every `GOOS`; a fixture file under `//go:build darwin && cgo` importing a GPL module is classified with `CGO_ENABLED=0` in the environment. Record it in design.md Decision 3 and `tools/release/README.md`.
- [x] 7.3 `licence.Check` returns the context's error, not a problem, when a listing fails after the context ended; test with a lister that cancels the context.
- [x] 7.4 `check.go`'s licences comment links `[Options.Licences]`; record Saif's decision to keep pkgsite's exact file-name list in design.md.
- [x] 7.5 Rename CI's "Check Versions and Repo Invariants" step to "Check Versions, Licences and Repo Invariants". Verify `make lint-ci` passes.
- [x] 7.6 Record the review fixes in design.md, and rerun 5.1 and 5.2.

## 8. Review fixes, round 3

- [x] 8.1 `licence.GoList` lists each `GOOS` with `CGO_ENABLED=1` and with `CGO_ENABLED=0`, unioning the six listings; a fixture file under `//go:build !cgo` importing a GPL module is classified. Update design.md Decision 3, `tools/release/README.md` and `docs/release.md`.
- [x] 8.2 Each `go list` run has its own timeout (`licence.DefaultTimeout`, 10 minutes, as gorelease's); passing it is a listing problem wrapping `licence.ErrTimeout`, while the run's context ending stays an error. Test with a stand-in go command that outlives a short timeout.
- [x] 8.3 `check.Run` skips the licence pass when a module check errored; test that the lister isn't called.
- [x] 8.4 Record the review fixes in design.md, and rerun 5.1 and 5.2.

## 9. Review fixes, round 4

- [x] 9.1 `make fix` and `make lint` run their tidy steps only with `GOWORK` off and say they skipped them otherwise; `scripts/fix-order.sh` shows workspace mode passing against an unreleased sibling and consumer mode failing. Update `make/module.mk`'s header, AGENTS.md, docs/release.md and design.md Decision 1.
- [x] 9.2 `licence.GoList` passes `-mod=readonly`; the missing-go.sum test also runs with `GOFLAGS=-mod=mod` and still gets a listing failure.
- [x] 9.3 A listing failure lists each distinct error once with the builds it occurred in; test with two packages sharing one dependency error.
- [x] 9.4 The lister's wraps read "running go list for %s: %w: %s" and "%w: running go list for %s after %s"; update the timeout test.
  - Superseded by 11.2: the timeout wrap's final text is "%w: running go list for %s: listing took over %s".
- [x] 9.5 Rename CI's "Run golangci-lint" step to "Run golangci-lint and Check Tidiness". Verify `make lint-ci` passes.
- [x] 9.6 design.md Decision 3 describes the `-json=` and `-mod=readonly` invocation; record the review fixes in design.md, and rerun 5.1 and 5.2.

## 10. Review fixes, round 5

- [x] 10.1 The licence pass skips the main module (`Module.Main` from go list) and the module paths the repository's modules were last released under (`licence.Options.ReleasedPaths`, filled by `check.Run` from its release lookup); test with a fixture under an old repository path, a fake-lister test and a `check.Run` test.
- [x] 10.2 A package go list reports as "build constraints exclude all Go files in ..." is dropped from that run rather than failing the listing; test with a dependency whose only file imports "C". State the match in design.md Decision 3.
- [x] 10.3 One deadline, `licence.DefaultTimeout`, covers a module's whole listing; update the timeout test, `tools/release/README.md`, `docs/release.md` and design.md.
- [x] 10.4 proposal.md's Impact names the `ci.yaml` step renames; `tools/release/README.md` says `make gowork` runs `go run -C $(REPO_ROOT)/tools/release . gowork` and the command finds the root with git.
- [x] 10.5 Record the review fixes in design.md, and rerun 5.1 and 5.2.

## 11. Review fixes, round 6

- [x] 11.1 `workspace.GoWork` writes the highest go directive among `.go-version` and the listed modules' go directives at its language version; test a module at `go 1.27.1`, `go 1.27.0`, one at the language version and one at another language version, and load a patch-release workspace with `go list -m`. Update `tools/release/README.md` and design.md Decision 4.
- [x] 11.2 The timeout wrap reads "%w: running go list for %s: listing took over %s"; update `TestGoListTimesOut`, design.md and task 9.4.
- [x] 11.3 `check.Run`'s godoc mentions the licence pass and its skip; `licence.Options.ReleasedPaths` links `[Options.RepoPath]`.
- [x] 11.4 Record the review fixes, and the noted, not-acted-on job-limit item, in design.md, and rerun 5.1 and 5.2.

## 12. Review fixes, round 7

- [x] 12.1 The release-ci delta spec's "go.work can be regenerated" requirement and "Nothing changed" scenario describe the go directive the command writes, with a scenario for a module at go 1.27.1 under `.go-version` 1.27. Verify `openspec validate add-repo-gates --strict`.
- [x] 12.2 A listing failure wraps an exported `licence.ErrListing`, sentinel first; the missing-go.sum and go-command-failure tests assert `errors.Is(err, licence.ErrListing)`.
- [x] 12.3 Record the fixes in design.md, and rerun 5.1 and 5.2.

## Workflow follow-up

- After merge, a new module's author runs `make gowork`; the release check's go.work invariant still catches a go.work nobody regenerated.
