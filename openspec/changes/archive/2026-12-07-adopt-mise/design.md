# Design

## Context

See proposal.md for why. The decisions below were settled with Saif on 2026-12-07; where a choice was proposed and not argued over, it says so.

How tools are pinned today (origin/main):

- Go: `.go-version`, read by `actions/setup-go` in every job, which also caches the module and build caches.
- golangci-lint: `GOLANGCI_LINT_VERSION: v2.15.0` in `ci.yaml`, run by `golangci/golangci-lint-action`, which caches its analysis cache.
- govulncheck and gorelease: `tool` directives in `tools/release/go.mod` (`golang.org/x/vuln` v1.10.0, `golang.org/x/exp` v0.0.0-20261204235906-32bfc6760be1), built by `.github/actions/release-tool` and cached. The release tool takes their paths through `--govulncheck` and `--gorelease`; without `--gorelease`, `check` builds gorelease itself from that go.mod (`gorelease.Build`, `check.go:98`), as its non-short tests do. The weekly scan covers them with `govulncheck ./... tool`.
- modernize and mockgen: unpinned; the constitution says mockgen comes from PATH.
- buf, protoc-gen-go, actionlint, shellcheck: unpinned. The committed generated files were made with buf 1.75.0 and protoc-gen-go v1.36.12. A spike (`.scratch/2026-12-07-check-generated/`) found the two can't share one go.mod, and buf 1.74.0 regenerates the `descriptors.binpb` fixtures differently. Three of the four `buf.gen.yaml` directories have a `buf.lock` with registry dependencies.
- No Makefile anywhere; `~/.ai/tools/go_verify.py` expects one per module.
- release-ci counts every file in a module for version rules; the constitution's Versioning bullet says every PR changing a module's files bumps its VERSION. The local go.work sweep is the early warning for siblings that upgrade later (docs/release.md).

## Goals / Non-Goals

**Goals:**

- One file pins every tool a developer or CI runs, mise included; `mise install` gives a developer CI's versions.
- Local runs and CI run the same make targets.
- No library module releases because of this change.

**Non-Goals:**

- The create-go-project skill's templates: scaffolded projects pin their own tools; changing the skill is its own change.
- Dependabot for mise pins: there's no mise ecosystem; pins are bumped by hand, like `.go-version`.
- Offline builds and credential stripping from the hub's `common.mk`: no private modules, no secrets in tasks.
- A merge queue.

## Decisions

### 1. mise.toml

Copied from `~/.ai/examples/mise.toml`: `idiomatic_version_file_enable_tools = ["go"]`, with `go:go.mod` and `go:go.work` disabled so only `.go-version` sets Go, and `min_version` set to the mise version CI pins (Decision 4). `[tools]`, at today's versions:

| Tool | Pin |
|---|---|
| golangci-lint | 2.15.0 |
| modernize | `go:golang.org/x/tools/go/analysis/passes/modernize/cmd/modernize` v0.53.0 |
| mockgen | `go:go.uber.org/mock/mockgen` v0.6.0 |
| govulncheck | `go:golang.org/x/vuln/cmd/govulncheck` v1.10.0 |
| gorelease | `go:golang.org/x/exp/cmd/gorelease` v0.0.0-20261204235906-32bfc6760be1 |
| buf | 1.75.0 |
| protoc-gen-go | `go:google.golang.org/protobuf/cmd/protoc-gen-go` v1.36.12 |
| actionlint | 1.7.12 |
| shellcheck | 0.12.0 |

Go-backend tools build with the Go from `.go-version`, each in its own module graph, which removes the buf and protoc-gen-go clash. Saif chose to move govulncheck and gorelease here too.

### 2. gorelease comes from mise only

