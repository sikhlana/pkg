# Design

## Context

See proposal.md for why. The choices below were settled with Saif on 2026-12-09: all four constitution lines, and the licence gate built into `tools/release` rather than as a pinned tool. In review he chose an allowlist over a copyleft denylist (Decision 3) and a contract-module exception to the consumer-interface rule (Decision 5).

Where things stand on origin/main:

- `make lint` runs `golangci-lint run --path-mode=abs ./...`; `make fix` runs `modernize -fix`, then `golangci-lint run --fix`. Both run with `GOWORK=off` (`make/module.mk`). CI's lint job runs `make -C <module> lint` for each selected module; `tools/release` gets `make lint test vulncheck` in its own job.
- `go mod tidy -diff` (Go 1.23 onwards) prints the change tidy would make and exits non-zero without writing. Run across all 40 library modules and `tools/release` on 2026-12-09, it reported nothing.
- `release check` (`tools/release/check`) runs on every pull request in the `Check Releases` job. It diffs against the base, checks every changed module's VERSION, and appends `workspace.Workspace.Check`'s repo invariants. Problems carry a file and a message, and are written to the job summary and as annotations (`report`).
- `workspace.Load` discovers `GoModDirs`, every directory outside `tools/` with a go.mod (skipping what the go command skips), reads `.go-version` and go.work, and `Check` compares go.work's entries against `GoModDirs`. Nothing writes go.work; the README says to register a new module in it by hand.
- go-licenses was considered and rejected: v2.0.1 links `golang.org/x/text` with GO-2026-5970, so the tool scan would fail on it, and it can't find the root LICENSE for nested modules.

## Goals / Non-Goals

**Goals:**

- Each gate runs where its sibling checks already run, through the same make targets and release tool commands, so CI needs no workflow change.
- go.work's writer and the invariant that checks it are driven by one module discovery, so they can't disagree.

**Non-Goals:**

- A licence exceptions file. No dependency today needs one; the first that does adds it, with a reason per entry.
- Licences of test-only dependencies, which consumers never build.
- Licences of the tools `mise.toml` pins: they run on developers' machines and CI, and ship in no module.
- The create-go-project skill's templates, which pin their own tools; changing them needs a scaffold run.

## Decisions

### 1. The tidy check lives in `make lint`, not `release check`

`make lint` gains `go mod tidy -diff` after golangci-lint, and `make fix` runs `go mod tidy` first and again last: first because modernize and golangci-lint exit on a package whose import go.mod doesn't require yet, before tidy could add it; last because their fixes (exptostd, modernize) can remove a module's last import of a dependency. CI's per-module lint jobs, and `tools/release`'s job, pick it up with no workflow edit; a developer's `make lint` fails the same way; and `make fix` repairs it.

Review fix, round 1, 2026-12-09: the first cut ran `go mod tidy` first in `fix`. A scratch module importing `golang.org/x/exp/slices` showed why that's wrong: the autofix moved it to the standard `slices`, leaving `golang.org/x/exp` required, and `make lint`'s tidy check failed straight after `make fix`. With tidy last, the same module passes lint after one `make fix`.

Review fix, round 2, 2026-12-09: tidy only last broke the other case. A scratch module importing `github.com/google/uuid` with no requirement made modernize and golangci-lint exit 1 on the load failure, so make stopped before tidy and `make lint` still failed. `fix` now tidies first and last; `.scratch/2026-12-09-add-repo-gates/scripts/fix-order.sh` passes lint after `make fix` in both cases. An autofix that leaves a lint finding golangci-lint can't fix still stops make before the last tidy, until the finding is fixed and `make fix` runs again.

Review fix, round 4, 2026-12-09: with the documented `GOWORK=<go.work>` override for working against an unreleased sibling, `go mod tidy` still resolves siblings from the proxy, since it ignores go.work, so `make fix` and `make lint` failed on the sibling (reproduced in scratch). The tidy steps now run only with `GOWORK` off, as CI runs; in workspace mode `fix` and `lint` skip tidy and print that they did. `make/module.mk`'s header and AGENTS.md say so, and `scripts/fix-order.sh` shows both modes.

Alternative: a tidy pass in `release check`. Rejected: check runs once over all changed modules in one job, so a failure would read as a release problem, and a developer would need the release tool to see it. Tidiness is a property of a module's files, as lint findings are.

