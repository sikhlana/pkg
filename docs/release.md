# Release CI

[cmd/release/README.md](../cmd/release/README.md) says what the release CI enforces and how to run it, here and in another repository. This page says why it's shaped that way. The full discussion, including the alternatives rejected, is in the archived [add-release-ci](../openspec/changes/archive/2026-10-16-add-release-ci/design.md) change.

## The release tool is a command other repositories pin

The rules below fit any repository of Go modules laid out like this one, so the tool that applies them is a released command, `cmd/release`, versioned and tagged like a library module. Another repository pins it in `mise.toml`, and its CI and its developers run that version. Copying the tool instead goes stale: a fix made here, one to the publish job included, would reach a copy only when someone replayed it. An action that builds the tool from the source it ships with was the other candidate. One commit SHA would pin both, but a local `release gowork` or `release check` would need a second pin that could drift from it, and there'd be no version or release notes to read before an upgrade.

This repository doesn't use the release. Its workflows and its Makefile build `cmd/release` from the checkout, so a pull request that changes a rule is checked by the changed rule.

Nothing in the command can be imported: its command tree is in `internal/cmd`, so gorelease sees no API and takes a floor only from its go.mod. Above that, the version is the author's call. A stricter rule takes a minor, as a changed flag or setting does, and the release notes list it, since it can fail another repository's pull requests after an upgrade.

## You set the version; the API diff sets a minimum

The PR author bumps `VERSION`, and CI fails the PR if it's lower than the lowest version the exported-API change allows. The author can always go higher: a behaviour change behind an unchanged API still deserves a minor, and no tool can see that.

This means the version is decided in the PR that makes the change, where the reviewer can see both together. The alternatives each lost something:

- **Commit-message tools** (release-please and the like) move the bump into a separate bot PR, add a PR to every release, and need a token beyond the default `GITHUB_TOKEN` for CI to run on the bot's PRs.
- **Versions computed entirely from the API diff** can't tell a behaviour change from a refactor.

## The minimum comes from gorelease's suggestion, not its exit status

gorelease compares a module against a released version and suggests the next one. Its exit status is no use before 1.0: given `-version`, it accepts a patch bump for new exports and for breaking changes alike. So `check` runs it without `-version`, reads the `Suggested version:` line, and compares that with `VERSION` itself. Past 1.0, a breaking change produces no suggestion at all, and `check` reports that it needs a new major module path.

A spike against Go 1.27 confirmed the suggestions match the constitution's bump rules, dependency updates included (a patch). It also showed:

- **No releases means `-base=none`,** or gorelease errors out.
- **The base is passed explicitly,** taken from git tags. gorelease's own lookup goes through the module proxy, which can lag a tag pushed minutes earlier.
- **Requirements on unpublished siblings fail.** gorelease builds the module outside the workspace, so it catches a requirement on a sibling version that hasn't been published, the rule that keeps `go.work` from hiding a broken release.
- **`replace` directives aren't flagged.** golangci-lint's `gomoddirectives` covers those.

gorelease is experimental and still runs a deprecated `go get -d`. It's pinned in `mise.toml`, given a timeout, and allowed to block: when it breaks, CI fails visibly rather than letting an unchecked version through.

## The comparison is bounded in memory, not only time

gorelease's API diff (`golang.org/x/exp/apidiff`), before v0.0.0-20261204235906-32bfc6760be1 (golang/go#83666), recursed without end on a cycle of generic methods, such as a generic method returning its own type instantiated with the method's type parameter (`func (p Page[T]) Map[U any](fn func(T) U) Page[U]`), a shape Go 1.27 made writable. Each level yielded a fresh instantiation that apidiff's comparison cache never matched, so gorelease's resident memory grew by about 6 GB a second; an ordinary comparison here peaks near 330 MB. The 10-minute timeout never fires in time: on PR #76 the comparison exhausted the runner's memory within seconds, and run locally it took the machine down with it. Memory, not time, is what runs away.

