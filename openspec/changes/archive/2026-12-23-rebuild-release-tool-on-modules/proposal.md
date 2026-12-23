# Proposal

## Why

The release tool is the repository's largest program, and it's built on none of the repository's own modules: it hand-rolls the signal handling, exit codes, environment reads and HTTP clients that cli, kernel, configloader and httpclient already provide. Rebuilding it on them gives kernel, configloader, httpclient, httprestclient and httpclienttest their first real consumer here (cmd/pkg uses only cli), surfaces their gaps where we can fix them, and makes the tool a worked example of the program `pkg new` scaffolds for a CLI.

## What Changes

- `tools/release` takes the shape of `pkg new`'s cli-tool scaffold: `main.go` calls `cli.Main`, `cmd/` builds the command tree through a `kernel.App`, and `internal/app` assembles the fx graph in its infrastructure and domain tiers. The domain packages move under `internal/` with their logic unchanged.
- Each command runs a kernel app built from its own runner. `plan`, `check`, `gowork` and `tools` load no config; `publish` and `vulncheck` each load their own through configloader. `vulncheck --dry-run` registers a scan-only runner, so nothing builds a GitHub client or reads a token.
- Settings move from `os.Getenv` to configloader under the `RELEASE_` prefix: `RELEASE_GITHUB_TOKEN`, `RELEASE_GITHUB_REPOSITORY`, `RELEASE_GITHUB_SERVER_URL`, `RELEASE_GITHUB_RUN_ID` and `RELEASE_PROXY_BASE_URL`, which defaults to the public proxy. The release and vulncheck workflows map GitHub's values onto them.
- go-github sends through a named httpclient client. The proxy announcement goes through an httprestclient client that retries 5xx and 429 with backoff; a failed announcement stays a warning.
- The tool gains kernel's `--debug`, `--quiet` and `--format` flags and cli's `version` command. Failures are reported once, by kernel, instead of by the hand-rolled `release:` line. An interrupted run still fails, which needs a kernelrun change first (Impact). No telemetry.
- Domain tests keep their gomock doubles. The GitHub and proxy adapter tests move from httptest servers to httpclienttest. Every command's runner set gets a graph test, and `publish` and `vulncheck` get a wiring test under fxtest with httpclienttest's fake.
- The constitution's `tools/` rule gains the carve-out `cmd/` has: the library-only rules don't bind a tool, so it may use `internal/`.
- Dependabot's `tools/release` entry excludes `go.saifmahmud.name/pkg` modules from its cooldown and groups them into one pull request, so the tool picks up the repository's own releases together on the next weekly run.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

None. `release-ci`'s requirements say what the release CI enforces, publishes and scans, and none of that changes, so the change sets `skip_specs`.

## Impact

- `tools/release`: internals only. It's repository tooling, never released, with no VERSION and no exported API. It gains direct requirements on cli, kernel, kernelrun, log, configloader, httpclient, httprestclient, httpnegotiation, go.uber.org/fx and resty.dev/v3, and a test requirement on testing/httpclienttest, each at its released version, since the tool builds with `GOWORK=off`.
- Library modules: none touched by this change, so no VERSION bumps and no releases here. Under kernel, kernelrun counts a runner that returns its cancelled context's error as a clean stop, so an interrupted run would exit 0; today it fails. A separate kernelrun change, released first, lets a runner interrupted mid-work fail, and this change's interruption task waits for that release. Any other gap the rebuild finds in a module is likewise its own change.
- add-release-provenance (parked, unimplemented) edits the same packages; it's re-planned after this change merges.
- `.github/workflows/release.yaml` and `vulncheck.yaml`: set the `RELEASE_*` variables. `ci.yaml` and the release-tool action are unchanged: `plan` and `check` load no config, and the action's cache key already hashes every non-test Go file under `tools/release`.
- `.github/dependabot.yaml`: the `tools/release` entry's cooldown excludes `go.saifmahmud.name/pkg/*`, and a `pkg` group gathers those modules into one pull request.
- `openspec/config.yaml`: the `tools/` rule's amended sentence.
- Docs: `tools/release/README.md` (settings, global flags, the `version` command) and `docs/release.md` (why the tool is built on the modules).