`go mod tidy` under `GOWORK=off` resolves siblings from the module proxy, the way a consumer does; lint jobs already have network access for golangci-lint's module loading.

### 2. Licences are classified with `github.com/google/licensecheck`

`tools/release` gains `github.com/google/licensecheck` v0.3.1. It's the classifier pkg.go.dev uses to decide which licences it displays, its built-in set has every licence on the accepted list (MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0, Zlib, Unlicense, CC0-1.0, MPL-2.0) under those IDs, and it has no dependencies of its own. Its last release is from 2020; it's stable rather than abandoned, and pkgsite still requires it. Hand-rolling licence detection (matching SPDX headers or file names) is the fiddly, solved problem the constitution says to take a library for.

Alternative: go-licenses (see Context). Also rejected: a pinned scanner binary such as trivy, which would pull a large dependency tree into the tool scan for one check.

### 3. The licence pass: an allowlist over what consumers build

**Policy (Saif's choice, from review):** an allowlist. A licence ID passes only if it's MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0, Zlib, Unlicense, CC0-1.0 or MPL-2.0. A denylist of copyleft families was the first draft; review found it let restrictive licences that aren't copyleft (licensecheck knows the Commons Clause and the PolyForm licences) and weak copyleft other than MPL through silently. MPL-2.0 is accepted: its copyleft is per file, it doesn't reach a consumer's own code, and it's common in Go's ecosystem.

**What's listed.** For each changed library module (`plan.Changed`) and for `tools/release`, a lister runs `go list -e -deps -mod=readonly -json=ImportPath,Standard,Module,Error,DepsErrors` over the module's packages with `GOWORK=off`, once for each of `GOOS=linux`, `darwin` and `windows` with `CGO_ENABLED=1` and again with `CGO_ENABLED=0` (six runs, the whole listing limited to 10 minutes, gorelease's per-module limit), and takes the union of the modules of every package outside the standard library. `-test` is left off, so test-only dependencies aren't listed. A module is skipped when it's the main module (`Module.Main`), when its path is the repository's path or starts with the repository's path followed by `/`, so a module such as `go.saifmahmud.name/pkgx` isn't mistaken for one of this repo's, or when its path is one a library module was last released under (the paths `check`'s release lookup already finds), for a module still moving to a new repository path.

**When listing fails.** `go list -e` reports most load failures on the packages rather than in its exit status: a missing go.sum entry, a version that doesn't exist and an unpublished sibling version all exit 0, with the failing package's `Error` set and no `Module`. So the lister prints each package's `ImportPath`, `Standard`, `Module`, `Error` and `DepsErrors` with `-json=` naming those fields, and a listing fails when `go list` exits non-zero, or when any package outside the standard library has an `Error`, a non-empty `DepsErrors` or no `Module`. Gathering modules without that check would drop the unresolved dependency silently, and the gate would pass without classifying it. One error is not a failure: a package whose `Error`, or a `DepsErrors` entry, starts with exactly `build constraints exclude all Go files in ` (the go command's error for a package with no file built in that configuration, such as one whose every file imports `"C"`, under `CGO_ENABLED=0`) isn't built in that run, so the run drops it; its module is classified from the runs that build it. The pass then reports a problem on that module's go.mod, "listing dependencies failed", with the collected errors (or the go command's output) as `Detail`, the way `apiMinimum` reports a failed gorelease run (`out.Failed`), and moves on. A listing failure never turns into an error that drops the rest of the report.

**What's classified.** For each listed module, a classifier reads the licence files at the module root in the module cache (pkgsite's `internal/licenses.FileNames`, the names pkg.go.dev reads, such as `LICENSE`, `LICENSE.md`, `COPYING.LESSER`, `LICENSE-APACHE-2.0.txt`, `MIT-LICENSE` and `UNLICENSE`, each matched as a whole name, ignoring case, as pkgsite matches them) and scans each with `licensecheck.Scan`:

- **Not accepted**: a match whose ID isn't on the allowlist. A problem names the dependency, its version and the licence.
- **Unrecognised**: no licence file, or any licence file whose matches cover less than 75% of its text (pkg.go.dev's threshold), even beside a covered one. A problem names the dependency, and the uncovered files or the lack of a licence file.
- Otherwise it passes.

A dependency shows up once per module that builds it, since each go.mod is what a fix would touch. Problems carry the library module's directory in `Module`; `tools/release`'s carry an empty `Module`, since it isn't a library module, and the file `tools/release/go.mod`. The pass runs modules with the same `Jobs` limit as the version checks.

**Shape for testing.** The classifier takes module directories and is unit-tested with plain fixture directories holding licence texts. The lister is injected, as `check.Options.Gorelease` injects gorelease, so the pass's tests use a fake; one narrow integration test runs the real lister over a fixture module to cover the test-only, platform and repository-path cases.

**Deviation, 2026-12-09.** The first file list left out `UNLICENSE`. Task 3.5's run over the repo found `github.com/elnormous/contenttype` v1.0.4, whose only licence file is `UNLICENSE`, reported as unrecognised for httpnegotiation, httpopenapi, httprestclient, httprouter and httproutertest, though its text classifies as Unlicense, which is accepted. Saif decided to read `UNLICENSE` too, as pkg.go.dev does, rather than add an exceptions file.

**Result, 2026-12-09 (task 3.5).** With `UNLICENSE` read, the pass over all 40 library modules and `tools/release` reports no unaccepted or unrecognised licence, so no exception is needed. Rerun after the round 1 review fixes: still 41 targets, 0 problems.

**Review fixes, round 1, 2026-12-09.**
- The first cut accepted a dependency when any one licence file reached 75%, so an unrecognised second file beside an accepted one was ignored, failing open. Every licence file must now reach 75%; otherwise the verdict is unrecognised, naming the uncovered files.
- The first cut matched any file whose name before the first dot was `license`, `licence`, `copying` or `unlicense`. That missed names pkg.go.dev reads (`LICENSE-APACHE-2.0.txt`, which `github.com/xeipuuv/gojsonschema` ships, `LICENSE-MIT`, `MIT-LICENSE`) and scanned Go source such as `license.go` as a licence. The rule is now pkgsite's explicit list, matched whole and ignoring case. It narrows Saif's "UNLICENSE with any extension" to pkgsite's `UNLICENSE` and `UNLICENCE`, which is what "as pkg.go.dev does" means. The pass over all 40 library modules and `tools/release` is still clean.

**Review fixes, round 2, 2026-12-09.**
- Saif's decision: keep pkgsite's exact file-name list, so `unlicense.txt` isn't read; only `UNLICENSE` and `UNLICENCE` are.
- A listing for a `GOOS` that isn't the host's ran with cgo off, the go command's cross-compile default, so files under `//go:build cgo` or importing `"C"` and their imports were dropped; a default macOS build has cgo on. The fixture's `//go:build darwin && cgo` file importing a GPL module was missed with `CGO_ENABLED=0` and is classified now that every listing sets `CGO_ENABLED=1` (`go list` without `-compiled` needs no C compiler).
- A `go list` killed because the context ended came back as a "listing failed" problem with a nil error, against `Check`'s doc. When the context has ended, a listing failure is now the context's error.
- The CI step running `release check` is renamed "Check Versions, Licences and Repo Invariants" (Saif approved).

**Review fixes, round 3, 2026-12-09.**
- Forcing `CGO_ENABLED=1` dropped imports reached only through `//go:build !cgo` files, which a static container build (`CGO_ENABLED=0`) ships. A fixture `!cgo` file importing a GPL module was missed; the lister now runs each `GOOS` with cgo on and off and unions the six listings, and the fixture is classified. GOARCH stays unvaried (noted, not acted on).
- `go list` ran with only the run's context, so a stalled download would hang the pass until the job timeout killed the step and its report. Each run now has its own limit, `licence.DefaultTimeout`, 10 minutes, matching gorelease's per-module limit; passing it fails that module's listing with an error wrapping `licence.ErrTimeout`, a problem, while the run's own context ending stays an error. The lister became `licence.GoList{Go, Timeout}`, whose `List` method is the `Lister`, so a test can run a stand-in that outlives a short timeout.
- `check.Run` ran the licence pass even after a module couldn't be checked, then discarded it. It now skips the pass when any module check errored.

**Review fixes, round 4, 2026-12-09.**
- `go list` inherited the caller's `GOFLAGS`, so `GOFLAGS=-mod=mod` fetched a missing go.sum entry and the pass failed open (the missing-go.sum fixture passed under it). The lister now passes `-mod=readonly`, which wins over `GOFLAGS`.
- A listing failure repeated one root error per importing package and per build. Failures are now keyed on their text and listed once, followed by the builds they occurred in.
- The lister's error wraps follow the constitution: "running go list for %s: %w: %s", with stderr last, and, for the timeout, "%w: running go list for %s: listing took over %s" (the final text since round 6).
- This section described `-f`; the lister uses `-json=` with the five fields its failure detection reads.
- CI's lint step is renamed "Run golangci-lint and Check Tidiness" (Saif approved).

**Review fixes, round 5, 2026-12-09.**
- `Workspace.Check` accepts a module still declaring the path it was last released under, mid-move; the pass skipped only paths under the current repository path, so such a module's own packages, and a sibling required under its released path, would fail for want of a licence file. The lister now skips the main module (`Module.Main`), and `licence.Options.ReleasedPaths`, filled from the release lookup `check.Run` already makes, skips the released paths. A fixture under an old path and a check-level test cover both.
- Any package error failed the listing, including go list's build-constraint exclusion for a dependency that doesn't build in one of the six configurations (a cgo-only dependency under `CGO_ENABLED=0`), so a module with one could never pass. The exclusion now drops the package from that run, matched on the error's exact prefix (above); a fixture dependency whose only file imports `"C"` is classified from the cgo runs.
- Each of the six runs had its own 10-minute limit, so a stalled download could stack past the release-check job's 25 minutes and lose the report. One deadline, `licence.DefaultTimeout`, now covers a module's whole listing.
- proposal.md's Impact now names the two `ci.yaml` step renames, and the `tools/release` README says how `make gowork` runs the command.

### 4. `release gowork` writes go.work from `workspace` discovery

A `gowork` command writes the whole file: a go directive, a blank line, then one `use ( ... )` block with one tab-indented `./<dir>` entry per directory in `GoModDirs`, sorted, matching the committed go.work's layout byte for byte. The go directive is the highest of `.go-version` and the listed modules' go directives at `.go-version`'s language version (round 6): the constitution allows a module at a patch release a dependency forces (`go 1.27.1`), and the go command refuses a go.work whose go line is below a module's. Directives at another language version are ignored; the invariants report them. Reading each listed go.mod's go line doesn't need go.work. It writes go.work only when the bytes differ. The command owns the whole file: a `toolchain`, `godebug` or `replace` line added by hand is dropped, which is intended, since the constitution bans replace directives and the Go version comes only from `.go-version`. The root Makefile's `gowork` target runs it with `go run -C tools/release . gowork`, as `tools-to-scan` already does.

The discovery that fills `GoModDirs` must not need a valid go.work, so a go.work broken by a merge can still be regenerated: the command uses the discovery without parsing the existing file, or `Load` reads go.work after discovery and the command ignores its error. Which of the two is an implementation detail.

Alternative: a shell loop in the Makefile running `go work init` and `go work use`. Rejected: it would be a second module discovery beside `workspace`'s, one that could drift from what the invariant checks; `go work use` appends rather than sorting; and `go work init` writes the running toolchain's version, not `.go-version`'s.

### 5. The constitution lines

Each goes where its neighbours are:

- **Tooling**, Verification: "If a mocked interface changed, make generate first," before `make fix`; the `fix` description gains `go mod tidy`, first and last; the root Makefile's list of targets gains `gowork`. The Documentation bullet saying a new module "registers in go.work" and the tasks rule asking for a "go.work registration" task both say `make gowork` instead.
- **Code standards**: the decorator rule, scoped to `net/http`: a function that takes an `http.Handler` or `http.RoundTripper` (the next one) and returns one wrapping it returns an unexported struct with pointer receivers. An exported adapter type a module offers consumers (`httpserver.MiddlewareFunc`, as `http.HandlerFunc`) isn't a decorator and stays allowed. Echo middleware is exempt: `echo.MiddlewareFunc` is a func type with no interface form, so `httprouter`'s `carry` and `report` return closures by necessity. With that scope the code complies: `httpserver`'s `clientAddress`, `untrusted` and `link`, and `httpclient`'s `link`, are unexported structs with pointer receivers; the two `http.HandlerFunc` closures in `httphealth` are handlers, not decorators: `readiness` (http/httphealth/checker.go) builds its own handler and takes no `http.Handler` to wrap, so it's out of scope.
- **Code standards**: consumer-declared interfaces, beside "A module doesn't import a sibling just to integrate with it", with the exception Saif chose in review: a contract module whose purpose is the interface. `codec.Codec` is that case: `broadcast`, `queue` and `httpnegotiation` consume it, and `codec` declares it beside the implementations, so consumers share one contract. Nothing else in the repo imports a module only for an interface.
- **Code standards**, Godoc bullet: link mentioned symbols with `[Name]`. Ten comment lines do today; the rule applies to new and touched code, with no sweep.

Review fix, round 1, 2026-12-09: the decorator rule first read "a function wrapping an `http.Handler` or `http.RoundTripper`", which also caught a function building and wrapping its own handler, such as httphealth's `readiness`. It now says a decorator takes the next handler or round tripper and returns one wrapping it. The new code's godoc was also brought under the `[Name]` link rule.

None of these gets a lint ban: none names a symbol to ban, which is what the constitution's "prefer a lint ban" rule needs. The decorator rule's reasoning (one shape for every `net/http` wrapper, why Echo is exempt) goes in `docs/middleware.md`, which already explains the middleware chains.

**Review fixes, round 6, 2026-12-09.**
- `gowork` always wrote `go <.go-version>`, so a module at `go 1.27.1` made the generated go.work fail to load (`go list -m`: "module listed in go.work file requires go >= 1.27.1"), though the invariants passed (reproduced in scratch). It now writes the highest go directive at `.go-version`'s language version (Decision 4); a test loads such a workspace with `go list -m`.
- The timeout wrap is now the gerund form, "%w: running go list for %s: listing took over %s"; the round 4 note and task 9.4 state that text.
- `check.Run`'s godoc says it lists and classifies the dependencies of every changed module and of the release tool when `Options.Licences` is set, skipping the pass when a module couldn't be checked; `licence.Options.ReleasedPaths` links `[Options.RepoPath]`.
- Noted, not acted on: gorelease's 10-minute bound and the licence listing's 10-minute bound can run back to back against the release-check job's 25-minute limit. Hitting it needs two independent 10-minute proxy stalls in one run, and the fixes either conflict with round 3's skip of the licence pass after a failed module check or need a workflow change.

**Review fixes, round 7 (final), 2026-12-09.**
- The release-ci delta spec's "go.work can be regenerated" requirement and its "Nothing changed" scenario now describe the go directive Decision 4 writes since round 6, and a "A module at a patch release" scenario covers `.go-version` 1.27 with `logger/go.mod` at go 1.27.1.
- A listing failure, go list exiting non-zero or a package with an error, a dependency error or no module, now wraps the exported sentinel `licence.ErrListing` ("%w: %s", sentinel first), as the constitution's Errors bullet asks of a documented failure mode; the missing-go.sum and go-command-failure tests assert `errors.Is`.

## Risks / Trade-offs

- [`go mod tidy -diff` needs the module proxy, so lint can fail on a proxy outage] → The same lint job already downloads modules for golangci-lint; an outage fails it today.
- [licensecheck v0.3.1 may misclassify an unusual licence text] → The allowlist and the unrecognised rule both fail closed, so a misread can only block, never let an unaccepted licence through. A false block is resolved then, with the exceptions file in Non-Goals.
- [Listing three platforms triples `go list` per module] → Each run reads the same module cache; the cost is seconds per changed module, in a job that already runs gorelease.
- [A dependency may ship a permissive LICENSE beside a GPL-licensed file, such as a vendored component] → Any match outside the allowlist fails the module, which is the safe reading; such a case is decided by hand when it happens.
- [Changing `make/module.mk` lints and tests every module once] → Expected; the tidy check passed on every module beforehand.

## Migration Plan

One pull request. Nothing releases. After merge, a new module's author runs `make gowork` instead of editing go.work.

The written rationale lands during apply, not at archive: the tidy placement (Decision 1) and the licence gate (Decisions 2 and 3) in `docs/release.md`, the decorator rule's reasoning (Decision 5) in `docs/middleware.md`. At archive, design.md records what actually happened.