So `check` reads each gorelease process's resident memory every 100 ms, through gopsutil on Linux and macOS, and stops it past a cap, 2 GiB by default. At that growth rate the overshoot is about 0.6 GB, so the cap isn't a hard guarantee, only a kill while the machine still responds. The alternatives didn't hold: `GOMEMLIMIT` is a soft limit that only makes the runtime collect harder, `RLIMIT_AS` can't be set for one child from os/exec and misfires on Go's large address reservations, and a shorter timeout would still lose the race while cutting off slow downloads.

A run stopped by either bound fails its module as a problem in the report, naming the bound, the cause and the remedy, rather than as an error: an error means a module couldn't be checked at all, and those drop the summary, so the author would never see the message. There's no per-module skip, which keeps the version floor for every module. While the tool pinned an apidiff without the fix, a module with the cycle couldn't pass, so httppagination 0.2.0 dropped its paginators' `Map` methods; with the fix pinned they're back, and the cap stays as the backstop for whatever runs away next.

## Publishing creates the releases that should exist

`publish` doesn't look at what a push changed. For every module, it checks whether the current `VERSION` has a release and creates it if not, on HEAD. Re-running is harmless, and a failed run is repaired by the next push that leaves the module's `VERSION` alone.

That's only correct because of the bump rule: a module's files never change without its `VERSION` changing. Every commit with the same `VERSION` therefore has the same module contents, and it doesn't matter which one gets the tag.

Two gaps are accepted:

- **Skipped versions.** If a publish fails and the next merge bumps the module again, the missed version is never released. Go handles version gaps, and the later release contains everything. `publish` reads `VERSION`'s history and warns about each skipped version, so the gap is never silent. Tagging old commits would mean releasing versions nobody reviewed as a release.
- **LICENSE.** The go command copies the root `LICENSE` into every module's zip, but editing it doesn't select any module. A repair could therefore tag a later commit whose `LICENSE` differs. Consumers only ever see the tagged commit's zip, which is immutable. Making every module bump for a `LICENSE` edit would cost far more.

`publish` reads `VERSION` files from the working tree and tags HEAD, so it refuses to run on a dirty tree. There's deliberately no way to tag another commit: a commit flag that didn't match the checkout would tag one commit with another's version.

Immutable releases are on. A published release's tag can't be moved or deleted, which matches the module proxy, where a version is fixed once fetched. Mistakes are fixed forward with a new patch version.

After creating a release in a public repository, `publish` requests the new version from proxy.golang.org, so `go get <module>@v<version>` works straight away and pkg.go.dev picks it up. A failed request is only a warning: the tag is already public, and the proxy fetches it from GitHub on its first request anyway. The request doesn't refresh the proxy's `@latest` answer, which catches up on its own schedule. After `cli/v0.2.0` was published, `@latest` answered v0.1.0 for a while.

A repository that isn't public is never announced: the request would tell a public service its module paths, for good. `publish` asks GitHub rather than the operator, since a setting someone forgets, or a `GOPRIVATE` the publish job has no other reason to set, would leak them. Only a `visibility` of `public` counts. The API's `private` field would fail open, because go-github reads a missing one as false. When the lookup fails, nothing is announced and the run warns once: a missed announcement costs the first `go get` a fetch, while a wrong one can't be taken back.

## "Latest" is GitHub's call

A repository of independently versioned modules has no single latest release, so `publish` never asks GitHub to mark one. That doesn't stop GitHub: when no release is marked latest, it treats the newest full release as latest. Publishing `cli/v0.1.0` and then `cli/v0.2.0` showed the badge moving to each in turn. Leaving the flag out of the request would get the same result, so `publish` keeps sending `make_latest: false` rather than claim a choice it doesn't make. Marking releases as prereleases would hide the badge, but would mislabel stable releases.

## Commit types describe; VERSION decides

Commit subjects and pull request titles follow Conventional Commits, and squash merges make the pull request title `main`'s commit subject. Since `publish` builds release notes from those subjects, the notes say what kind of change each line is, with no change to `publish`.

The type never sets a version. A `feat(cli)` pull request that adds exports still bumps `cli/VERSION` by hand, and the gorelease floor still checks it. This is the commit-message versioning rejected above, kept out on purpose: a `fix` can be a behaviour change worth a minor, and only the author can tell. The PR title check (`pr-title.yaml`) checks the form, not the bump.

