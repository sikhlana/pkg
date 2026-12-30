# release

The repository's release CI. Pull requests run `plan` and `check`; every push to `main` runs `publish`; a weekly workflow runs `tools` and `vulncheck`; `make gowork` runs `gowork`. It's repo tooling under `tools/`, so it sits outside `go.work`, runs with `GOWORK=off`, has no `VERSION` and is never released. [docs/release.md](../../docs/release.md) explains why it's shaped this way.

## Commands

Every command takes three global flags: `--debug` logs from debug up, `--quiet` (`-q`) from warn up, and `--format` picks the log format, `text` by default or `json`; `--debug` and `--quiet` can't be combined. Logs go to standard error, so standard output carries only the reports, lists and step outputs below. There's no `--config` flag: the commands that need settings read them from the environment or a config file ([Settings](#settings)).

### version

Prints the tool's version line, as `--version` does: the version the go command stamped into the binary, with the commit and its time when known, or `dev` when nothing stamped one, as under `go run`.

### plan

Lists the library modules a pull request lints and tests: those whose contents changed between the merge base with `--base` and `HEAD`, those whose root `Makefile` changed, or every module when `.go-version`, `.golangci.yml`, `go.work`, `mise.toml` or `make/module.mk` changed. A module's root `Makefile` doesn't count as its contents, so changing only it needs no `VERSION` bump; a `Makefile` deeper in the module does.

It also lists the tools the pull request must scan, by binary name: each `go:` tool whose pin in `mise.toml` it adds or changes against the merge base (a removed pin names nothing), or every `go:` tool when `.go-version` changes, since those build with it. Prebuilt tools (shellcheck) are never named: an upstream binary links whatever standard library upstream built it with, which a pull request here can't fix, so only the weekly scan covers one written in Go. A tool is named by the last path element of its key after the backend, less a major version suffix (`go:go.uber.org/mock/mockgen` is `mockgen`, `go:github.com/golangci/golangci-lint/v2/cmd/golangci-lint` is `golangci-lint`), or by its key (`shellcheck`).

It prints, and in GitHub Actions sets as step outputs, `modules` (a JSON array of module directories, for a matrix), `empty`, and `tools` (space-separated binary names, empty when none).

A file counts for the module that owns it in each layout it exists in, so moving a package into its own nested module changes the parent too, while deleting a nested module outright doesn't.

### check

Fails a pull request when any of these breaks:

- Every changed module has a `VERSION` holding exactly `MAJOR.MINOR.PATCH`, whose major the module path takes: v0 or v1 without a `/vN` suffix, vN with one.
- A module that's absent on `--base` and has never been released starts at its first version: `0.1.0`, or `N.0.0` in a `<dir>/vN` directory. A module absent on `--base` that was released before it was removed continues above its last release. Any other changed module's `VERSION` is greater than on `--base`.
- The module's tag for `VERSION` doesn't exist yet. Tags are `<dir>/v<VERSION>`, except that a module in a major version directory drops it, as the go command expects: `logger/v2` at 2.1.0 is tagged `logger/v2.1.0`.
- `VERSION` is at least the version gorelease suggests from the exported-API diff, and from a go.mod that raises a requirement's minor or the go directive, against the module's highest release (or against nothing, for a module with no release). A breaking change past v1 fails at any version: it needs a new major module path.
- A renamed module, one whose `go.mod` at its last release declares a different module path, is validated by gorelease against nothing, since gorelease suggests no version across module paths. A failed validation still fails it, and its `VERSION` only has to be greater than on `--base`. Its report row names its last release and the path it was renamed from.
- Whatever changed:
  - `go.work` lists exactly the directories outside `tools/` with a `go.mod`;
  - every library module has a `README.md`, a `VERSION`, a root `Makefile` with the line `include $(REPO_ROOT)/make/module.mk` (at the start of a line, outside recipes and define blocks; a relative path would break in a nested module), and the module path `<repository path>/<dir>`, the repository path coming from this tool's own `go.mod`, or the path its `go.mod` declared at its last release, so modules can move to a new repository path one pull request at a time. A module with no release needs `<repository path>/<dir>`;
  - `go.work`'s and every module's go directive names the Go language version in `.go-version`, at any patch release.
- Every dependency a changed module builds, and every one this tool builds, carries an accepted licence (below).

Once a module fails a `VERSION` rule, its tag check and gorelease are skipped: they'd only repeat the same mistake.

It prints a markdown report, one row per changed module plus each gorelease report and the output behind any other problem, such as the go command's when a module's dependencies can't be listed. In GitHub Actions it also writes the job summary and attaches an error annotation to the file to fix.

It runs the gorelease on `PATH`, the one `mise.toml` pins, looked up the first time a module needs it; `--gorelease <path>` names another.

Each gorelease run is bounded in time (10 minutes) and in resident memory: `--gorelease-memory-mib` sets the cap, by default 2048, and must be at least 1. A run past either bound is stopped, and the module fails with a problem on its `go.mod` in the summary and annotations, beside the other modules' rows, naming the bound and its known cause, with gorelease's output so far as the detail. The memory cap's known cause is an x/exp/apidiff older than v0.0.0-20261204235906-32bfc6760be1 recursing without end on a cycle of generic methods, such as a generic method returning its own type instantiated with the method's type parameter (golang/go#83666); the message points at the gorelease `mise.toml` pins, whose x/exp carries the fix. A timeout names a stalled download of the base version or a runaway comparison growing slowly. [docs/release.md](../../docs/release.md#the-comparison-is-bounded-in-memory-not-only-time) says why memory is capped and not only time.

#### Licences

The licence pass covers every changed library module and, on every pull request, this tool. For each, it runs `go list -e -deps -mod=readonly -json=ImportPath,Standard,Module,Error,DepsErrors` over the module's packages with `GOWORK=off` (`-mod=readonly` wins over a `GOFLAGS=-mod=mod` that would fetch a missing go.sum entry), once for each of `GOOS` linux, darwin and windows with `CGO_ENABLED=1` and again with `CGO_ENABLED=0`, six runs (a consumer's native build has cgo on, a static container build has it off, and the go command would turn it off for a `GOOS` that isn't the host's; `go list` needs no C compiler), and takes the modules of every package outside the standard library: what a consumer builds on any of those platforms. Test imports aren't listed, since consumers never build them. A package build constraints exclude in one configuration (go list's "build constraints exclude all Go files in" error, as for a package whose every file imports `"C"`, without cgo) is left out of that run rather than failing the listing; its module is still classified from the runs that build it. The repository's own modules are skipped, since the root `LICENSE` covers them: the module being listed, any module under the repository's path (its path, or its path followed by `/`), and any module path a library module was last released under, for a module still moving to a new repository path.

For each listed module, it reads the licence files at the module's root in the module cache, under the names pkg.go.dev reads (pkgsite's list: `LICENSE`, `LICENCE`, `COPYING` and `COPYING.LESSER`, bare or with `.md`, `.markdown` or `.txt`; variants such as `LICENSE-APACHE-2.0.txt`, `LICENSE-MIT`, `LICENSE.rst` and `MIT-LICENSE`; and `UNLICENSE`), matched as whole names ignoring case, and classifies them with `github.com/google/licensecheck`. A dependency fails when:

- any licence found isn't accepted, even beside an accepted one. The accepted licences are MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0, Zlib, Unlicense, CC0-1.0 and MPL-2.0; or
- any licence file has less than 75% of its text covered by known licences, even beside a covered one, or there's no licence file, so its licence isn't recognised. The problem names the uncovered files.

Each failure is a problem on the go.mod of the module that builds the dependency, naming the dependency, its version and the licence; this tool's are reported on `tools/release/go.mod`, under the repository's problems. A dependency shows up once per module that builds it. When a module's dependencies can't be listed, because `go list` exits non-zero or reports a package outside the standard library with an error or without a module (a missing go.sum entry, an unpublished sibling version, a proxy failure), that module fails with a "listing dependencies failed" problem on its go.mod, each distinct error once as the detail, with the builds it occurred in, and the other modules are still classified. A module's whole listing, all six runs, has a 10-minute limit, as a gorelease run does; a listing past it, such as one stuck on a stalled module download, fails that module's listing. A listing cut short because the run was interrupted is an error, not a problem.

It checks up to `--jobs` modules at once, by default `GOMAXPROCS`. When a module can't be checked at all (git or gorelease failing to run, not a broken rule), the others are still checked, and the command fails with every such module's error.

### gowork

Writes the whole of `go.work`: a go directive, a blank line, then one `use` block listing every directory outside `tools/` with a `go.mod`, sorted, as tab-indented `./<dir>` entries. It finds them as `check`'s `go.work` invariant does, skipping what the go command skips, and never reads the old `go.work`, so it also repairs a `go.work` that doesn't parse. The go directive is `.go-version`'s, raised to the highest patch release a listed module's `go.mod` declares at that language version (`go 1.27.1`), since the go command refuses a `go.work` whose go line is below a module's; a module at another language version is left to `check`'s invariants. It reads each listed `go.mod`'s go line for that. Any other directive (`toolchain`, `godebug`, `replace`) is dropped. It writes only when the bytes change, and prints `wrote go.work` when it does. `make gowork` runs it with `go run -C $(REPO_ROOT)/tools/release . gowork`; the command finds the repository root with git, so it works from any directory inside the repository.

### publish

