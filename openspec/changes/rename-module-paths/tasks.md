# Tasks

Each tier's group is done on its own pull request, branched from `origin/main` (design.md Decision 1). No module's exports or Config change beyond its path, and no module is added, so there are no README-exports, go.work or root README Modules-table tasks. Each module's README Install line moves with its rename commit. Two generated files change: `tools/release`'s mocks (`go generate`) and `http/httpvalidation/protobuf/messages_test.go`, the protobuf test fixture, which is regenerated, never edited (Decision 2).

## 1. Working branch: the whole rename

- [x] 1.1 On a working branch from `origin/main`, rename every module and `tools/release` per Decision 2 (`go mod edit -module`, the quoted import prefix, `go mod edit -droprequire/-require` for siblings at the Decision 3 versions), update each module README's Install line, and run `cd tools/release && GOWORK=off go generate ./...` to regenerate its mocks. By hand, per Decision 2: `cli/buildinfo.go`'s ldflags comment and `cli/README.md`'s ldflags block (`-X 'go.saifmahmud.name/pkg/cli.Version=...'`, likewise Revision and Time), `tools/release/workspace/workspace.go`'s `RepoPath` doc example, and the `go_package` option in `http/httpvalidation/protobuf/testdata/httpvalidation/test/v1/messages.proto`, then regenerate the fixture as task 3.2 describes. Verify `git grep -n 'github.com/sikhlana/pkg' -- '*.go' '*go.mod' '*.proto' '*.md' ':!openspec' ':!docs' ':!README.md' ':!tools/release/vulncheck/helpers_test.go'` finds nothing (the root README moves in task 2.9)
- [x] 1.2 With `go.work` active, run `go build ./... && go test ./...` and `golangci-lint run ./...` in every module, and the same with `GOWORK=off` in `tools/release`; verify all pass
- [x] 1.3 Commit the result as one commit per tier (tier 1 including `tools/release` and the cli ldflags edits; tier 2 including the edited `.proto` and regenerated httpvalidation fixture; the repo-wide files and `docs/vanity-imports.md` are edited on the tier 1 and tier 4 branches, tasks 2.9 and 5.5), and verify with `git show --stat` that each commit touches only its tier's directories plus those files

## 2. Tier 1: cli, config/configvalidator, config/configvalue, http/httpproblem, kernelrun, log, url/urlmask, tools/release

- [x] 2.1 Branch from `origin/main`, cherry-pick the tier 1 commit, then run `GOWORK=off go mod tidy` in each tier 1 module and `tools/release`; verify a second tidy leaves no go.mod or go.sum diff
- [x] 2.2 Bump `cli/VERSION` by a minor, to the next minor above `origin/main`'s (0.5.0 at planning time), and verify `release check` accepts it as renamed
- [x] 2.3 Bump `config/configvalidator/VERSION` by a minor, to the next minor above `origin/main`'s (0.3.0 at planning time), and verify `release check` accepts it as renamed
- [x] 2.4 Bump `config/configvalue/VERSION` by a minor, to the next minor above `origin/main`'s (0.2.0 at planning time), and verify `release check` accepts it as renamed
- [x] 2.5 Bump `http/httpproblem/VERSION` by a minor, to the next minor above `origin/main`'s (0.2.0 at planning time), and verify `release check` accepts it as renamed
- [x] 2.6 Bump `kernelrun/VERSION` by a minor, to the next minor above `origin/main`'s (0.5.0 at planning time), and verify `release check` accepts it as renamed
- [x] 2.7 Bump `log/VERSION` by a minor, to the next minor above `origin/main`'s (0.4.0 at planning time), and verify `release check` accepts it as renamed
- [x] 2.8 Bump `url/urlmask/VERSION` by a minor, to the next minor above `origin/main`'s (0.2.0 at planning time), and verify `release check` accepts it as renamed
- [x] 2.9 Update `openspec/config.yaml`'s repo line, `README.md` (import paths, `go get`, the module-path rule, adding a module) and `.golangci.yml` (header, and `local-prefixes` listing both prefixes); verify `git grep -n 'github.com/sikhlana/pkg' -- README.md openspec/config.yaml .golangci.yml` shows only the old prefix in `local-prefixes`
- [x] 2.10 Run the constitution's chain in `cli` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 2.11 Run the constitution's chain in `config/configvalidator` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 2.12 Run the constitution's chain in `config/configvalue` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 2.13 Run the constitution's chain in `http/httpproblem` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 2.14 Run the constitution's chain in `kernelrun` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 2.15 Run the constitution's chain in `log` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 2.16 Run the constitution's chain in `url/urlmask` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 2.17 Run the chain in `tools/release` with `GOWORK=off` (`modernize -fix`, `golangci-lint run --fix` and again without `--fix` if it changed files, `go test ./...`, `go tool govulncheck ./... tool`); verify each passes
- [x] 2.18 Run `go test -short ./...` across every module in `go.work`, then `release check --base origin/main` from `tools/release`; if either fails, fix and repeat this tier's verification tasks until both pass