## Tags and majors follow the go command

The go command looks for `logger/v2`'s versions under `logger/`, not `logger/v2/`. So a module in a major version directory is tagged without it: `logger/v2` at 2.1.0 is `logger/v2.1.0`.

`logger` and `logger/v2` then share a tag prefix. Each module's releases are only the tags whose major its module path takes: v0 and v1 for `logger`, v2 for `logger/v2`. Without that filter, `logger` would see `logger/v2.0.0` as its latest release, and every later comparison against it would fail.

The same rule guards `VERSION`. A v2 on a path without `/v2` would produce a tag the go command rejects, and immutable releases would make it permanent. `check` rejects it, and `publish` refuses it too.

Every module's path must be the repository path followed by its directory. That's what makes the go command look for its tags where they are. It also means a new major lives in its own `<dir>/vN` directory rather than replacing the old one in place, so the old major's line stays maintainable on `main`.

The repository path is the one line in `.module-path` at the root. It can't be worked out: the GitHub repository's name is wrong for a vanity path, this repository's included, and the modules' own go.mod files disagree while a rename lands a tier at a time. It's a fact about the repository, as `.go-version` is, so it's a committed file rather than a `RELEASE_*` setting or a flag every run would repeat.

## New, restored and existing modules

What a module's `VERSION` must exceed depends on two facts: whether it exists on the base branch, and whether it has releases.

- **New** (neither): it starts at its path's first version, `0.1.0`, or `N.0.0` for a `/vN` path. A fixed `0.1.0` would make the `/v2` move impossible.
- **Restored** (released once, then removed): it continues above its last release. Starting again at `0.1.0` would collide with its old tags.
- **Existing:** above its `VERSION` on the base branch.

"Has it been tagged?" was the wrong test. A module that merged at 0.1.0 but whose publish failed would be stuck: the next PR would need a version both above 0.1.0 and equal to it.

## Renamed modules keep their old path until their tier

A module path can change, as when the modules moved from `github.com/sikhlana/pkg` to `go.saifmahmud.name/pkg`. A module is renamed when its `go.mod` at its last release tag declares a different path from its `go.mod` now. Two rules make a rename land one dependency tier at a time:

- **A module may keep the path it was last released under.** The path rule accepts `<repository path>/<dir>` or that released path, so renamed and not-yet-renamed modules pass side by side. A module can't move to any third path, and a never-released one needs `<repository path>/<dir>`. A temporary second accepted prefix was rejected: it's a switch someone has to remember to remove, and it would let a new module take the old prefix.
- **A renamed module is validated against no base.** gorelease compares packages across differing paths but prints no suggestion, so `check` runs it with `-base=none`, which still catches unpublished siblings. The floor is then the existing-module rule, above `VERSION` on the base branch: semver can't carry meaning across two paths, so a patch bump is enough. Versions can't restart at `0.1.0`, because tags are per directory and the old ones already exist.

To build a whole rename locally before the first tier publishes, go.work alone isn't enough: once a build loads a package from outside the workspace, the go command reads the go.mod of every required version, workspace modules included, so a requirement on an unpublished new-path version fails. A versioned `replace <path> v<version> => ./<dir>` per module in go.work (an unversioned one is rejected for workspace modules) gets past it; keep those lines out of the commit. Each tier's pull request then tidies against the previous tier's published versions and needs none.

## Which modules a pull request changes

CI lints, tests and scans for vulnerabilities only the modules a PR changes, and that's enough because it builds with `GOWORK=off`. Each module sees its siblings' published versions, so a PR can't break an unchanged module in CI. The local `go.work` sweep remains the early warning for siblings that will upgrade later. A change to root config (`.go-version`, `.golangci.yml`, `go.work`, `mise.toml`, `make/module.mk`) selects every module for lint, test and scan, without requiring bumps. A change to only a module's root `Makefile` selects that module the same way. Every module carries the same two-line Makefile including `make/module.mk`, so the targets live in one file; counting the Makefile as module content would have made adding them, or any later change to how modules are driven, bump and release every module with identical code. A `.go-version` bump can fix or introduce standard-library advisories, so scanning everything then is the point.

