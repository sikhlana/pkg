# cmd/release

Plans, checks and publishes the module releases of a repository of Go modules laid out like this one, public or private, and scans its modules for known vulnerabilities.

Pull requests run `plan` and `check`; every push to the default branch runs `publish`; a weekly workflow runs `tools` and `vulncheck`; `gowork` writes `go.work`. This repository's workflows build the command from source, so a pull request that changes it is checked by its own change; [another repository](#in-another-repository) pins a release. [docs/release.md](../../docs/release.md) explains why it's shaped this way.

## Running

Run a release straight from the module proxy, with Go and git installed, from any directory of the repository to check:

```bash
go run go.saifmahmud.name/pkg/cmd/release@latest check --help
```

Or install it:

```bash
go install go.saifmahmud.name/pkg/cmd/release@latest
```

A repository whose CI runs it pins it in `mise.toml` instead, so developers and CI run the same version ([In another repository](#in-another-repository)). Inside this repository, `GOWORK=off go run -C cmd/release .` runs the checkout's own.

### Settings

`publish` and `vulncheck` read the same settings, so one set of variables, or one config file, serves both; each uses the keys it needs, and the others are accepted and ignored. `vulncheck --dry-run` and the other commands read none.

| Variable | Key | Used by | Setting |
|---|---|---|---|
| RELEASE_GITHUB_TOKEN | github.token | publish, vulncheck | Required. A token with contents: write for publish and issues: write for vulncheck, such as the workflow's github.token. |
| RELEASE_GITHUB_REPOSITORY | github.repository | publish, vulncheck | Required. The repository to act on, as owner/name. |
| RELEASE_GITHUB_SERVER_URL | github.server_url | vulncheck | The GitHub server the run is on. With the run ID, vulncheck's closing comment links the run; without either, it leaves the link out. |
| RELEASE_GITHUB_RUN_ID | github.run_id | vulncheck | The workflow run to link. |
| RELEASE_PROXY_BASE_URL | proxy.base_url | publish | The module proxy new versions are announced to, in a public repository only. Defaults to https://proxy.golang.org. |

A workflow sets the variables. A missing token or repository stops the command at startup with an error naming its key. The keys can come from a config file instead, with the variables winning over it. Keep one holding the token at `~/.config/release/config.yaml` (or another format viper reads), outside the checkout, or pass the token in `RELEASE_GITHUB_TOKEN`: configloader also reads a `.release.yaml` in the working directory, but every command runs inside the repository, which doesn't ignore that file, so a token there is one `git add` from a commit. A run that finds no file logs where it looked, at Info, and `--quiet` drops the line. A key the file sets that isn't in the table fails the command at startup.

### In another repository

The command applies the same rules in any git repository with this layout, whoever owns it. It needs no copy of itself, no `tools/` and no `cmd/` there.

The repository's root holds:

- `go.work`, which `release gowork` writes;
- `.go-version`, one line with the Go language version, such as `1.27`. mise builds this command with that Go, so it can't be older than the one the command's [go.mod](./go.mod) declares;
- `.module-path`, one line with the path the library modules are named under, such as `example.com/libs`. Every module's path is that, followed by its directory. It's a path the go command can resolve, not the repository's URL. `plan`, `check`, `publish` and `vulncheck` fail without it;
- `make/module.mk`, the make targets every module shares. What they do is up to the repository, since `check` only looks for the line that includes the file; a copy of this repository's [own](../../make/module.mk) has to drop the README check that ends its `lint` target, which runs `cmd/pkg` from source;
- `mise.toml`, below.

Each module's directory holds its `go.mod`, a `VERSION` such as `0.1.0`, a `README.md`, and a `Makefile` of these two lines. `check` looks for the second exactly as written, since it reaches the shared targets from any depth:

```make
REPO_ROOT := $(shell git rev-parse --show-toplevel)
include $(REPO_ROOT)/make/module.mk
```

`mise.toml` pins this command, and the gorelease and govulncheck it runs. Take the newest release of the first, and the other two, and `min_version`, from this repository's [mise.toml](../../mise.toml):

```toml
min_version = "<mise version>"

[settings]
idiomatic_version_file_enable_tools = ["go"]
idiomatic_version_file_disable_files = ["go:go.mod", "go:go.work"]

[tools]
"go:go.saifmahmud.name/pkg/cmd/release" = "v<version>"
"go:golang.org/x/exp/cmd/gorelease" = "v<version>"
"go:golang.org/x/vuln/cmd/govulncheck" = "v<version>"
```

The [mise-tools](../../.github/actions/mise-tools/action.yaml) action reads `min_version`, and fails a job whose `mise.toml` doesn't take Go from `.go-version`, which the first setting does; the second keeps a go.mod or `go.work` from choosing another Go. Pin the actions by commit SHA. `GOTOOLCHAIN: local` in both workflows makes a go.mod that needs a newer Go fail, rather than fetch a toolchain the action never saw.

A pull request's check needs the whole history, for the base branch and the tags. In a private repository, `private-modules` names the repository's own modules: the path `.module-path` holds, which covers every module under it. It's needed since `check` fetches their last releases through the go command, which would otherwise ask the public module proxy and checksum database for them. Any other job that builds the modules needs it too. Leave it out of a public one:

```yaml
name: Release Check

on:
  pull_request:

permissions:
  contents: read

env:
  GOTOOLCHAIN: local

jobs:
  release-check:
    name: Check Releases
    runs-on: ubuntu-latest
    timeout-minutes: 25
    steps:
      - name: Check Out Repository
        uses: actions/checkout@<sha>
        with:
          fetch-depth: 0
          persist-credentials: false
      - name: Install Tools
        uses: sikhlana/pkg/.github/actions/mise-tools@<sha>
        with:
          job: release-check
          tools: go:go.saifmahmud.name/pkg/cmd/release go:golang.org/x/exp/cmd/gorelease
          private-modules: example.com/libs
      - name: Check Versions, Licences and Repository Invariants
        env:
          BASE_REF: ${{ github.base_ref }}
        run: release check --base "origin/${BASE_REF}"
```

The publish workflow runs on every push to the default branch, one run at a time, and `queue: max` keeps every waiting run. It holds `contents: write`, so it restores no cache another job could have written: `cache-mode: none` is the guard, and `cache: "false"` skips the tries it would refuse. It resolves no modules, so it takes no `private-modules`, and the token stays out of git's configuration:

```yaml
name: Release

on:
  push:
    branches: [main]

permissions: {}

concurrency:
  group: release
  cancel-in-progress: false
  queue: max

env:
  GOTOOLCHAIN: local

jobs:
  publish:
    name: Publish Releases
    runs-on: ubuntu-latest
    timeout-minutes: 15
    permissions:
      contents: write
    cache-mode: none
    steps:
      - name: Check Out Repository
        uses: actions/checkout@<sha>
        with:
          fetch-depth: 0
          persist-credentials: false
      - name: Install Tools
        uses: sikhlana/pkg/.github/actions/mise-tools@<sha>
        with:
          job: publish
          tools: go:go.saifmahmud.name/pkg/cmd/release
          cache: "false"
      - name: Create Missing Releases
        env:
          RELEASE_GITHUB_TOKEN: ${{ github.token }}
          RELEASE_GITHUB_REPOSITORY: ${{ github.repository }}
        run: release publish
```

Neither workflow runs the weekly vulnerability scan that govulncheck is pinned for; this repository's [vulncheck.yaml](../../.github/workflows/vulncheck.yaml) is the example to follow, with the pinned `release` in place of its release-tool step.

actionlint v1.7.12 knows neither `queue` nor `cache-mode`. A repository that runs it on its workflows ignores both in `.github/actionlint.yaml`, under the publish workflow's path:

```yaml
paths:
  .github/workflows/release.yaml:
    ignore:
      - 'unexpected key "queue" for "concurrency" section'
      - 'unexpected key "cache-mode" for "job" section'
```

## Commands

Every command takes three global flags: `--debug` logs from debug up, `--quiet` (`-q`) from warn up, and `--format` picks the log format, `text` by default or `json`; `--debug` and `--quiet` can't be combined. Logs go to standard error, so standard output carries only the reports, lists and step outputs below. There's no `--config` flag: the commands that need settings read them from the environment or a config file ([Settings](#settings)).

### version

Prints the command's version line, as `--version` does: the version the go command stamped into the binary. `go run go.saifmahmud.name/pkg/cmd/release@<version>`, `go install` and mise all print the version they fetched; only a build from a checkout can print `dev`, with the commit and its time when they were stamped.

### plan

Lists the library modules a pull request lints and tests: those whose contents changed between the merge base with `--base` and `HEAD`, those whose root `Makefile` changed, or every module when `.go-version`, `.golangci.yml`, `go.work`, `mise.toml` or `make/module.mk` changed. A module's root `Makefile` doesn't count as its contents, so changing only it needs no `VERSION` bump; a `Makefile` deeper in the module does.

It also lists the tools the pull request must scan, by binary name: each `go:` tool whose pin in `mise.toml` it adds or changes against the merge base (a removed pin names nothing), or every `go:` tool when `.go-version` changes, since those build with it. Prebuilt tools (shellcheck) are never named: an upstream binary links whatever standard library upstream built it with, which a pull request can't fix, so only the weekly scan covers one written in Go. A tool is named by the last path element of its key after the backend, less a major version suffix (`go:go.uber.org/mock/mockgen` is `mockgen`, `go:github.com/golangci/golangci-lint/v2/cmd/golangci-lint` is `golangci-lint`), or by its key (`shellcheck`).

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
  - every library module has a `README.md`, a `VERSION`, a root `Makefile` with the line `include $(REPO_ROOT)/make/module.mk` (at the start of a line, outside recipes and define blocks; a relative path would break in a nested module), and the module path `<repository path>/<dir>`, the repository path being the one `.module-path` holds, or the path its `go.mod` declared at its last release, so modules can move to a new repository path one pull request at a time. A module with no release needs `<repository path>/<dir>`;
  - `go.work`'s and every module's go directive names the Go language version in `.go-version`, at any patch release.
- Every dependency a changed module builds, and every one a tool under `tools/` builds, carries an accepted licence (below).

Once a module fails a `VERSION` rule, its tag check and gorelease are skipped: they'd only repeat the same mistake.

It prints a markdown report, one row per changed module plus each gorelease report and the output behind any other problem, such as the go command's when a module's dependencies can't be listed. In GitHub Actions it also writes the job summary and attaches an error annotation to the file to fix.

It runs the gorelease on `PATH`, the one `mise.toml` pins, looked up the first time a module needs it; `--gorelease <path>` names another.

Each gorelease run is bounded in time (10 minutes) and in resident memory: `--gorelease-memory-mib` sets the cap, by default 2048, and must be at least 1. A run past either bound is stopped, and the module fails with a problem on its `go.mod` in the summary and annotations, beside the other modules' rows, naming the bound and its known cause, with gorelease's output so far as the detail. The memory cap's known cause is an x/exp/apidiff older than v0.0.0-20261204235906-32bfc6760be1 recursing without end on a cycle of generic methods, such as a generic method returning its own type instantiated with the method's type parameter (golang/go#83666); the message points at the gorelease `mise.toml` pins, whose x/exp carries the fix. A timeout names a stalled download of the base version or a runaway comparison growing slowly. [docs/release.md](../../docs/release.md#the-comparison-is-bounded-in-memory-not-only-time) says why memory is capped and not only time.

#### Licences

The licence pass covers every changed library module and, on every pull request, each tool: a directory directly under `tools/` with a `go.mod`, if the repository has any. For each, it runs `go list -e -deps -mod=readonly -json=ImportPath,Standard,Module,Error,DepsErrors` over the module's packages with `GOWORK=off` (`-mod=readonly` wins over a `GOFLAGS=-mod=mod` that would fetch a missing go.sum entry), once for each of `GOOS` linux, darwin and windows with `CGO_ENABLED=1` and again with `CGO_ENABLED=0`, six runs (a consumer's native build has cgo on, a static container build has it off, and the go command would turn it off for a `GOOS` that isn't the host's; `go list` needs no C compiler), and takes the modules of every package outside the standard library: what a consumer builds on any of those platforms. Test imports aren't listed, since consumers never build them. A package build constraints exclude in one configuration (go list's "build constraints exclude all Go files in" error, as for a package whose every file imports `"C"`, without cgo) is left out of that run rather than failing the listing; its module is still classified from the runs that build it. The repository's own modules are skipped, since the root `LICENSE` covers them: the module being listed, any module under the repository's path (its path, or its path followed by `/`), and any module path a library module was last released under, for a module still moving to a new repository path.

For each listed module, it reads the licence files at the module's root in the module cache, under the names pkg.go.dev reads (pkgsite's list: `LICENSE`, `LICENCE`, `COPYING` and `COPYING.LESSER`, bare or with `.md`, `.markdown` or `.txt`; variants such as `LICENSE-APACHE-2.0.txt`, `LICENSE-MIT`, `LICENSE.rst` and `MIT-LICENSE`; and `UNLICENSE`), matched as whole names ignoring case, and classifies them with `github.com/google/licensecheck`. A dependency fails when:

- any licence found isn't accepted, even beside an accepted one. The accepted licences are MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0, Zlib, Unlicense, CC0-1.0 and MPL-2.0; or
- any licence file has less than 75% of its text covered by known licences, even beside a covered one, or there's no licence file, so its licence isn't recognised. The problem names the uncovered files.

Each failure is a problem on the go.mod of the module that builds the dependency, naming the dependency, its version and the licence; a tool's are reported on its own go.mod, such as `tools/gen/go.mod`, under the repository's problems. A dependency shows up once per module that builds it. When a module's dependencies can't be listed, because `go list` exits non-zero or reports a package outside the standard library with an error or without a module (a missing go.sum entry, an unpublished sibling version, a proxy failure), that module fails with a "listing dependencies failed" problem on its go.mod, each distinct error once as the detail, with the builds it occurred in, and the other modules are still classified. A module's whole listing, all six runs, has a 10-minute limit, as a gorelease run does; a listing past it, such as one stuck on a stalled module download, fails that module's listing. A listing cut short because the run was interrupted is an error, not a problem.

It checks up to `--jobs` modules at once, by default `GOMAXPROCS`. When a module can't be checked at all (git or gorelease failing to run, not a broken rule), the others are still checked, and the command fails with every such module's error.

#### Running check locally

```bash
git fetch origin --tags
release check --base origin/main
```

`check` compares commits, from the merge base to `HEAD`, and gorelease refuses to run on a working tree with uncommitted changes, so commit first. `plan` takes the same `--base` flag. In this repository, run the checkout's own, from `cmd/release`, with `GOWORK=off go run . check --base origin/main`.

### gowork

Writes the whole of `go.work`: a go directive, a blank line, then one `use` block listing every directory outside `tools/` with a `go.mod`, sorted, as tab-indented `./<dir>` entries. It finds them as `check`'s `go.work` invariant does, skipping what the go command skips, and never reads the old `go.work`, so it also repairs a `go.work` that doesn't parse. The go directive is `.go-version`'s, raised to the highest patch release a listed module's `go.mod` declares at that language version (`go 1.27.1`), since the go command refuses a `go.work` whose go line is below a module's; a module at another language version is left to `check`'s invariants. It reads each listed `go.mod`'s go line for that. Any other directive (`toolchain`, `godebug`, `replace`) is dropped. It writes only when the bytes change, and prints `wrote go.work` when it does. It needs no `.module-path`, and finds the repository root with git, so it works from any directory inside the repository. Here, `make gowork` runs it.

### publish

For every library module whose tag for `VERSION` has no GitHub release, creates one titled with the tag, and never asks GitHub to make it the latest release. GitHub still shows the newest full release as latest when none is marked, so the badge follows whichever module released most recently. A new tag points at `HEAD`; a tag that exists without a release keeps its commit. `VERSION` files are read from the working tree, so `publish` refuses to run when tracked files differ from `HEAD`, and it refuses a `VERSION` whose major the module path doesn't take. The notes list the subjects of commits touching the module's directory (not its nested modules) since its previous release, or every such commit for a first release. In a public repository, each new version is then requested from the module proxy, so it resolves straight away; a failure there is a warning, not an error. A request is retried, twice, after a refused connection, an attempt that timed out, a 429 or a 5xx, within 30 seconds for the whole announcement; a 404, such as the proxy not seeing the tag yet, isn't. Requests to GitHub aren't retried: creating a release isn't idempotent, and the next push repairs a failed one.

Versions that already have a release are left alone, so a re-run changes nothing, and a failed run is repaired by the next push that leaves the module's `VERSION` unchanged. If a later merge bumps it again first, the unreleased version is skipped: Go is fine with the gap, and the next release includes its changes. `publish` warns about each skipped version.

The versions of a repository that isn't public are never announced, since a request names the module to a public service and can't be taken back. After creating a release, `publish` asks GitHub for the repository's visibility and announces only when it's `public`. Otherwise it sends the proxy nothing, and the report says the versions weren't announced, and why. When GitHub can't say, that's one warning, not an error: the releases exist, and only the first `go get` of each version is slower.

It needs a token with `contents: write` and the repository to release in, and announces to the proxy `proxy.base_url` names ([Settings](#settings)); a missing token or repository stops the run at startup, before any request to GitHub.

Every request to GitHub, looking up a release, creating one or reading the visibility, runs one at a time, in module order. What doesn't touch GitHub runs up to `--jobs` at once, by default `GOMAXPROCS`: the new versions' release notes, read from git, and, once every release is created, their announcements to the proxy. An announcement that panicked, or never ran because the run was interrupted after the visibility was read, shows as a proxy warning on its version, like any other proxy failure. A run interrupted before then has one warning in all, for the visibility it couldn't read. An interrupted run still fails either way.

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

`--govulncheck <path>` names the binary, by default the one on `PATH`. `--dry-run` prints the report and leaves the issue alone, so it reads no settings at all. `--jobs` bounds how many modules and tools are scanned at once, by default `GOMAXPROCS`. Locally, `release vulncheck --dry-run` scans the working tree as it is; add `--binary <name>=<path>` for each tool to scan, as `release tools` prints them.

### tools

Prints `name=path`, one per line and sorted by name, for every tool `mise.toml` pins whose installed binary was built by Go, so govulncheck can scan it; an executable without Go's build info, such as shellcheck, is left out, and a binary that can't be read or parsed fails the command. Names follow the same rule as `plan`'s, and paths come from `mise which`, which fails the command for a tool that isn't installed. Here, `make tools-to-scan` runs it, and the weekly workflow passes its lines to `vulncheck --binary`.
