# Proposal

## Why

The repo's tools are pinned five different ways: Go by `.go-version`, golangci-lint by an environment variable in one workflow, govulncheck and gorelease by tool directives in `tools/release/go.mod`, modernize and mockgen not at all ("from PATH"), and nothing for actionlint, shellcheck or the protobuf generators. A developer's tools drift from CI's, generated code depends on whoever ran the generator last, and adding the protobuf generators as go.mod tool directives needed two tool modules because buf and protoc-gen-go require different protobuf versions. The hub's convention, every tool on the host pinned per repo by mise and driven by make, removes all of that.

## What Changes

- **mise pins every tool.** A root `mise.toml`, from `~/.ai/examples/mise.toml`: Go from `.go-version` (go.mod and go.work switched off as version sources), and `[tools]` pins for golangci-lint, modernize, mockgen, govulncheck, gorelease, buf, protoc-gen-go, actionlint and shellcheck. Each tool installs on its own, so the protobuf version clash is gone. `mise install` is the one setup step.
- **make drives them.** A shared `make/module.mk` holds the per-module targets (`fix`, `lint`, `test`, `test-short`, `generate`, `vulncheck`), each running the mise-pinned tool with `GOTOOLCHAIN=local` and `GOWORK` off by default, overridable for workspace runs. Every library module and `tools/release` gets a two-line `Makefile` including it, so `~/.ai/tools/go_verify.py` and CI run the same targets. A root `Makefile` adds the repo-wide targets: `sweep` (test-short across `go.work`, in workspace mode), `check-generated`, `lint-ci` (actionlint and shellcheck) and the tool scan's `tools-to-scan` and `scan-tools`.
- **CI installs from the same file.** Every job sets its tools up with `jdx/mise-action`, installing only what it runs, and calls the make targets. The golangci-lint version variable, golangci-lint-action and setup-go go; the Go module cache stays through `actions/cache`.
- **govulncheck and gorelease move from `tools/release/go.mod` to mise** (Saif's choice). The release tool stops building gorelease itself and finds both on PATH; the release-tool action builds only the release tool. `tools/release/go.mod` loses its tool directives, and Dependabot's gorelease exception goes.
- **The tools mise pins are scanned.** Moving the scanners out of go.mod would stop the weekly scan covering them, so it scans every Go-built tool's binary (`govulncheck -mode=binary`, the vulnerable symbols it links) beside the modules. A pull request scans, and fails on, only the tools whose pin it changes, or all of them when it changes `.go-version` (Saif's choice).
- **Generated protobuf code is checked.** `make check-generated` runs, in every library module holding a `buf.gen.yaml`, the buf `go:generate` directives with mise's buf and protoc-gen-go, and fails when that changes or adds a file. It runs on every pull request, inside `CI OK`, and on every push to main before releases are created. CI also runs actionlint and shellcheck (`make lint-ci`), pinned like the rest.
- **Every library module has a Makefile, and it bumps nothing.** The release check's invariants require a root Makefile including `make/module.mk`. A change to only a module's root Makefile, or to `mise.toml` or `make/module.mk`, selects modules for lint and test with no version rules (Saif's choice), so this change releases nothing.
- **The written rules follow:** the constitution's Tooling, Versioning, Module layout and Testing rules, CLAUDE.md, the root README, `docs/release.md` and `tools/release/README.md`.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `release-ci`: a module's root Makefile, `mise.toml` and `make/module.mk` need no VERSION bump; every library module needs a Makefile; the scans use mise's scanner and cover the tools `mise.toml` pins; generated protobuf code is checked on pull requests and before publishing.

## Impact

- Library modules: each gains a two-line `Makefile`. No Go code, go.mod or exported API changes, and no VERSION bumps or releases (design.md Decision 5); the commit appears in each module's next release notes.
- `tools/release` (not a library module, never released): go.mod loses its two tool directives and gains `github.com/pelletier/go-toml/v2` for comparing pins; it gains a Makefile; its code changes for the Makefile invariant and version exception (design.md Decision 5), gorelease from PATH (Decision 2), and scanning mise's binaries plus the plan's tool outputs (Decision 6).
- New root files: `mise.toml`, `Makefile`, `make/module.mk`, `make/check-generated.sh`.
- `.github/workflows/ci.yaml`, `release.yaml` and `vulncheck.yaml`, `.github/actions/release-tool`, `.github/dependabot.yaml`.
- `openspec/config.yaml`, `CLAUDE.md`, `README.md`, `docs/release.md`, `tools/release/README.md`.
- No new dependencies in any library module; `tools/release` gains go-toml (Saif's choice). The tools themselves are the same ones, now pinned in one place.
