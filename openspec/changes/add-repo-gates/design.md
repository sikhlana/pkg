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

`make lint` gains `go mod tidy -diff` after golangci-lint, and `make fix` runs `go mod tidy` before modernize. CI's per-module lint jobs, and `tools/release`'s job, pick it up with no workflow edit; a developer's `make lint` fails the same way; and `make fix` repairs it.

Alternative: a tidy pass in `release check`. Rejected: check runs once over all changed modules in one job, so a failure would read as a release problem, and a developer would need the release tool to see it. Tidiness is a property of a module's files, as lint findings are.

`go mod tidy` under `GOWORK=off` resolves siblings from the module proxy, the way a consumer does; lint jobs already have network access for golangci-lint's module loading.

### 2. Licences are classified with `github.com/google/licensecheck`

`tools/release` gains `github.com/google/licensecheck` v0.3.1. It's the classifier pkg.go.dev uses to decide which licences it displays, its built-in set has every licence on the accepted list (MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0, Zlib, Unlicense, CC0-1.0, MPL-2.0) under those IDs, and it has no dependencies of its own. Its last release is from 2020; it's stable rather than abandoned, and pkgsite still requires it. Hand-rolling licence detection (matching SPDX headers or file names) is the fiddly, solved problem the constitution says to take a library for.

Alternative: go-licenses (see Context). Also rejected: a pinned scanner binary such as trivy, which would pull a large dependency tree into the tool scan for one check.

### 3. The licence pass: an allowlist over what consumers build