## 3. Tier 2: config/configloader, http/httpnegotiation, http/httpvalidation, kernel, tls/tlsconfig (after tier 1's releases resolve)

- [x] 3.1 Branch from `origin/main`, cherry-pick the tier 2 commit and require tier 1's published new-path versions, then run `GOWORK=off go mod tidy` in each tier 2 module; verify a second tidy leaves no go.mod or go.sum diff
- [x] 3.2 Check that the cherry-picked `messages.proto` names `go.saifmahmud.name/pkg/http/httpvalidation/protobuf;protobuf_test`, and that `messages_test.go` was regenerated, not edited: `go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12` (the version its header names) and buf on PATH, then `go generate ./...` in `http/httpvalidation/protobuf`. Verify `git diff origin/main -- http/httpvalidation/protobuf/messages_test.go` shows only the `go_package` string and its raw-descriptor bytes, the package's tests pass, and `git grep sikhlana http/httpvalidation` finds nothing
- [x] 3.3 Bump `config/configloader/VERSION` by a minor, to the next minor above `origin/main`'s (0.4.0 at planning time), and verify `release check` accepts it as renamed
- [x] 3.4 Bump `http/httpnegotiation/VERSION` by a minor, to the next minor above `origin/main`'s (0.3.0 at planning time), and verify `release check` accepts it as renamed
- [x] 3.5 Bump `http/httpvalidation/VERSION` by a minor, to the next minor above `origin/main`'s (0.3.0 at planning time), and verify `release check` accepts it as renamed
- [x] 3.6 Bump `kernel/VERSION` by a minor, to the next minor above `origin/main`'s (0.5.0 at planning time), and verify `release check` accepts it as renamed
- [x] 3.7 Bump `tls/tlsconfig/VERSION` by a minor, to the next minor above `origin/main`'s (0.3.0 at planning time), and verify `release check` accepts it as renamed
- [x] 3.8 Run the constitution's chain in `config/configloader` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 3.9 Run the constitution's chain in `http/httpnegotiation` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 3.10 Run the constitution's chain in `http/httpvalidation` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 3.11 Run the constitution's chain in `kernel` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 3.12 Run the constitution's chain in `tls/tlsconfig` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 3.13 Run `go test -short ./...` across every module in `go.work`, then `release check --base origin/main` from `tools/release`; if either fails, fix and repeat this tier's verification tasks until both pass

## 4. Tier 3: http/httpclient, http/httpserver, telemetry (after tier 2's releases resolve)