The release tool stops building gorelease: `--gorelease` defaults to `gorelease` on PATH (mise's), and `gorelease.Build` goes. Its tests that need gorelease use the binary on PATH and skip under `-short`, as they skip today. The memory-cap remedy message names `mise.toml` instead of tools/release's x/exp pin. `--govulncheck` likewise defaults to `govulncheck` on PATH.

### 3. make: a shared include and a Makefile per module

`make/module.mk` holds the per-module targets, run from the module's directory with `GOTOOLCHAIN=local` and `GOWORK ?= off`:

- `fix`: `modernize -fix ./...`, then `golangci-lint run --fix ./...`;
- `lint`: `golangci-lint run ./...`;
- `test`: `go test -count=1 ./...`; `test-short`: the same with `-short`;
- `generate`: `go generate ./...`;
- `vulncheck`: `govulncheck ./...`.

`GOWORK` defaults to off, so a module builds as a consumer builds it and as CI runs it; it's overridable, so a multi-tier change can test against an unreleased sibling with `make test GOWORK=$(git rev-parse --show-toplevel)/go.work`. Each library module and `tools/release` gets a two-line `Makefile`: `REPO_ROOT := $(shell git rev-parse --show-toplevel)` and `include $(REPO_ROOT)/make/module.mk`, the same at any depth; a module needing more adds targets below the include. The root `Makefile`:

- `sweep`: `make -C <dir> test-short GOWORK=$(REPO_ROOT)/go.work` for every directory `GOWORK=$(REPO_ROOT)/go.work go list -m` finds, so the sweep keeps its workspace early warning, reporting each and failing at the end if any failed;
- `check-generated`: Decision 7;
- `lint-ci`: `actionlint`, and `shellcheck` on the repo's shell scripts;
- `tools-to-scan`, `scan-tools`: Decision 6.

Saif chose a Makefile per module over one root Makefile so go_verify.py and the hub's unit convention work unchanged.

### 4. CI on mise

Every job checks out, then `jdx/mise-action` (SHA-pinned, with `version:` pinning mise itself and `cache_key` naming the job, so jobs installing different tools don't share one cache entry) with `install_args` naming only what it runs, then the make target:

- `lint`: `go golangci-lint`, `make -C <module> lint`;
- `test`: `go`, `make -C <module> test`;
- `vulncheck`: `go govulncheck`, `make -C <module> vulncheck`;
- `release-check`: `go gorelease`, the release tool with gorelease from PATH;
- `tools-release`: `go golangci-lint govulncheck gorelease`, `make -C tools/release lint test vulncheck` (its gorelease-backed tests run in full here, so gorelease must be installed; they never skip for a missing binary, which would hide the gap);
- `generated`: Decision 7;
- `scan-tools`: Decision 6;
- `lint-ci`: `actionlint shellcheck`, `make lint-ci`.

`actions/cache` restores what setup-go and golangci-lint-action cached: `GOMODCACHE`, `GOCACHE` and `~/.cache/golangci-lint`, keyed on the module's `go.sum`, `.go-version` and `mise.toml`. `GOLANGCI_LINT_VERSION`, golangci-lint-action and setup-go go. `.github/actions/release-tool` builds only the release tool, with Go from mise. `CI OK` needs the new jobs.

### 5. Module Makefiles and tool configuration don't bump versions

Adding a Makefile to 37 modules would otherwise change each one, needing a VERSION bump and publishing an identical release (Saif chose no bump). The release tool's change detection leaves out the `Makefile` at a module's root: a change to it alone selects the module for lint and test with no version rules; with other files changed, version rules apply as today. A Makefile deeper in the module (`testdata/Makefile`) counts as usual. `mise.toml` and `make/module.mk` join root configuration. The invariants require a root Makefile that includes `make/module.mk`, so a module can't skip it or replace it with its own targets. The spec's selection and VERSION-increase requirements and the constitution's Versioning bullet say so.

A Makefile is still in the module's zip, since the go command packs every file; harmless to consumers. The commit adding them appears in every module's next release notes, since notes list commits touching the module's directory.

### 6. Scanning the pinned tools

govulncheck's binary mode (`-mode=binary`) reports the vulnerable symbols a binary links; reachability can't be judged without the source, so a linked vulnerable symbol counts. The release tool's parser keeps findings that name a function, which binary mode reports; a test feeds it binary-mode output.

- **The list, in one place:** `make tools-to-scan` prints `name=path` for every `[tools]` entry, taking the binary path from `mise which <tool>` (the tool's main binary; buf's is `buf`) and keeping those `go version -m` recognises as Go-built (all but shellcheck). Both callers below use it.
- **Names:** a tool is named by the binary `mise which` resolves (`mockgen`, `buf`), the name both the plan and `tools-to-scan` use.
- **Pull requests:** `release plan` parses `mise.toml` at the base and the head with `github.com/pelletier/go-toml/v2` (maintained, the de facto Go TOML library; Saif chose it over a script comparing `mise ls` output, so the logic is unit-tested in the release tool rather than in shell), and outputs the names of the `go:`-backend tools whose pin was added or changed; a removed pin names nothing, and prebuilt tools (golangci-lint, buf, actionlint) are never named, since their upstream binaries link whatever standard library upstream built with and can't be fixed here. Saif decided this during implementation, after this change's own pull request, which adds every pin, found standard-library advisories in all three at their newest releases. The weekly scan still covers them. The `[tools]` key maps to the binary name by its last path element (`go:go.uber.org/mock/mockgen` gives `mockgen`) and is otherwise the key (`buf`). The job runs `make scan-tools TOOLS="<plan output>"`, which scans only the names it's given that appear in `tools-to-scan`'s list and skips the rest (a shellcheck bump names a tool that isn't Go-built, so nothing is scanned and the job passes); the `.go-version` rule lives in the plan, which then outputs the `go:`-backend names, since only those rebuild with the new Go (prebuilt upstream binaries such as golangci-lint, buf and actionlint don't change with it). The scan fails on any finding (Saif's choice: a tool the pull request didn't bump never blocks it).
- **Weekly:** `vulncheck.yaml` passes every listed tool to the release tool's `vulncheck --binary <name>=<path>` (repeatable), which reports each as a tool beside the modules in the same issue; a binary scan that fails to run marks the report incomplete, as a module's does.
- `tools/release`'s source scan drops the `tool` pattern (there are no tool directives left) and its doc comment changes to match.

### 7. Checking generated code

`make check-generated` runs `make/check-generated.sh`, rewritten from the spike's script:

- it finds owners through `GOWORK=$(REPO_ROOT)/go.work go list -m` (the modules in `go.work`; the root has no go.mod, so it sets the workspace itself whatever the job's `GOWORK`) holding a `buf.gen.yaml`, so a stray `buf.gen.yaml` outside every module is an error naming it, not an endless walk;
- for each, `go generate -run buf ./...` with `GOWORK=off`;
- it records `git status --porcelain` for those module directories before and after, and fails on any difference, printing `git status --short` and `git diff` for them, so a developer's unrelated dirty files don't fail it;
- portable to macOS's bash 3.2 (no `mapfile`).

`-run buf` matches both `//go:generate buf generate` and the fixtures' `sh -c "cd testdata && buf generate && …"`, so mocks are left alone. The `generated` job installs `go buf protoc-gen-go` and caches `~/.cache/buf` keyed on the `buf.lock` files; `release.yaml` runs the same job, with `contents: read`, and `Publish releases` needs it. The spike proved the method on a clean tree and on committed drift; a comment-only `.proto` edit passes, since it doesn't change generated code.

### 8. The written rules

Durable rationale goes to `docs/release.md` at archive: why module Makefiles and tool configuration are unversioned (Decision 5), and why tool binaries are scanned the way they are (Decision 6). Updated in this change:

- `openspec/config.yaml`: Tooling (tools pinned in `mise.toml`, Go from `.go-version`, run through make targets; the verification chain names them), Versioning (a module's root Makefile doesn't need a bump), Module layout (`Makefile` required), Testing and the skills bullet (mockgen from mise, not PATH; skills keep their own go.mod pin).
- `CLAUDE.md`: Build and test points at `mise install` and the make targets.
- `README.md`: adding a module includes its Makefile.
- `docs/release.md`: the root-configuration list, why govulncheck was a tool directive, and the cached binaries.
- `tools/release/README.md`: the root-configuration list, where gorelease and govulncheck come from, and the release-tool action's description.
- `.github/dependabot.yaml`: the gorelease allow entry goes.

## Risks / Trade-offs

- [Go-backend tools compile on a cold runner] → mise-action caches per job; each job installs only what it runs.
- [A module's Makefile drifts from module.mk] → the invariant requires the include; targets are only ever added below it.
- [Binary scans flag linked symbols upstream can't fix] → a pull request fails only on tools it bumped; others surface in the weekly issue.
- [The Buf Schema Registry is down] → the generated-code check fails `CI OK` and blocks a publish; the buf cache usually avoids the fetch, and re-running the publish after an outage releases what was missed.
- [Pins drift without Dependabot] → the weekly scan flags vulnerable tools; bumps are deliberate.

## Migration Plan

One pull request: `mise.toml`, the Makefiles, CI, the release tool's changes and the rules together, since CI on mise needs `mise.toml` and the release check must accept the Makefiles in the same run. No library module releases, and no module's VERSION changes. Developers run `mise install` once after it merges.

## Decided during implementation

- **Pull requests scan only `go:`-backend tools** (Saif, 2026-12-07). This change's own pull request adds every pin, so the plan as first written named all nine tools, and the scan failed on actionlint 1.7.12, golangci-lint 2.15.0 (both the newest upstream releases, with standard-library advisories from the Go they were built with) and buf 1.75.0. A pull request can't fix a prebuilt upstream binary, so `release plan` now names only `go:` tools whose pin was added or changed, or all of them on a `.go-version` change; prebuilt tools are covered by the weekly scan alone. Decision 6 and the release-ci delta say so.

## Review fixes (round 1, 2026-12-07)

1. `plan.BumpedTools` named every changed pin, prebuilt ones included. It now skips any key without the `go:` backend, per the decision above. tools_test.go: a prebuilt bump or addition names nothing, a removed `go:` pin names nothing, a `.go-version` change beside a prebuilt bump names only the `go:` tools, and no base file names only `go:` tools. On this branch `release plan` outputs `gorelease govulncheck mockgen modernize protoc-gen-go`, and `make scan-tools` with that list passes. tools/release/README.md updated.
2. mise-action's default cache key hashes mise's config files and `.tool-versions` (its `config-hash.ts` at v5.5.0), not `.go-version`, so after a Go bump the restored `go:` tools would be builds from the old Go, which mise keeps as installed. Every `cache_key` whose job installs `go:` tools (ci.yaml's vulncheck, release-check, tools-release, generated and scan-tools; release.yaml's generated; vulncheck.yaml) now appends `hashFiles('.go-version')`.
3. vulncheck.yaml turned an empty tools list into `--binary ""`, which the release tool rejects. The loop skips empty lines.
4. `make tools-to-scan` mapped keys to names in shell, duplicating the plan's mapping, and needed jq. A `mise` package in the release tool now owns the pins (`Pins`), the name mapping (`BinaryName`, `IsGoBackend`) and the binary lookup (`GoBinaries`, `mise which` plus `debug/buildinfo` in place of `go version -m`); `plan` uses it, and a new `release tools` command prints `name=path` for every Go-built pin. `make tools-to-scan` runs it with `go run`, and vulncheck.yaml calls the built release tool's `tools` directly. jq is gone. This replaces Decision 6's "the list, in one place" shell listing with the release tool, the same list from one implementation.
5. Doc comments this change pushed past 120 columns (vulncheck.Run, vulncheck.ScanBinaries, plan.BumpedTools, check.go's goreleaseRunner, mise.GoBinaries) are rewrapped.
6. The vulncheck report said "scanned N modules" and "in N modules" with tools counted in; it now says "modules and tools" ("module or tool" for one), and the incomplete-report warning says "modules or tools".

## Review fixes (round 2, 2026-12-07)

1. Superseded by round 3, finding 1: CI keyed every cache on the newest Go patch from go.dev, which disagreed with mise's own resolution.
2. Superseded by round 3, finding 1: the mise version moved to `mise.toml`'s `min_version`, read by a python step that round 3 replaced.
3. `mise.BinaryName` took the last path element, so `go:github.com/goreleaser/goreleaser/v2` named `v2`. It now drops a major version suffix first, through `golang.org/x/mod/module.SplitPathVersion` (already a dependency), covering `/vN` and gopkg.in's `.vN`. Test cases for both and for a `/v4/cmd/migrate` path.
4. `mise.GoBinaries` dropped a tool on any `buildinfo.ReadFile` error. It now opens the file itself, so a missing or unreadable binary is an error naming the tool, and treats only `buildinfo.Read` failing as "not a Go executable". Tests for a missing binary and an unreadable one (skipped when run as a user who can read anything).
5. In jobs installing `go:` tools, mise-action filled `~/go/pkg/mod` with read-only files before `actions/cache` restored over them. The cache step now comes before mise-action in every job that has one, for one order everywhere.

## Review fixes (round 3, 2026-12-07)

1. (And 2, 7.) Round 2 resolved the Go patch from go.dev with python, with no timeout or retry, in every job, and the key could name a patch mise itself hadn't resolved, saving an old Go under a new key. Now mise resolves it and every job installs exactly what its key names. mise satisfies a fuzzy version with any match it already has (checked in an isolated data directory: `shellcheck = "0"` with 0.10.0 installed stayed on 0.10.0 through `mise install` until `mise upgrade` moved it to 0.12.0), so a restored cache can't be left to pick the Go. Each job:
   - reads the mise version with `make ci-mise-version`, a sed of `mise.toml`'s documented `min_version` line, so the version is written only there;
   - runs mise-action with `install` and `cache` off;
   - resolves the patch with `make ci-go-patch`: `mise latest go@<.go-version>` with mise's 20-second remote-version timeout, three tries with a growing pause, then a failure saying so (lint-ci, which installs no Go, skips it);
   - restores `~/.local/share/mise` with `actions/cache`, keyed on the job, the patch, its tools and `mise.toml`, with no restore-keys, which would bring back another patch or another job's tools; then the module and build cache, both before anything installs (round 2, finding 5);
   - installs `go@<patch>`, then its other tools, so the `go:` tools build with that Go; the scan jobs install every pin.

   The release-tool action does the same: it resolves the patch (or takes the caller's, `go-version`, when the caller set mise up), keys the release binary's cache on it, and on a miss restores mise's data directory and installs that Go before building. So a new Go patch rebuilds the release tool, the `go:` tools and every cache entry. The steps repeated in every job; round 4 moved them into a composite action.
3. `go generate -run buf` matched any directive containing "buf", and comparing `git status --porcelain` missed a further change to an already-changed file. The script now runs `-run 'buf (generate|build)'` and records one "<content hash> <path>" line per file in the modules that differs from HEAD or is untracked, before and after, failing on any difference and naming each file that changed, a hand edit that generation reverts included. Task 1.4's cases pass again, and new ones: a dirty generated file changed further fails, a reverted hand edit fails naming the file, and a `mockgen -source=buffer.go` directive isn't run.
4. `isGoExecutable` treated every `buildinfo.Read` error as "not Go". Only buildinfo's "not a Go executable" now means skip; its value is unexported but pinned by `go:linkname`, so the text is stable. A truncated file ("unrecognized file format"), a script, or a missing or unreadable binary is an error naming the tool. The tests' non-Go executable is now the test binary with its build-info marker overwritten (`fixture.NotGoExecutable`); mise's shellcheck is still left out.
5. `make scan-tools` skipped a name `tools-to-scan` didn't list. It now fails naming it, since the plan names only `go:` tools and a missing one means drift; task 2.3's shellcheck check now expects that failure.
6. A scanned binary's Result.Dir was its bare name, the module directories' namespace. It is now `tool:<name>` (`vulncheck.ToolPrefix`) in headings and marker keys, and keys split at their last colon, since advisory IDs have none. A test shows a tool's advisory reported apart from a module of the same name.
7. See 1.
8. `GOWORK ?= off` yields to an exported GOWORK. Documented in `make/module.mk` and CLAUDE.md: an exported GOWORK wins, so unset it to match CI. No behaviour change.

## Review fixes (round 4, 2026-12-07)

1. macOS ships GNU Make 3.81, which ignores `.SHELLFLAGS`, so the root Makefile's recipes ran without `-euo pipefail` and `sweep` passed with "0 module(s) swept" when `go` was missing. Every multi-command recipe now starts with `set -euo pipefail;` and `.SHELLFLAGS` is gone; `sweep` also fails when `go list -m` finds no modules, and `scan-tools` stops with tools-to-scan's own error. With `PATH=/usr/bin:/bin` under `/usr/bin/make` (3.81, macOS's bash 3.2), both now fail on `go: command not found`.
2. Round 3's `splitKey` panicked on a marker entry with no colon, and the marker sits in a hand-editable issue body. `ParseMarker` now treats a marker holding an entry that's neither a digest nor `dir:ID` as no marker, so the body is replaced without a comment, as the hand-edited-body scenario says. Tests for ParseMarker and for Reconcile with such a body.
3. `make ci-mise-version` printed nothing when the sed didn't match, which would have given mise-action an empty version and the latest mise. It now fails, saying no `min_version = "<version>"` line was found.
4. `.editorconfig` had no Makefile section, so editors would indent the tab-indented recipes with spaces. It gains the hub template's `[{Makefile,*.mk}]` section with `indent_style = tab`; shell scripts keep the 2-space default, and `make/check-generated.sh` is reindented to match.
5. `plan.BumpedTools`'s wraps say what failed: "reading the merge base's pins" and "reading HEAD's pins".
6. `make ci-go-patch` paused after its last failed try; it now pauses only between tries (a lookup that always fails takes 15 seconds, not 30).
7. The tool setup repeated in every job is now `.github/actions/mise-tools`, per the CI rules' shared-steps rule. Inputs: `job` (the cache key's name), `tools` (mise.toml keys besides Go, or `all`) and `go` (`false` for lint-ci); output: `go-version`. It holds the steps round 3 describes: mise from `min_version`, mise-action with install and cache off, the Go patch from mise, the data-directory cache, then Go and the tools. A job's own module and build cache restores before it, since installing `go:` tools fills the module cache. The release-tool action uses it too, or takes a caller's `go-version` when the caller already ran it; `plan` and `publish` now install Go through it on every run, restored from its cache, since the release binary's key needs the patch before the hit is known. `jdx/mise-action` is referenced only in mise-tools.

## Review fixes (round 5, 2026-12-07)

1. The Makefile invariant accepted any include naming `make/module.mk`, so `include ../make/module.mk`, which breaks in a nested module, a recipe line or a line inside a define block passed. It now requires `workspace.ModuleIncludeLine`, `include $(REPO_ROOT)/make/module.mk`, at the start of a line and outside define blocks, and the problem names that line. Tests for a relative path (top-level and nested), a bare path, a recipe line, an indented line and a define block.
2. Dropping golangci-lint-action and setup-go lost their problem matchers, so lint and test failures stopped annotating the pull request. `.github/matchers/golangci-lint.json` reads golangci-lint's `<path>:<line>:<col>: <message>` lines, and `make lint` now passes `--path-mode=abs`, since lint runs in the module's directory and an absolute path inside the workspace is what the runner maps to a repository file. `.github/matchers/go-test.json` reads testify's failures, every test failure here going through testify: the `Error Trace` line's file and line (absolute already) and the `Error:` line's message, with a second pattern for a failure reported through one helper frame. Compile errors, which go prints relative to the module, aren't matched; the lint job's typecheck reports them with absolute paths. The lint, test and tools-release jobs register them.
3. Binary-scan findings were called reachable, but binary mode only shows that a binary links a vulnerable symbol. The report, the issue title ("Vulnerabilities in dependencies and tools"), the label's description and the closing and change comments now say "found", and each tool's section says its findings are linked symbols, reachable or not. Module findings are still filtered to reachable ones, as before.
4. The mise-tools cache key derived binary names in shell, a second key-to-name mapping. It now hashes the raw `tools` input.

Not acted on: `mise.BinaryName`'s major-version handling stays (round 2).

## Outcome

Shipped as one pull request, as the Migration Plan said, with no library module release. Deviations from the reviewed proposal, each recorded above: pull requests scan only `go:`-backend tools (Saif's call during implementation); Go's patch comes from `mise latest` and every cache keys on it, through a `mise-tools` composite action; the release tool lists the tools to scan (`release tools`); problem matchers restore lint and test annotations. Durable rationale went to `docs/release.md` (unversioned Makefiles and tool configuration; how and why tool binaries are scanned).

Open follow-ups:

- The workflows had only been linted when this was archived; the pull request's first run is their first real one, and the weekly workflow runs only once merged.
- The first weekly run re-files findings in gorelease's and govulncheck's dependencies from `tools/release` to `tool:gorelease` and `tool:govulncheck`, posting one change comment.
- The create-go-project skill's templates still pin tools their own way (Non-Goals).
- Compile errors in go test output aren't matched as annotations (paths relative to the module).
