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
- **Pull requests:** `release plan` parses `mise.toml` at the base and the head with `github.com/pelletier/go-toml/v2` (maintained, the de facto Go TOML library; Saif chose it over a script comparing `mise ls` output, so the logic is unit-tested in the release tool rather than in shell), and outputs the names of the tools whose pin was added or changed; a removed pin names nothing. The `[tools]` key maps to the binary name by its last path element (`go:go.uber.org/mock/mockgen` gives `mockgen`) and is otherwise the key (`buf`). The job runs `make scan-tools TOOLS="<plan output>"`, which scans only the names it's given that appear in `tools-to-scan`'s list and skips the rest (a shellcheck bump names a tool that isn't Go-built, so nothing is scanned and the job passes); the `.go-version` rule lives in the plan, which then outputs the `go:`-backend names, since only those rebuild with the new Go (prebuilt upstream binaries such as golangci-lint, buf and actionlint don't change with it). The scan fails on any finding (Saif's choice: a tool the pull request didn't bump never blocks it).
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