- [x] 4.1 Branch from `origin/main`, cherry-pick the tier 3 commit and require tiers 1 and 2's published new-path versions, then run `GOWORK=off go mod tidy` in each tier 3 module; verify a second tidy leaves no go.mod or go.sum diff
- [ ] 4.2 Bump `http/httpclient/VERSION` by a minor, to the next minor above `origin/main`'s (0.2.0 at planning time), and verify `release check` accepts it as renamed
- [ ] 4.3 Bump `http/httpserver/VERSION` by a minor, to the next minor above `origin/main`'s (0.7.0 at planning time), and verify `release check` accepts it as renamed
- [ ] 4.4 Bump `telemetry/VERSION` by a minor, to the next minor above `origin/main`'s (0.5.0 at planning time), and verify `release check` accepts it as renamed
- [x] 4.5 Run the constitution's chain in `http/httpclient` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 4.6 Run the constitution's chain in `http/httpserver` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [x] 4.7 Run the constitution's chain in `telemetry` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [ ] 4.8 Run `go test -short ./...` across every module in `go.work`, then `release check --base origin/main` from `tools/release`; if either fails, fix and repeat this tier's verification tasks until both pass

## 5. Tier 4: http/httphealth, http/httprestclient, http/httprouter (after tier 3's releases resolve)

- [ ] 5.1 Branch from `origin/main`, cherry-pick the tier 4 commit and require every lower tier's published new-path versions, then run `GOWORK=off go mod tidy` in each tier 4 module; verify a second tidy leaves no go.mod or go.sum diff
- [ ] 5.2 Bump `http/httphealth/VERSION` by a minor, to the next minor above `origin/main`'s (0.2.0 at planning time), and verify `release check` accepts it as renamed
- [ ] 5.3 Bump `http/httprestclient/VERSION` by a minor, to the next minor above `origin/main`'s (0.4.0 at planning time), and verify `release check` accepts it as renamed
- [ ] 5.4 Bump `http/httprouter/VERSION` by a minor, to the next minor above `origin/main`'s (0.9.0 at planning time), and verify `release check` accepts it as renamed
- [ ] 5.5 Drop the old prefix from `.golangci.yml`'s `local-prefixes`, and update `docs/vanity-imports.md` ("is to be" becomes "is"; the `go mod download` check names `kernel` at its new-path version and expects success); verify `git grep -n 'github.com/sikhlana/pkg' -- ':!openspec/changes' ':!openspec/specs' ':!docs/release.md' ':!docs/vanity-imports.md' ':!tools/release/vulncheck/helpers_test.go'` finds nothing; the `vulncheck` exclusion is what keeps its repository URL out. Repository URLs stay on purpose: `github.com/sikhlana/pkg/actions/...` in `vulncheck`'s test helpers, and the vanity config's go-import target `https://github.com/sikhlana/pkg`
- [ ] 5.6 Run the constitution's chain in `http/httphealth` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [ ] 5.7 Run the constitution's chain in `http/httprestclient` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [ ] 5.8 Run the constitution's chain in `http/httprouter` (`modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`); verify each passes
- [ ] 5.9 Run `go test -short ./...` across every module in `go.work`, then `release check --base origin/main` from `tools/release`; if either fails, fix and repeat this tier's verification tasks until both pass
- [ ] 5.10 Run `openspec validate rename-module-paths --strict` and verify it passes

## Workflow follow-up

- Each tier's pull request opens as a draft, titled `refactor!: move tier <n> modules to go.saifmahmud.name/pkg`; tier 4 archives this change on its branch first.
- Between tiers: confirm the previous tier's releases resolve (`GOWORK=off go list -m go.saifmahmud.name/pkg/<module>@latest` outside the repo).
- After tier 4: run the vanity doc's `go mod download` check, check pkg.go.dev's source links (add `go-source` only if missing), move Saif's services, including their `-ldflags -X` build flags in Makefiles and Dockerfiles (an unmatched `-X` is silently ignored, so binaries would report the default version), update the `create-go-project` skill, its build flags included, and the hub's Go notes, and unblock `publish-create-go-project`.