**Policy (Saif's choice, from review):** an allowlist. A licence ID passes only if it's MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0, Zlib, Unlicense, CC0-1.0 or MPL-2.0. A denylist of copyleft families was the first draft; review found it let restrictive licences that aren't copyleft (licensecheck knows the Commons Clause and the PolyForm licences) and weak copyleft other than MPL through silently. MPL-2.0 is accepted: its copyleft is per file, it doesn't reach a consumer's own code, and it's common in Go's ecosystem.

**What's listed.** For each changed library module (`plan.Changed`) and for `tools/release`, a lister runs `go list -e -deps -f` over the module's packages with `GOWORK=off`, once each for `GOOS=linux`, `darwin` and `windows`, and takes the union of the modules of every package outside the standard library. `-test` is left off, so test-only dependencies aren't listed. A module is skipped when its path is the repository's path or starts with the repository's path followed by `/`, so a module such as `go.saifmahmud.name/pkgx` isn't mistaken for one of this repo's.

**When listing fails.** `go list -e` reports most load failures on the packages rather than in its exit status: a missing go.sum entry, a version that doesn't exist and an unpublished sibling version all exit 0, with the failing package's `Error` set and no `Module`. So the lister prints each package's `ImportPath`, `Standard`, `Module`, `Error` and `DepsErrors` (`-json`, or `-f` printing those fields), and a listing fails when `go list` exits non-zero, or when any package outside the standard library has an `Error`, a non-empty `DepsErrors` or no `Module`. Gathering modules without that check would drop the unresolved dependency silently, and the gate would pass without classifying it. The pass then reports a problem on that module's go.mod, "listing dependencies failed", with the collected errors (or the go command's output) as `Detail`, the way `apiMinimum` reports a failed gorelease run (`out.Failed`), and moves on. A listing failure never turns into an error that drops the rest of the report.

**What's classified.** For each listed module, a classifier reads the licence files at the module root in the module cache (`LICENSE`, `LICENCE`, `COPYING`, each with any extension, matched case-insensitively) and scans each with `licensecheck.Scan`:

- **Not accepted**: a match whose ID isn't on the allowlist. A problem names the dependency, its version and the licence.
- **Unrecognised**: no licence file, or no file whose matches cover at least 75% of its text (pkg.go.dev's threshold). A problem names the dependency as unrecognised.
- Otherwise it passes.

A dependency shows up once per module that builds it, since each go.mod is what a fix would touch. Problems carry the library module's directory in `Module`; `tools/release`'s carry an empty `Module`, since it isn't a library module, and the file `tools/release/go.mod`. The pass runs modules with the same `Jobs` limit as the version checks.

**Shape for testing.** The classifier takes module directories and is unit-tested with plain fixture directories holding licence texts. The lister is injected, as `check.Options.Gorelease` injects gorelease, so the pass's tests use a fake; one narrow integration test runs the real lister over a fixture module to cover the test-only, platform and repository-path cases.

### 4. `release gowork` writes go.work from `workspace` discovery

A `gowork` command writes the whole file: `go <.go-version>`, a blank line, then one `use ( ... )` block with one tab-indented `./<dir>` entry per directory in `GoModDirs`, sorted, matching the committed go.work's layout byte for byte. It writes go.work only when the bytes differ. The command owns the whole file: a `toolchain`, `godebug` or `replace` line added by hand is dropped, which is intended, since the constitution bans replace directives and the Go version comes only from `.go-version`. The root Makefile's `gowork` target runs it with `go run -C tools/release . gowork`, as `tools-to-scan` already does.

The discovery that fills `GoModDirs` must not need a valid go.work, so a go.work broken by a merge can still be regenerated: the command uses the discovery without parsing the existing file, or `Load` reads go.work after discovery and the command ignores its error. Which of the two is an implementation detail.

Alternative: a shell loop in the Makefile running `go work init` and `go work use`. Rejected: it would be a second module discovery beside `workspace`'s, one that could drift from what the invariant checks; `go work use` appends rather than sorting; and `go work init` writes the running toolchain's version, not `.go-version`'s.

### 5. The constitution lines

Each goes where its neighbours are:

- **Tooling**, Verification: "If a mocked interface changed, make generate first," before `make fix`; the `fix` description gains `go mod tidy`; the root Makefile's list of targets gains `gowork`. The Documentation bullet saying a new module "registers in go.work" and the tasks rule asking for a "go.work registration" task both say `make gowork` instead.
- **Code standards**: the decorator rule, scoped to `net/http`: a function wrapping an `http.Handler` or `http.RoundTripper` returns an unexported struct with pointer receivers. An exported adapter type a module offers consumers (`httpserver.MiddlewareFunc`, as `http.HandlerFunc`) isn't a decorator and stays allowed. Echo middleware is exempt: `echo.MiddlewareFunc` is a func type with no interface form, so `httprouter`'s `carry` and `report` return closures by necessity. With that scope the code complies: `httpserver`'s `clientAddress`, `untrusted` and `link`, and `httpclient`'s `link`, are unexported structs with pointer receivers; the two `http.HandlerFunc` closures in `httphealth` are handlers, not decorators.
- **Code standards**: consumer-declared interfaces, beside "A module doesn't import a sibling just to integrate with it", with the exception Saif chose in review: a contract module whose purpose is the interface. `codec.Codec` is that case: `broadcast`, `queue` and `httpnegotiation` consume it, and `codec` declares it beside the implementations, so consumers share one contract. Nothing else in the repo imports a module only for an interface.
- **Code standards**, Godoc bullet: link mentioned symbols with `[Name]`. Ten comment lines do today; the rule applies to new and touched code, with no sweep.

None of these gets a lint ban: none names a symbol to ban, which is what the constitution's "prefer a lint ban" rule needs. The decorator rule's reasoning (one shape for every `net/http` wrapper, why Echo is exempt) goes in `docs/middleware.md`, which already explains the middleware chains.

## Risks / Trade-offs

- [`go mod tidy -diff` needs the module proxy, so lint can fail on a proxy outage] → The same lint job already downloads modules for golangci-lint; an outage fails it today.
- [licensecheck v0.3.1 may misclassify an unusual licence text] → The allowlist and the unrecognised rule both fail closed, so a misread can only block, never let an unaccepted licence through. A false block is resolved then, with the exceptions file in Non-Goals.
- [Listing three platforms triples `go list` per module] → Each run reads the same module cache; the cost is seconds per changed module, in a job that already runs gorelease.
- [A dependency may ship a permissive LICENSE beside a GPL-licensed file, such as a vendored component] → Any match outside the allowlist fails the module, which is the safe reading; such a case is decided by hand when it happens.
- [Changing `make/module.mk` lints and tests every module once] → Expected; the tidy check passed on every module beforehand.

## Migration Plan

One pull request. Nothing releases. After merge, a new module's author runs `make gowork` instead of editing go.work.

The written rationale lands during apply, not at archive: the tidy placement (Decision 1) and the licence gate (Decisions 2 and 3) in `docs/release.md`, the decorator rule's reasoning (Decision 5) in `docs/middleware.md`. At archive, design.md records what actually happened.
