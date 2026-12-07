# Tasks

## 1. mise and make

- [ ] 1.1 Add `mise.toml` per design.md Decision 1, from `~/.ai/examples/mise.toml`, with `min_version` matching the mise version task 3.1 pins. Verify `mise install` installs every tool and each reports its pinned version, with `go version` matching `.go-version`.
- [ ] 1.2 Add `make/module.mk` (with `GOWORK ?= off`) and the root `Makefile` with `sweep` (passing the workspace), `check-generated`, `lint-ci`, `tools-to-scan` and `scan-tools`, per Decisions 3, 6 and 7, and write `make/check-generated.sh` per Decision 7. Verify `make lint-ci` passes (actionlint, shellcheck) and `make tools-to-scan` lists every Go-built tool with an existing path and leaves shellcheck out.
- [ ] 1.3 Add the two-line `Makefile` to every library module in `go.work` and to `tools/release`, per Decision 3. No module's VERSION changes (Decision 5); `make sweep` (task 5.1) and a sampled `make -C http/httpserver lint test` stand in for per-module verification. Verify a script finds a Makefile including `make/module.mk` in every `go.work` module and `tools/release`, the count matching `go list -m` plus one.
- [ ] 1.4 Verify `make check-generated` passes on a clean tree, passes with an unrelated dirty file elsewhere, fails naming the file in a throwaway clone with committed drift (a field added to `frame.proto`; a hand-edited fixture), and fails naming a `buf.gen.yaml` placed outside every module.

## 2. The release tool

- [ ] 2.1 Treat the `Makefile` at a library module's root as outside its contents for version rules while still selecting the module, add `mise.toml` and `make/module.mk` to root configuration, and require a root Makefile including `make/module.mk` in the invariants, per Decision 5. Verify with tests for the release-ci delta's selection scenarios (mise.toml changed, only a Makefile changed, a nested Makefile isn't exempt), the VERSION scenario (a Makefile beside a code change) and "Missing Makefile".
- [ ] 2.2 Per Decision 2: default `--gorelease` and `--govulncheck` to the binaries on PATH, remove `gorelease.Build`, point the tests needing gorelease at PATH (skipping under `-short`), and change the memory-cap remedy message to name `mise.toml`. Verify `go test ./...` passes in `tools/release` with mise's tools on PATH, and the message test asserts the new text.
- [ ] 2.3 Per Decision 6: add `vulncheck --binary <name>=<path>` (repeatable), scanning each with `govulncheck -mode=binary` and reporting each as a tool beside the modules, a failed binary scan marking the report incomplete; add `github.com/pelletier/go-toml/v2` to `tools/release` and `release plan` outputs naming, by binary name, the tools whose pin was added or changed against the base (every `go:`-backend tool when `.go-version` changed); drop the `tool` pattern from the source scan and fix its doc comment. Verify with tests: binary-mode govulncheck output parsed into findings; a tool's advisory listed in the issue; a failed binary scan marking the report incomplete; plan naming one bumped tool, the `go:`-backend tools only on a `.go-version` change, a removed pin naming nothing, and none otherwise; and `make scan-tools TOOLS=shellcheck` scanning nothing and passing.
- [ ] 2.4 Remove the `tool` directives from `tools/release/go.mod` and tidy. Run `make -C tools/release generate` (mockgen from mise) and verify the mocks are unchanged.
- [ ] 2.5 Run `make -C tools/release fix lint test vulncheck`. Verify each passes.

## 3. CI

- [ ] 3.1 Rework `.github/workflows/ci.yaml` per Decision 4: `jdx/mise-action` (SHA-pinned, `version:` pinning mise, `cache_key` per job) with `install_args` per job (gorelease included in `tools-release`), make targets, `actions/cache` for `GOMODCACHE`, `GOCACHE` and `~/.cache/golangci-lint`, and new `generated` (with the buf cache), `scan-tools` (gated on the plan's tool output) and `lint-ci` jobs, all in `CI OK`'s needs; remove `GOLANGCI_LINT_VERSION`, golangci-lint-action, setup-go and the stale comments about go.mod-pinned tools. Verify `make lint-ci` passes.
- [ ] 3.2 Rework `.github/actions/release-tool` to build only the release tool with Go from mise, and `release.yaml` to run the generated-code check as a job with `contents: read` that `Publish releases` needs. Verify `make lint-ci` passes and `publish` lists the check in `needs`.
- [ ] 3.3 Rework `.github/workflows/vulncheck.yaml` to install the tools from mise and pass `make tools-to-scan`'s list to `vulncheck --binary`. Verify `make lint-ci` passes, and the release tool's `vulncheck --dry-run` with that list runs locally and reports the tools.
- [ ] 3.4 Remove the gorelease allow entry from `.github/dependabot.yaml`. Verify `make lint-ci` passes.

## 4. The written rules

- [ ] 4.1 Update `openspec/config.yaml` per Decision 8: Tooling, Versioning, Module layout, Testing and the skills bullet. Verify nothing still says mockgen comes from PATH, govulncheck from tools/release's go.mod, or that a Makefile change needs a VERSION bump.
- [ ] 4.2 Update CLAUDE.md, the root README, `docs/release.md` and `tools/release/README.md` per Decision 8. Verify every relative link resolves and the tables are well formed.

## 5. Verification

- [ ] 5.1 Run `make sweep`. Verify it reports every module, the count matching `go list -m`, with no failures.
- [ ] 5.2 Run `~/.ai/tools/go_verify.py --no-sweep -m http/httpserver -m broadcast`. Verify it runs `make fix`, `make lint` and `make test` in both through their Makefiles.