"Changed" means the module's contents changed, judged against both the base layout and the PR's:

- an added file counts for its owner at HEAD;
- a deleted file counts for its owner at the merge base;
- a modified file counts for both;
- an unchanged file whose owner moved counts for both owners.

Judging by HEAD's layout alone gets two cases wrong:

- **Moving a package into its own nested module** (adding `logger/sub/go.mod`) silently drops a package from `logger`, without marking `logger`.
- **Deleting a nested module outright** marks its parent for no reason.

## Vulnerabilities: changed modules per PR, everything weekly

Each module CI selects also gets a govulncheck job. govulncheck runs in its default call-graph mode, so only a vulnerability the module's code can reach fails the job; one in a dependency function it never calls doesn't. Its version is pinned in `mise.toml`, as every tool's is, so pull requests, the weekly run and a developer's machine can't drift apart. A version in a workflow env var, installed with `go install` in each job, was the first cut; it needed the same value kept in two workflows. A `tool` directive in the release tool's go.mod came next, built by the release-tool action, and its source scan added the `tool` pattern to cover gorelease and govulncheck themselves; mise replaced it, since a directive pulls the tool's dependencies into the module graph, and the scan of pinned tools' binaries below covers them now.

A PR scans only the modules it changes. Scanning every module would let a new advisory against an untouched module block unrelated work until someone fixed it. Advisories also appear without any code change, though, so a module nobody edits can become vulnerable with no PR to notice. The weekly `vulncheck.yaml` covers that: `release vulncheck` scans every library module in `go.work`, every tool under `tools/`, and the binary of every Go-built tool `mise.toml` pins (`release tools` lists them), and can be started by hand.

A tool is scanned as a binary (`govulncheck -mode=binary`), which can't judge reachability, so its findings are the vulnerable symbols it links, reachable or not, and the issue says so. A pull request scans only the `go:` tools whose pin it changes, or every `go:` tool when it changes `.go-version`: those are built with the repo's Go, so a Go bump fixes their standard-library findings. Every tool written in Go is pinned with the `go:` backend for that reason, golangci-lint, buf and actionlint included: upstream's prebuilt binaries link whatever standard library upstream built with, so even their newest releases carried advisories the repo couldn't fix, and they kept the weekly issue open.

Its findings go to one issue labelled `govulncheck`, not one per advisory: fewer issues, and nothing to match up when closing. Each run replaces the issue's body with its report, which notifies nobody, and comments only when the advisories found in each module changed, which notifies the watchers; an advisory spreading to another module is a new exposure and counts, and so does an advisory getting a fixed version, the moment it becomes something to act on. A still-unfixed advisory doesn't ping anyone every Monday; a new one does. The previous findings, as module:ID pairs, live in a hidden marker in the body, so the comparison needs no other state; when listing them would crowd the body, the marker holds their SHA-256 digest instead, which still tells a change apart but can't say what changed. A body someone edited by hand, with no marker left, is replaced without a comment, since there's no history to compare. A run that finds nothing closes the issue with a comment linking the run.

Each case does first the step whose loss would go unnoticed, so a run that fails halfway repeats a step next time instead of skipping one. A change is commented on before the body (and its marker) is replaced; otherwise a failed comment would leave the new IDs recorded and the change never announced. The issue is closed before the closing comment; otherwise a failed close would repeat the comment every week. A report too long for an issue body (GitHub caps it at 65,536 characters) is cut down to the advisory IDs per module, pointing at the run's step summary for the rest.

The issue tracks the default branch. A run dispatched by hand on another branch scans and reports in its summary but leaves the issue alone; otherwise trying a fix on a branch would close the issue while main is still affected.

The scheduled run succeeds when it finds vulnerabilities and files them. The issue is the alert. A red scheduled run mails only whoever last edited the cron, so failing on findings would add noise without reaching anyone. A scan that can't run (the vulnerability database unreachable, say) does fail the run, and leaves the issue alone, since a partial scan would read as fixed advisories. The summary still shows what the other modules' scans found, marked incomplete, so one flaky module doesn't hide the rest.

