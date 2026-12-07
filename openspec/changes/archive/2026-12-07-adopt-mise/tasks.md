# Tasks

## 1. mise and make

- [x] 1.1 Add `mise.toml` per design.md Decision 1, from `~/.ai/examples/mise.toml`, with `min_version` matching the mise version task 3.1 pins. Verify `mise install` installs every tool and each reports its pinned version, with `go version` matching `.go-version`.
- [x] 1.2 Add `make/module.mk` (with `GOWORK ?= off`) and the root `Makefile` with `sweep` (passing the workspace), `check-generated`, `lint-ci`, `tools-to-scan` and `scan-tools`, per Decisions 3, 6 and 7, and write `make/check-generated.sh` per Decision 7. Verify `make lint-ci` passes (actionlint, shellcheck) and `make tools-to-scan` lists every Go-built tool with an existing path and leaves shellcheck out.
- [x] 1.3 Add the two-line `Makefile` to every library module in `go.work` and to `tools/release`, per Decision 3. No module's VERSION changes (Decision 5); `make sweep` (task 5.1) and a sampled `make -C http/httpserver lint test` stand in for per-module verification. Verify a script finds a Makefile including `make/module.mk` in every `go.work` module and `tools/release`, the count matching `go list -m` plus one.
- [x] 1.4 Verify `make check-generated` passes on a clean tree, passes with an unrelated dirty file elsewhere, fails naming the file in a throwaway clone with committed drift (a field added to `frame.proto`; a hand-edited fixture), and fails naming a `buf.gen.yaml` placed outside every module.

## 2. The release tool