For every library module whose tag for `VERSION` has no GitHub release, creates one titled with the tag, and never asks GitHub to make it the latest release. GitHub still shows the newest full release as latest when none is marked, so the badge follows whichever module released most recently. A new tag points at `HEAD`; a tag that exists without a release keeps its commit. `VERSION` files are read from the working tree, so `publish` refuses to run when tracked files differ from `HEAD`, and it refuses a `VERSION` whose major the module path doesn't take. The notes list the subjects of commits touching the module's directory (not its nested modules) since its previous release, or every such commit for a first release. Each new version is then requested from the module proxy, so it resolves straight away; a failure there is a warning, not an error. A request is retried, twice, after a refused connection, an attempt that timed out, a 429 or a 5xx, within 30 seconds for the whole announcement; a 404, such as the proxy not seeing the tag yet, isn't. Requests to GitHub aren't retried: creating a release isn't idempotent, and the next push repairs a failed one.

Versions that already have a release are left alone, so a re-run changes nothing, and a failed run is repaired by the next push that leaves the module's `VERSION` unchanged. If a later merge bumps it again first, the unreleased version is skipped: Go is fine with the gap, and the next release includes its changes. `publish` warns about each skipped version.

It needs a token with `contents: write` and the repository to release in, and announces to the proxy `proxy.base_url` names ([Settings](#settings)); a missing token or repository stops the run at startup, before any request to GitHub.

Every request to GitHub, looking up a release or creating one, runs one at a time, in module order. What doesn't touch GitHub runs up to `--jobs` at once, by default `GOMAXPROCS`: the new versions' release notes, read from git, and, once every release is created, their announcements to the proxy. An announcement that panicked, or never ran because the run was interrupted, shows as a proxy warning, like any other proxy failure, though an interrupted run still fails.

### vulncheck

Runs govulncheck, with `GOWORK=off`, over every library module in `go.work` and every directory directly under `tools/` with a `go.mod` (skipping, as the go command does, names starting with `.` or `_` and `testdata`), scanning each module's packages. It keeps only the vulnerabilities reachable from that code, which is what govulncheck's text output reports as affecting it. Each `--binary <name>=<path>` (repeatable) adds a tool's Go executable, scanned with `govulncheck -mode=binary` and reported beside the modules as `tool:<name>` (`tool:buf`), so a tool never shares a heading or marker key with a module directory; without the source, every vulnerable symbol it links counts. The weekly workflow passes every Go-built tool `mise.toml` pins, as `tools` lists them. A binary that can't be scanned fails the run like a module that can't. It prints a markdown report, one table per affected module listing each advisory's ID, summary, affected dependency, fixed version and link, and writes it to the job summary in GitHub Actions. The report ends with a hidden `<!-- govulncheck-findings: ... -->` marker listing each module's advisories as `module:ID` pairs, with `+fix` on those that have a fixed version, or a `sha256:` digest of them when the list would crowd the issue body.

It then keeps one open issue labelled `govulncheck` in step with the findings:

| Findings | Open issue | Result |
|---|---|---|
| some | none | an issue opens with the report, and the label is created if it's missing |
| some | one | when the findings differ from its marker, a comment lists what's new, what has a fix now, what lost its fix and what's gone, per module; then its body is replaced with the report. A body without a marker is replaced silently |
| none | one | the issue closes, then a comment links the run |
| none | none | nothing |

Finding vulnerabilities doesn't fail the command; the issue is the alert. A scan that fails to run does, before the issue is touched; the job summary still shows what the other modules' scans found, marked incomplete.

It needs a token with `issues: write` and the repository whose issue it keeps, and links the run from the closing comment when `github.server_url` and `github.run_id` are set ([Settings](#settings)); a missing token or repository stops the run at startup, before any scan.

`--govulncheck <path>` names the binary, by default the one on `PATH`. `--dry-run` prints the report and leaves the issue alone, so it reads no settings at all. `--jobs` bounds how many modules and tools are scanned at once, by default `GOMAXPROCS`.

### tools

Prints `name=path`, one per line and sorted by name, for every tool `mise.toml` pins whose installed binary was built by Go, so govulncheck can scan it; an executable without Go's build info, such as shellcheck, is left out, and a binary that can't be read or parsed fails the command. Names follow the same rule as `plan`'s, and paths come from `mise which`, which fails the command for a tool that isn't installed. `make tools-to-scan` runs it, and the weekly workflow passes its lines to `vulncheck --binary`.

## Settings

`publish` and `vulncheck` read the same settings, so one set of variables, or one config file, serves both; each uses the keys it needs, and the others are accepted and ignored. `vulncheck --dry-run` and the other commands read none.

| Variable | Key | Used by | Setting |
|---|---|---|---|
| `RELEASE_GITHUB_TOKEN` | `github.token` | `publish`, `vulncheck` | Required. A token with `contents: write` for `publish` and `issues: write` for `vulncheck`, such as the workflow's `github.token`. |
| `RELEASE_GITHUB_REPOSITORY` | `github.repository` | `publish`, `vulncheck` | Required. The repository to act on, as `owner/name`. |
| `RELEASE_GITHUB_SERVER_URL` | `github.server_url` | `vulncheck` | The GitHub server the run is on. With the run ID, `vulncheck`'s closing comment links the run; without either, it leaves the link out. |
| `RELEASE_GITHUB_RUN_ID` | `github.run_id` | `vulncheck` | The workflow run to link. |
| `RELEASE_PROXY_BASE_URL` | `proxy.base_url` | `publish` | The module proxy new versions are announced to. Defaults to `https://proxy.golang.org`. |

The release and weekly vulnerability workflows set the variables. A missing token or repository stops the command at startup with an error naming its key. The keys can come from a config file instead, with the variables winning over it. Keep one holding the token at `~/.config/release/config.yaml` (or another format viper reads), outside the checkout, or pass the token in `RELEASE_GITHUB_TOKEN`: configloader also reads a `.release.yaml` in the working directory, but every command runs inside the repository, which doesn't ignore that file, so a token there is one `git add` from a commit. A run that finds no file logs where it looked, at Info, and `--quiet` drops the line. A key the file sets that isn't in the table fails the command at startup.

## In CI

The workflows don't `go run` the tool. The local action [.github/actions/release-tool](../../.github/actions/release-tool/action.yaml) restores the tool from the Actions cache, or builds it with the Go `mise.toml` pins and caches it on a miss. The cache key names the Go patch mise resolves for `.go-version` (`make ci-go-patch`), so a new patch rebuilds it, and hashes the action itself, this module's `go.mod` and `go.sum`, and its non-test Go files, so a hit is always current. It installs Go with the [mise-tools](../../.github/actions/mise-tools/action.yaml) action, every job's tool setup, unless the job already ran it and passes its `go-version`. gorelease and govulncheck aren't built here: `release-check`, the pull request scans and the weekly scan install them from `mise.toml` with mise, so every scan runs the one version it pins. GitHub evicts a cache after 7 days unused.

## Running check locally

```bash
git fetch origin --tags
cd tools/release
GOWORK=off go run . check --base origin/main
```

`check` compares commits, from the merge base to `HEAD`, and gorelease refuses to run on a working tree with uncommitted changes, so commit first. `plan` takes the same `--base` flag.

```bash
cd tools/release
GOWORK=off go run . vulncheck --dry-run
```

scans the working tree as it is, with the govulncheck on `PATH`; add `--binary <name>=<path>` for each tool to scan, as `make tools-to-scan` prints them.

## Testing

```bash
make -C tools/release test-short  # skips the tests that run gorelease
make -C tools/release test        # runs them with mise's gorelease, failing without it
```

Each command's runner set has a graph test in `cmd/`, which resolves the command's whole fx graph, the shared tiers in `internal/app` and the runner, without running it, so a missing provider fails the test rather than the command in CI. `publish` and `vulncheck` have wiring tests too, since neither runs for real on a pull request: each starts the command's app under fxtest with every HTTP client sending through [testing/httpclienttest](../../testing/httpclienttest/README.md)'s fake, sets the settings and runs the runner against a throwaway repository, once with the settings in the environment and once in a `.release.yaml` holding every section both commands read. `publish`'s checks that the release request carries the token and the release's tag, name, target commit and not-latest flag, and that the version is announced; `vulncheck`'s scans with a stand-in govulncheck that finds an advisory and checks that the issue it opens carries the token, the title, the label and the advisory. `vulncheck --dry-run` has its own graph test, and the full `vulncheck` set's fails without the tracker, so a graph that lost it can't scan without keeping the issue. Graph and wiring tests supply a buffer for the output and an environment with nothing set, so a test running in GitHub Actions never writes into the job's summary or annotations.

The domain tests (`publish.Run`, the issue reconciliation) take gomock doubles of the GitHub and module proxy interfaces, so they check the tool's own decisions rather than HTTP. The adapters behind those interfaces are tested against [testing/httpclienttest](../../testing/httpclienttest/README.md)'s fake, which answers by request pattern and fails the test on any request nobody stubbed, so a request to the wrong repository or path fails rather than reading as "not found". The proxy's tests cover its retries of a 503 and of a refused connection, its timeout, and a 404 that isn't retried.

Tests build throwaway git repositories under `t.TempDir()`, with their own git config. The gorelease package's own tests run shell scripts standing in for gorelease, and the test binary itself where a stand-in has to allocate memory. The gorelease tests also isolate the go command (`GOENV=off`, a private module cache, `GOPROXY=off`) and serve fixture modules from the repository through a git `insteadOf` rule. The licence tests classify licence texts copied from licensecheck's own test data, and run the real `go list` against fixture modules served from a `file://` module proxy with a private module cache.