The logic is a release tool subcommand rather than shell in the workflow because `workflow_dispatch` only runs workflows already on the default branch: shell couldn't be tried before merge, while the subcommand is unit-tested against a mocked tracker. It shells out to the pinned govulncheck binary rather than importing `golang.org/x/vuln/scan`, so the weekly scan and the pull request scan run the same binary, the one `mise.toml` pins.

## The scaffold is built against the modules' sources on every pull request

`make check-scaffold` writes every variant and layout `pkg new` offers, with the pull request's own `cmd/pkg`, and runs each scaffold's generate, lint, build and test targets against the pull request's module sources: the scaffold requires each module at its newest release, as the proxy reports it, and a `go.work` over the scaffold and every module in the repository puts the sources in place of those releases. A module change that breaks a template then fails its own pull request, rather than the next person's scaffold. It runs on every pull request, not only when the plan selects a module the scaffold uses, because the scaffold builds on more modules than it names: teaching the plan that closure would save a few minutes of a job that runs beside the module jobs. It isn't part of `cmd/pkg`'s own tests, since a module's tests build against published siblings and the command's module carries none.

Interdependent modules release one tier per pull request, and the first tier of a breaking change can leave a sibling that doesn't build from the pull request's sources until its own tier lands. The check builds the repository packages each scaffold depends on first, tests included, and skips a combination whose packages don't build, naming the modules with their build output and a warning on the pull request; it never fails on a skip, even when nothing passes, or a break in a module every variant uses would block the tier that fixes it. The tier that fixes the sibling runs the full check and carries any template fix. The scaffold's vulnerability scan and tidiness stay out: a new advisory would fail every pull request, documentation-only ones included, as the per-module scan deliberately doesn't, and `go mod tidy` ignores `go.work`. The skill runs both at scaffold time. The full discussion is in the archived [add-pkg-command](../openspec/changes/archive/2026-12-22-add-pkg-command/design.md) change.

## Tidy module files are a lint finding

`make lint` ends with `go mod tidy -diff`, which prints what `go mod tidy` would change in go.mod or go.sum and fails without writing, and `make fix` runs `go mod tidy` twice, so the fix is one command: first, since modernize and golangci-lint can't load a package whose import go.mod doesn't require yet, and last, since their fixes can remove a module's last import of a dependency. An untidy go.mod otherwise goes unnoticed until a consumer's `go mod tidy` or the next contributor's diff shows it.

It lives in `make lint`, not in `release check`. CI's per-module lint jobs pick it up with no workflow change, and a developer's `make lint` fails the same way. `check` runs once over every changed module in one job, so a failure there would read as a release problem, and a developer would need the release tool to see it. Tidiness is a property of a module's files, as lint findings are. Tidy resolves siblings from the module proxy, the way a consumer does, whatever `GOWORK` says, so `fix` and `lint` tidy only with `GOWORK` off, as CI runs them; in workspace mode, against an unreleased sibling, they skip it, and CI catches what's left; the lint job already downloads modules for golangci-lint, so a proxy outage already fails it.

## Licences are checked in the release tool, against an allowlist

A copyleft dependency in a library changes what every consumer can ship, so `check` classifies the licence of every dependency each changed module builds. It covers every tool directly under `tools/` too, on every pull request, since no plan selects a tool; this repository has none, and the release tool is a changed module like any other. It runs in the release tool, beside the other per-module checks, rather than as a pinned scanner: go-licenses v2.0.1 links a `golang.org/x/text` with an open advisory, which the tool scan would fail on, and can't find the root `LICENSE` for a nested module; a scanner such as trivy would pull a large dependency tree into the tool scan for one check. Classifying licence text by hand is the fiddly, solved problem the constitution says to take a library for, so it uses `github.com/google/licensecheck`, the classifier pkg.go.dev uses, with no dependencies of its own.

The policy is an allowlist: MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0, Zlib, Unlicense, CC0-1.0 and MPL-2.0. A denylist of copyleft families was the first draft; it let restrictive licences that aren't copyleft (the Commons Clause, the PolyForm licences) and weak copyleft other than MPL through silently. MPL-2.0 is accepted because its copyleft is per file and doesn't reach a consumer's own code. Every rule fails closed: an unrecognised licence file fails, even beside an accepted one, as does any match outside the list, so a misread can only block. Licence files are the names pkg.go.dev reads, matched whole, so `license.go` is source, not a licence. There's no exceptions file yet; the first dependency that needs one adds it, with a reason per entry.