- [x] 2.1 Treat the `Makefile` at a library module's root as outside its contents for version rules while still selecting the module, add `mise.toml` and `make/module.mk` to root configuration, and require a root Makefile including `make/module.mk` in the invariants, per Decision 5. Verify with tests for the release-ci delta's selection scenarios (mise.toml changed, only a Makefile changed, a nested Makefile isn't exempt), the VERSION scenario (a Makefile beside a code change) and "Missing Makefile".
- [x] 2.2 Per Decision 2: default `--gorelease` and `--govulncheck` to the binaries on PATH, remove `gorelease.Build`, point the tests needing gorelease at PATH (skipping under `-short`), and change the memory-cap remedy message to name `mise.toml`. Verify `go test ./...` passes in `tools/release` with mise's tools on PATH, and the message test asserts the new text.
- [x] 2.3 Per Decision 6: add `vulncheck --binary <name>=<path>` (repeatable), scanning each with `govulncheck -mode=binary` and reporting each as a tool beside the modules, a failed binary scan marking the report incomplete; add `github.com/pelletier/go-toml/v2` to `tools/release` and `release plan` outputs naming, by binary name, the tools whose pin was added or changed against the base (every `go:`-backend tool when `.go-version` changed); drop the `tool` pattern from the source scan and fix its doc comment. Verify with tests: binary-mode govulncheck output parsed into findings; a tool's advisory listed in the issue; a failed binary scan marking the report incomplete; plan naming one bumped tool, the `go:`-backend tools only on a `.go-version` change, a removed pin naming nothing, and none otherwise; and `make scan-tools TOOLS=shellcheck` failing, naming shellcheck as not a Go-built pin (review round 3).
- [x] 2.4 Remove the `tool` directives from `tools/release/go.mod` and tidy. Run `make -C tools/release generate` (mockgen from mise) and verify the mocks are unchanged.
- [x] 2.5 Run `make -C tools/release fix lint test vulncheck`. Verify each passes.

## 3. CI

- [x] 3.1 Rework `.github/workflows/ci.yaml` per Decision 4: `jdx/mise-action` (SHA-pinned, `version:` pinning mise, `cache_key` per job) with `install_args` per job (gorelease included in `tools-release`), make targets, `actions/cache` for `GOMODCACHE`, `GOCACHE` and `~/.cache/golangci-lint`, and new `generated` (with the buf cache), `scan-tools` (gated on the plan's tool output) and `lint-ci` jobs, all in `CI OK`'s needs; remove `GOLANGCI_LINT_VERSION`, golangci-lint-action, setup-go and the stale comments about go.mod-pinned tools. Verify `make lint-ci` passes.
- [x] 3.2 Rework `.github/actions/release-tool` to build only the release tool with Go from mise, and `release.yaml` to run the generated-code check as a job with `contents: read` that `Publish releases` needs. Verify `make lint-ci` passes and `publish` lists the check in `needs`.
- [x] 3.3 Rework `.github/workflows/vulncheck.yaml` to install the tools from mise and pass `make tools-to-scan`'s list to `vulncheck --binary`. Verify `make lint-ci` passes, and the release tool's `vulncheck --dry-run` with that list runs locally and reports the tools.
- [x] 3.4 Remove the gorelease allow entry from `.github/dependabot.yaml`. Verify `make lint-ci` passes.

## 4. The written rules

- [x] 4.1 Update `openspec/config.yaml` per Decision 8: Tooling, Versioning, Module layout, Testing and the skills bullet. Verify nothing still says mockgen comes from PATH, govulncheck from tools/release's go.mod, or that a Makefile change needs a VERSION bump.
- [x] 4.2 Update CLAUDE.md, the root README, `docs/release.md` and `tools/release/README.md` per Decision 8. Verify every relative link resolves and the tables are well formed.

## 5. Verification

- [x] 5.1 Run `make sweep`. Verify it reports every module, the count matching `go list -m`, with no failures.
- [x] 5.2 Run `~/.ai/tools/go_verify.py --no-sweep -m http/httpserver -m broadcast`. Verify it runs `make fix`, `make lint` and `make test` in both through their Makefiles.

## 6. Review fixes (round 1)

- [x] 6.1 `release plan` names only `go:`-backend tools whose pin was added or changed, or all of them on a `.go-version` change, never prebuilt ones (design.md "Decided during implementation"). Verify with tests (a prebuilt bump or addition names nothing; no base file names only `go:` tools) and `make scan-tools TOOLS="<plan output>"` passing on this branch.
- [x] 6.2 Add `hashFiles('.go-version')` to every mise-action `cache_key` whose job installs `go:` tools (ci.yaml, release.yaml, vulncheck.yaml). Verify `make lint-ci` passes.
- [x] 6.3 Skip empty lines when `vulncheck.yaml` builds its `--binary` arguments. Verify the loop yields no `--binary` for an empty list.
- [x] 6.4 Add a `mise` package (pins, binary names, Go-built binaries via `mise which` and `debug/buildinfo`) shared by `plan` and a new `release tools` command printing `name=path`; `make tools-to-scan` runs it, dropping jq. Verify with tests for the package and the command, and `make tools-to-scan` listing the eight Go-built tools.
- [x] 6.5 Rewrap the doc comments this change pushed past 120 columns, and make the vulncheck report count "modules and tools". Verify the report tests assert the new wording.
- [x] 6.6 Re-run `make -C tools/release fix lint test vulncheck`, `make lint-ci`, `make check-generated` and `make sweep`.

## 7. Review fixes (round 2)

- [x] 7.1 Add `make ci-versions` printing `mise=` (mise.toml's `min_version`) and `go=` (the newest stable Go matching `.go-version`), have every job installing tools with mise-action write it to its outputs first, and take mise's `version` and the Go patch in every `cache_key` from it, the release-tool action included. Verify `make ci-versions` prints both, `make lint-ci` passes, and no workflow or action names a mise version.
- [x] 7.2 `mise.BinaryName` drops a trailing major version suffix (`/v2`, `.v1`). Verify with test cases.
- [x] 7.3 `mise.GoBinaries` skips only a file that isn't a Go executable and returns any other error naming the tool. Verify with tests for a missing and an unreadable binary.
- [x] 7.4 Put the `actions/cache` step before mise-action in every job that has one. Verify `make lint-ci` passes.
- [x] 7.5 Re-run `make -C tools/release fix lint test vulncheck`, `make lint-ci`, `make check-generated` and `make sweep`.

## 8. Review fixes (round 3)

- [x] 8.1 Replace `make ci-versions` with `ci-mise-version` (mise.toml's `min_version` line, read with sed) and `ci-go-patch` (`mise latest go@<.go-version>`, a 20-second fetch timeout, three tries, then a clear failure). Every job sets mise up with install and cache off, resolves the patch (lint-ci skips it), restores mise's data directory keyed on the patch, its tools and `mise.toml`, and installs exactly `go@<patch>` and its tools. Verify both targets print, `make lint-ci` passes, and no workflow or action calls go.dev or names a mise version.
- [x] 8.2 `make check-generated` runs only `buf (generate|build)` directives and compares a per-file content hash of each module's changes and untracked files before and after, naming every file that changed. Verify task 1.4's cases again, plus a further change to an already-dirty generated file, a hand edit generation reverts, and a directive mentioning buf that isn't buf.
- [x] 8.3 `mise.GoBinaries` skips only buildinfo's "not a Go executable" error; any other is an error naming the tool. Verify with tests for a truncated binary and a script.
- [x] 8.4 `make scan-tools` fails on a name tools-to-scan doesn't list, naming it. Verify `make scan-tools TOOLS=shellcheck` fails naming it and `make scan-tools TOOLS="mockgen nosuch"` scans mockgen and fails naming nosuch.
- [x] 8.5 Scanned binaries report as `tool:<name>`, and marker keys split at their last colon. Verify with tests: the heading and marker key, and a tool advisory not merging with a module of the same name.
- [x] 8.6 Key the release-tool action's binary cache on the resolved Go patch. Verify `make lint-ci` passes.
- [x] 8.7 Document in `make/module.mk` and CLAUDE.md that an exported GOWORK wins over the module default.
- [x] 8.8 Re-run `make -C tools/release fix lint test vulncheck`, `make lint-ci`, `make check-generated` and `make sweep`.

## 9. Review fixes (round 4)

- [x] 9.1 Start every multi-command root Makefile recipe with `set -euo pipefail;` (macOS's GNU Make 3.81 ignores `.SHELLFLAGS`, now dropped); `sweep` fails when `go list -m` finds no modules, and `scan-tools` fails with tools-to-scan's error. Verify `sweep` and `scan-tools` fail with no go on PATH under `/usr/bin/make`.
- [x] 9.2 `vulncheck.ParseMarker` treats a marker entry that's neither a digest nor `dir:ID` as no marker, so the body is replaced without a comment. Verify with tests for ParseMarker and Reconcile.
- [x] 9.3 `make ci-mise-version` fails when no `min_version` line matches. Verify the match and the failure.
- [x] 9.4 Add a `[{Makefile,*.mk}]` tab section to `.editorconfig`, as the hub template has, and indent `make/check-generated.sh` with the shell default, 2 spaces. Verify shellcheck passes.
- [x] 9.5 Name the operation in `plan.BumpedTools`'s error wraps. Verify with tests for invalid base and head files.
- [x] 9.6 `make ci-go-patch` doesn't pause after its last try. Verify a lookup that always fails takes 15 seconds.
- [x] 9.7 Move every job's tool setup into a `.github/actions/mise-tools` composite action (inputs `job`, `tools`, `go`; output `go-version`), used by every job and by the release-tool action. Verify `make lint-ci` passes, shellcheck passes on the actions' run blocks, and only mise-tools uses `jdx/mise-action`.
- [x] 9.8 Re-run `make -C tools/release fix lint test vulncheck`, `make lint-ci`, `make check-generated` and `make sweep`.

## 10. Review fixes (round 5)

- [x] 10.1 The Makefile invariant requires the line `include $(REPO_ROOT)/make/module.mk` at the start of a line, outside recipes and define blocks. Verify with tests: a relative path (in a nested module too), a bare path, a recipe line, an indented line and a define block all fail; the line with extra targets passes.
- [x] 10.2 Register problem matchers for golangci-lint (`make lint` prints absolute paths) and testify's `go test` failures in the lint, test and tools-release jobs. Verify the matchers' regexes pick file, line and message out of recorded output, and `make lint-ci` passes.
- [x] 10.3 Say "found" rather than "reachable" wherever the vulncheck report, issue title, label and comments cover tools, and mark tool sections as linked symbols. Verify the report and reconcile tests assert the new wording.
- [x] 10.4 Key the mise-tools cache on a hash of the raw `tools` input. Verify `make lint-ci` passes.
- [x] 10.5 Re-run `make -C tools/release fix lint test vulncheck`, `make lint-ci`, `make check-generated` and `make sweep`.