It classifies what a consumer builds: `go list -deps` without tests, on linux, darwin and windows, each with cgo on and off, since a consumer may build natively on any of them, where cgo is on, or build a static binary without it, while CI runs on Linux and the go command would turn cgo off when listing for another platform. GOARCH isn't varied. Test-only dependencies are left out, since consumers never build them, and so are the tools `mise.toml` pins, which ship in no module. `go list -e` reports most load failures on the packages and still exits 0, so a package with an error or no module fails the listing, except go list's error for a package build constraints exclude in that configuration, which only means it isn't built there; otherwise an unresolved dependency would drop out unclassified and the check would pass. A listing failure is a problem on the module's go.mod, not an error, so the rest of the report still reaches the summary; a module's whole listing, all six runs, is limited to 10 minutes, as a gorelease run is, so a stalled download becomes such a problem rather than a job timeout that loses the whole report.

## Per-module work runs in parallel, except publish's creates

`check`, `publish` and `vulncheck` each repeat the same work over many modules, and most of it is waiting: on gorelease and govulncheck, which download and build, on git, and on GitHub and the module proxy. So each runs that work on a pool of up to `--jobs` workers, by default `GOMAXPROCS`, the runner's core count. `plan` has no per-module action, and the work inside one module (a gorelease or govulncheck run) is left to the child process. The output doesn't depend on the pool: results, report rows and joined errors all stay in module order.

`publish` is the exception, half-way. Every request it makes to GitHub, looking up a release, creating one or reading the repository's visibility, runs one at a time, in module order: GitHub's guidance is to make one token's requests serially, not just its writes, and concurrent requests risk its secondary rate limits. A spurious 403 there would leave a version unreleased until the next push. The rest runs on the pool: the new versions' release notes, read from git, and, once every release is created, the proxy announcements, since those requests go to the proxy, not GitHub. An announcement that fails, panics or never runs is a warning, like any proxy failure, but a run that was interrupted still fails, so a cancelled job never shows green. (The first cut looked releases up on the pool too, and overlapped each announcement with the next create; review moved the lookups back to serial and gave up the overlap, worth a second or two for the one to three versions a push publishes, for one shape of parallel code.)

One small `parallel` package owns the pool, built on `github.com/alitto/pond/v2`, so the three commands share one set of semantics, tested once. Its one function, `Map`, returns an outcome per item, a value and an error: one module failing never cancels another; an item whose function panicked, a bug in the tool, gets an error wrapping `ErrPanic`, and one that never ran because the run was interrupted gets one wrapping `ErrNotRun`; and no task outlives the call, so an interrupt stops queued work and waits for running child processes to see their context end. Because those failures sit in the item's own slot, a command handles them like any other failure of that module: `vulncheck` reports such a directory as failed rather than clean, and `publish` fails such a module while publishing the rest. `errgroup.Group` with `SetLimit` was the other candidate. Without `WithContext` it cancels nothing, but `Wait` keeps only the first error, so the per-item results and the panic recovery would still be ours to write; pond does the bounding, the stop on interrupt and the waiting, and `Map` adds only the per-item slots. A panic's message holds just its value, since it can end up in a job summary or an annotation; the tool logs the stack through its logger.

Running in parallel changed one behaviour: `check` used to stop at the first module it couldn't check (git or gorelease failing to run, as opposed to a broken rule). It now checks every module and reports each such failure, so a pull request releasing a tier of modules learns about all of them at once. gorelease is still looked up at most once, and every module shares the result, error included.

## The tool is built on the repository's own modules

The tool runs on `cli`, `kernel`, `configloader`, `httpclient` and `httprestclient`, laid out as `pkg new`'s cli-tool scaffold lays out a CLI, except that its command tree is in `internal/cmd` rather than `cmd/`, since a released command exports nothing. That makes it their first consumer here beyond `cli`, and it builds them as any consumer does, at their released versions, since it runs with `GOWORK=off`. A tool change that needs a module change waits for that module's release. Its dependencies, the repository's own modules included, are bumped by hand with a `VERSION` bump, as a library module's are, because Dependabot can't bump `VERSION`. The weekly scan reports a vulnerable one all the same.

Each command loads only the settings it needs, under the `RELEASE_` prefix. `plan`, `check`, `gowork` and `tools` load none, so a missing token can't fail them. `publish` and `vulncheck` load one shared settings type, so one config file or one set of variables serves both, and `vulncheck --dry-run` registers a runner without the issue tracker, so it reads no token at all. One config for the whole program was the alternative: a required token there would fail every command that never touches GitHub, and an optional one moves the check back into the code.

GitHub calls aren't retried: creating a release, an issue or a comment isn't idempotent, and a failed publish is already repaired by the next push. The proxy announcement is a GET, so it retries a 429 or a 5xx with backoff, inside its 30-second bound; a 404 isn't retried and stays a warning.

`publish`, `check` and `vulncheck` are kernelrun one-shot runners. A server ends cleanly on SIGTERM, but this work only succeeds by finishing, so an interrupted run fails with `kernelrun.ErrInterrupted`, logs the cause, and exits 130 for SIGINT or 143 for SIGTERM, as a shell reports a signalled process. `plan`, `gowork` and `tools` finish in seconds and stay plain runners.

## Testing the tool in isolation

The tests build throwaway git repositories, and the gorelease tests make the go command fetch fixture modules straight from them. The spike showed that isolating that takes more than `GOPRIVATE`: a developer's global `go env` (a `GONOSUMDB` set for another organisation, say) overrides `GOPRIVATE`'s defaults. The fixture therefore sets:

- `GOENV=off`;
- a temporary `GIT_CONFIG_GLOBAL` with an `insteadOf` rule pointing the module path at the repository;
- `GOPRIVATE`, `GONOSUMDB` and `GONOPROXY` for the module path;
- `GOPROXY=off` and `GIT_ALLOW_PROTOCOL=file`;
- a private module cache.

The gorelease-backed tests skip only under `-short`. Otherwise they run mise's gorelease, and fail without it. The gorelease package's other tests run shell scripts standing in for gorelease, and the test binary itself where a stand-in has to allocate memory. The licence tests classify licence texts copied from licensecheck's own test data, and run the real `go list` against fixture modules served from a `file://` module proxy with a private module cache.

Each command's runner set has a graph test in `internal/cmd`, which resolves the command's whole fx graph, the shared tiers in `internal/app` and the runner, without running it, so a missing provider fails the test rather than the command in CI. `vulncheck --dry-run` has its own, and the full `vulncheck` set's fails without the tracker, so a graph that lost it can't scan without keeping the issue. `publish` and `vulncheck` have wiring tests too, since neither runs for real on a pull request. Each starts the command's app under fxtest with every HTTP client sending through [testing/httpclienttest](../testing/httpclienttest/README.md)'s fake, sets the settings and runs the runner against a throwaway repository, once with the settings in the environment and once in a `.release.yaml` holding every section both commands read:

- `publish`'s checks that the release request carries the token and the release's tag, name, target commit and not-latest flag, that a public repository's version is announced, and that a private one's run sends nothing to any host but GitHub.
- `vulncheck`'s scans with a stand-in govulncheck that finds an advisory, and checks that the issue it opens carries the token, the title, the label and the advisory.

Graph and wiring tests supply a buffer for the output and an environment with nothing set. Tests that run a command through its root read the real environment, so the package's `TestMain` unsets `GITHUB_ACTIONS`. Either way, a test running in GitHub Actions never writes into the job's summary, annotations or step outputs.

The domain tests (`publish.Run`, the issue reconciliation) take gomock doubles of the GitHub and module proxy interfaces, so they check the tool's own decisions rather than HTTP. The adapters behind those interfaces are tested against the same fake, which answers by request pattern and fails the test on any request nobody stubbed, so a request to the wrong repository or path fails rather than reading as "not found".

## CI layout

- **Two required checks.** The default branch's ruleset requires CI OK, a job that needs every other job and fails only on a failure or cancellation. Skipped matrices count as passing, so a PR touching no module still merges. It also requires PR Title, from its own workflow. That workflow also runs on title edits, and running all of CI on every edit would be wasteful. Skipping CI's jobs on edits would be worse: CI OK would pass for a head commit whose lint had failed.
- **The release tool is checked as a module.** The plan selects `cmd/release` when it changes, for lint, test and scan. Its tests need gorelease, so the test job installs it for that module only.
- **Cached binaries.** Jobs, except publish ([below](#untrusted-code-stays-away-from-releases)), get the release tool from the [release-tool](../.github/actions/release-tool/action.yaml) action. It restores the tool from a cache keyed on everything it's built from (the Go patch, the module's go.mod, go.sum and non-test sources, and the action itself), or builds and caches it, instead of compiling in every job. gorelease and govulncheck aren't built there: the jobs that run them install them from `mise.toml`, so every run uses the one version it pins. The tools come from mise, through the `mise-tools` composite action every job and the release-tool action use: it sets mise up, asks it for the newest Go patch matching `.go-version`, restores mise's data directory from a cache keyed on that patch, the job's tools and `mise.toml`, and installs exactly that Go and what it runs, so a new Go patch rebuilds the `go:` tools with it. GitHub evicts a cache after 7 days unused.
- **Another repository calls `mise-tools` too.** So it reads nothing of the caller's but `mise.toml` and `.go-version`, and its script sits beside it, where `GITHUB_ACTION_PATH` finds it whoever calls. mise reads `.go-version` only when `mise.toml` enables it, and otherwise its shim falls through to the next Go on `PATH`, so the action fails unless the active Go is the one it installed. Comparing versions wouldn't catch that while the runner's own Go happens to be at the same patch, and setting the value in the action would leave developers on another Go than CI's. Its `private-modules` input is opt-in, for a private repository's own modules. `release-tool` stays local: it exists to build this repository's unreleased source.
- **One publish at a time.** Publishes run one after another, and `concurrency.queue: max` keeps every waiting run. With the default, a third quick merge would replace the second's pending publish.
- **Timeouts.** Every job has a timeout, and so does each gorelease run, so a stalled download can't hold the required check for hours.

## Untrusted code stays away from releases

Anyone can open a pull request, and CI runs its code. So the jobs that run it hold nothing worth stealing: a read-only token, no secrets, and a GitHub-hosted runner that's thrown away. The workflow files add two guards:

- **Publish restores no cache.** Every job on `main` can write `main`'s caches, and nothing signs or checks an entry. A compromised tool in a read-only job could leave a fake release tool there for publish, which holds `contents: write`, to run. So publish sets `cache-mode: none` and builds the tool itself, which costs it a compile. It also tells its actions not to try the cache, since GitHub puts a warning on the run for each try it refuses; `cache-mode` stays the guard, in case a later cache step doesn't ask. A pull request's caches were never a way in: only that pull request can restore them.
- **zizmor audits the workflows.** `make lint-ci` fails on a finding of medium severity or above, such as a pull request title interpolated into a script. Its low findings are style.

The rest are repository settings:

- **Private vulnerability reporting is on.** [SECURITY.md](../.github/SECURITY.md) links to its form, which doesn't work without it.
- **Every outside contributor's workflow runs wait for approval.** GitHub's default stops asking after one merged pull request, and a typo fix is enough to earn that. Unapproved runs could use up the runners or push `main`'s caches out.
- **Only listed actions run, pinned by commit SHA:** GitHub's own, `jdx/mise-action` and `amannn/action-semantic-pull-request`. A workflow using another fails until it's added to the list.
- **`main` changes only through a pull request.** It needs no approval, since a sole maintainer can't approve their own.
- **A squash merge takes the pull request's title and body.** GitHub's default takes a single-commit pull request's subject from the commit, which PR Title never checked.

One thing no setting covers: a pull request runs its own copy of the workflows, the Makefiles and the release tool, so it can make CI OK pass. On an outside pull request, read any change to `.github/`, `make/`, `mise.toml`, `cmd/release` or a Makefile before trusting the check.
