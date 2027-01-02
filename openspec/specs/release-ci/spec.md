# release-ci Specification

## Purpose

Release CI decides what a pull request must satisfy before it merges, and what a push to main publishes. Every library module's version and tag are then checked by machine, never by hand.

## Requirements

### Requirement: Library modules are the directories listed in go.work

CI SHALL treat exactly the directories listed in the root go.work as library modules. Directories under `tools/` SHALL NOT be library modules, even when they contain a go.mod. Commands under `cmd/` are listed in go.work and SHALL be library modules for every rule CI applies, versioned, tagged and released the same way.

#### Scenario: Tooling is not a library module
- **WHEN** `tools/gen` contains a go.mod and go.work lists only `logger`
- **THEN** CI treats `logger` as the only library module, and never versions, tags or releases `tools/gen`

#### Scenario: A command is released like a library module
- **WHEN** go.work lists `cmd/release`, the command CI runs these checks with, and a pull request changes it
- **THEN** CI checks its VERSION, tag, API minimum, licences and vulnerabilities as it does any library module's, and a push to main releases it

### Requirement: Module tags follow the go command's layout

A module's tag for a version SHALL be `<dir>/v<version>`, except that a module in a major version directory (`<dir>/vN`, with module path ending in `/vN`) SHALL drop that directory: the go command looks for `logger/v2`'s versions under `logger/`. A module's releases SHALL be the tags under its prefix whose major version its module path takes, so modules sharing a prefix never see each other's versions.

#### Scenario: Major version directory
- **WHEN** `logger/v2`, with module path ending in `/logger/v2`, is at VERSION `2.1.0`
- **THEN** its tag is `logger/v2.1.0`

#### Scenario: Shared prefix
- **WHEN** the tags `logger/v1.4.0` and `logger/v2.0.0` exist
- **THEN** `logger`'s highest release is `1.4.0` and `logger/v2`'s is `2.0.0`

### Requirement: Pull requests select the modules they change

For a pull request, CI SHALL treat a library module as changed when its files, except its root `Makefile`, differ between merge base and head. A file counts for its owner in each layout, so one whose owner changes, as a go.mod is added or removed below it, changes both. A change to root configuration (`.go-version`, `.golangci.yml`, `go.work`, `mise.toml`, `make/module.mk`) SHALL select every module, and one to a module's root `Makefile` that module, for lint and test with no version rules.

#### Scenario: One module changed
- **WHEN** a pull request edits only files under `logger/`
- **THEN** lint, test and version checks run for `logger` and for no other module

#### Scenario: Root configuration changed
- **WHEN** a pull request edits only `.golangci.yml`
- **THEN** every library module is linted and tested, and no module needs a VERSION bump

#### Scenario: mise.toml changed
- **WHEN** a pull request edits only `mise.toml`
- **THEN** every library module is linted and tested, and no module needs a VERSION bump

#### Scenario: Only a module's Makefile changed
- **WHEN** a pull request edits only `logger/Makefile`
- **THEN** `logger` is linted and tested, and needs no VERSION bump

#### Scenario: A nested Makefile isn't exempt
- **WHEN** a pull request edits only `logger/testdata/Makefile`
- **THEN** `logger` is changed and needs a VERSION bump

#### Scenario: No module changed
- **WHEN** a pull request edits only files outside every library module and outside root configuration
- **THEN** per-module lint and test are skipped, and the pull request's overall check still passes

#### Scenario: Package moved into a nested module
- **WHEN** a pull request adds `logger/sub/go.mod`, turning the package `logger/sub` into its own module
- **THEN** both `logger/sub` and `logger` are changed, since `logger` loses the package

#### Scenario: Nested module deleted
- **WHEN** a pull request deletes the module `http/server` and every file under it
- **THEN** `http` is not changed

### Requirement: Lint and test see published siblings only

CI SHALL lint and test each selected module the way a consumer would build it: sibling library modules resolve at the versions its go.mod requires, never from the working tree.

#### Scenario: Module relies on an unreleased sibling change
- **WHEN** `logger`'s tests pass only against `kernel`'s working tree, not against the `kernel` version in `logger/go.mod`
- **THEN** `logger`'s test job fails

### Requirement: Changed modules carry a valid VERSION

Every changed library module SHALL have a VERSION file holding a semantic version of the form MAJOR.MINOR.PATCH, with no `v` prefix, pre-release or build suffix.

#### Scenario: Missing VERSION
- **WHEN** a changed module has no VERSION file
- **THEN** the check fails, naming the module

#### Scenario: Malformed VERSION
- **WHEN** a changed module's VERSION holds `v0.2.0` or `0.2`
- **THEN** the check fails, naming the module and the invalid value

### Requirement: VERSION's major matches the module path

A changed module's VERSION SHALL have a major version its module path takes: 0 or 1 for a path without a `/vN` suffix, N for a path ending in `/vN`.

#### Scenario: v2 in place
- **WHEN** `logger`, whose module path has no major suffix, sets VERSION to `2.0.0`
- **THEN** the check fails, saying v2 lives in `logger/v2`

#### Scenario: Wrong major in a major version directory
- **WHEN** `logger/v2` sets VERSION to `0.1.0`
- **THEN** the check fails, saying its module path only takes v2 versions

### Requirement: A changed module's VERSION increases

When a library module that exists on the base branch has changed contents, its VERSION SHALL be greater than its VERSION on the base branch. This applies whatever the change: code, tests, README or godoc. A change to only its root `Makefile` doesn't count.

#### Scenario: Change without a bump
- **WHEN** a pull request edits only `logger/README.md` and leaves `logger/VERSION` at `0.3.0`
- **THEN** the check fails, saying `logger` changed without a VERSION bump

#### Scenario: Version moves backwards
- **WHEN** `logger/VERSION` is `0.3.0` on the base branch and `0.2.9` in the pull request
- **THEN** the check fails, saying the version is not newer than `0.3.0`

#### Scenario: Version bumped
- **WHEN** `logger/VERSION` goes from `0.3.0` to `0.3.1` and every other rule passes
- **THEN** the check passes for `logger`

#### Scenario: A Makefile beside a code change
- **WHEN** a pull request edits `logger/Makefile` and `logger/logger.go`
- **THEN** `logger`'s VERSION must increase, for its code

### Requirement: New modules start at their first version

A library module that doesn't exist on the base branch and has never been released SHALL have its first version as VERSION: `0.1.0`, or `N.0.0` for a module path ending in `/vN`.

#### Scenario: New module at 0.1.0
- **WHEN** a pull request adds `metrics/` with VERSION `0.1.0`
- **THEN** the version check passes for `metrics`

#### Scenario: New module skips ahead
- **WHEN** a pull request adds `metrics/` with VERSION `0.2.0`
- **THEN** the check fails, saying a new module starts at `0.1.0`

#### Scenario: New major version directory
- **WHEN** `logger` has released `1.4.0` and a pull request adds `logger/v2` with VERSION `2.0.0`
- **THEN** the version check passes for `logger/v2`

### Requirement: Restored modules continue above their last release

A library module that doesn't exist on the base branch but was released before it was removed SHALL have a VERSION greater than its last release.

#### Scenario: Restored at a new version
- **WHEN** `metrics` was released at `0.5.0`, removed from main, and a pull request restores it with VERSION `0.6.0`
- **THEN** the version check passes for `metrics`, and the summary shows `0.5.0` as its last release

#### Scenario: Restored at a used version
- **WHEN** a pull request restores `metrics` with VERSION `0.5.0`, its last release
- **THEN** the check fails, saying VERSION must be newer than `0.5.0`

### Requirement: A changed module's tag is unused

The module's tag for its VERSION SHALL NOT already exist. Once a module has failed a VERSION rule, CI SHALL NOT report this or the API minimum as well.

#### Scenario: Tag already taken
- **WHEN** `logger/VERSION` is `0.3.1` and the tag `logger/v0.3.1` already exists
- **THEN** the check fails, naming the existing tag

#### Scenario: One mistake, one problem
- **WHEN** a pull request edits `logger` without bumping VERSION from `0.3.0`, which is tagged
- **THEN** the check reports only the missing bump

### Requirement: VERSION meets the minimum set by the exported-API change

For a changed module that has at least one release and hasn't been renamed since it, CI SHALL compare the module's exported API and requirements against its highest released version. VERSION SHALL be at least the lowest version that comparison allows. The comparison's report SHALL appear in the pull request's check summary.

#### Scenario: No API change
- **WHEN** `logger`'s last release is `0.3.0`, its exported API is unchanged, and VERSION is `0.3.1`
- **THEN** the check passes for `logger`

#### Scenario: New export with a patch bump
- **WHEN** `logger`'s last release is `0.3.0`, the pull request adds an exported method, and VERSION is `0.3.1`
- **THEN** the check fails, saying the change needs at least `0.4.0`

#### Scenario: Breaking change before 1.0
- **WHEN** `logger`'s last release is `0.3.0`, the pull request removes an exported method, and VERSION is `0.4.0`
- **THEN** the check passes for `logger`, and the summary lists the incompatible change

#### Scenario: Breaking change after 1.0
- **WHEN** `logger`'s last release is `1.2.0` and the pull request removes an exported method
- **THEN** the check fails at any VERSION, saying the change needs a new major module path

#### Scenario: Unpublished sibling requirement
- **WHEN** `logger/go.mod` requires a version of `kernel` that has no release
- **THEN** the check fails for `logger`, naming the missing version

#### Scenario: The comparison itself fails
- **WHEN** the API comparison for `logger` errors for any reason
- **THEN** the check fails for `logger` and shows the comparison's output

### Requirement: Repo invariants hold on every pull request

On every pull request, whatever it changes, CI SHALL verify:
- go.work lists every directory outside `tools/` that contains a go.mod, and only those;
- every library module has a README.md, a VERSION file and a root Makefile including `make/module.mk`;
- every library module's path is the repository's path followed by its directory, or its last released path;
- every library module's go directive, and go.work's, names the Go language version in `.go-version`, at any patch release.

#### Scenario: Module missing from go.work
- **WHEN** `cache/go.mod` exists and go.work doesn't list `cache`
- **THEN** the check fails, saying `cache` isn't registered in go.work

#### Scenario: Stale go.work entry
- **WHEN** go.work lists `old` and `old/go.mod` doesn't exist
- **THEN** the check fails, naming the stale entry

#### Scenario: Go version drift
- **WHEN** `.go-version` holds `1.27` and `logger/go.mod` declares `go 1.26`
- **THEN** the check fails, naming `logger/go.mod`

#### Scenario: Patch release forced by a dependency
- **WHEN** `.go-version` holds `1.27` and `logger/go.mod` declares `go 1.27.1`
- **THEN** the Go version check passes

#### Scenario: Module path doesn't match its directory
- **WHEN** the directory `logger` declares the module path `<repository>/log`
- **THEN** the check fails, naming `logger/go.mod` and the path it should declare

#### Scenario: Missing README
- **WHEN** a library module has no README.md
- **THEN** the check fails, naming the module

#### Scenario: Missing Makefile
- **WHEN** a library module has no Makefile, or one that doesn't include `make/module.mk`
- **THEN** the check fails, naming the module

#### Scenario: Not yet renamed
- **WHEN** the repository's path is `go.saifmahmud.name/pkg`, and `kernel` still declares `github.com/sikhlana/pkg/kernel`, the path of its last release
- **THEN** the path check passes for `kernel`

#### Scenario: Renamed to its directory
- **WHEN** the repository's path is `go.saifmahmud.name/pkg` and `log`, last released as `github.com/sikhlana/pkg/log`, declares `go.saifmahmud.name/pkg/log`
- **THEN** the path check passes for `log`

#### Scenario: Renamed to anything else
- **WHEN** `log`, last released as `github.com/sikhlana/pkg/log`, declares `example.com/log`
- **THEN** the check fails, naming `log/go.mod` and the path it should declare

#### Scenario: New module under an old path
- **WHEN** the repository's path is `go.saifmahmud.name/pkg` and a never-released module `cache` declares `github.com/sikhlana/pkg/cache`
- **THEN** the check fails, naming `cache/go.mod` and `go.saifmahmud.name/pkg/cache`

### Requirement: Pull request titles are Conventional Commits

CI SHALL fail a pull request whose title isn't a Conventional Commits 1.0 header with one of the types feat, fix, perf, refactor, test, docs, build, ci, chore or revert. A header's scope and `!` breaking marker are optional. CI SHALL also fail a title whose description starts with an uppercase letter or ends with a period. The check SHALL run again whenever the title is edited or new commits are pushed, so the result always reflects the current title on the current head commit.

#### Scenario: Conventional title passes
- **WHEN** a pull request is titled `feat(cli): add Main and CommandFunc`
- **THEN** the title check passes

#### Scenario: Breaking marker passes
- **WHEN** a pull request is titled `feat(cli)!: drop Exitf`
- **THEN** the title check passes

#### Scenario: Free-form title fails
- **WHEN** a pull request is titled `Add cli.Main and CommandFunc`
- **THEN** the title check fails

#### Scenario: Unknown type fails
- **WHEN** a pull request is titled `feature(cli): add Main`
- **THEN** the title check fails

#### Scenario: Capitalised or punctuated description fails
- **WHEN** a pull request is titled `fix(cli): Handle nil errors.`
- **THEN** the title check fails

#### Scenario: Fixing the title clears the failure
- **WHEN** a pull request whose title check failed is retitled `fix(cli): handle nil errors`
- **THEN** the title check runs again and passes, without a new commit

#### Scenario: Dependabot titles pass
- **WHEN** Dependabot opens a pull request bumping an action a workflow uses
- **THEN** its title starts with `ci(deps): ` and the title check passes

### Requirement: Pull request results are reported in one place

Each failure SHALL be reported against the file to fix. The check summary SHALL list every changed module with its base version, its new version and its outcome. The pull request's module jobs SHALL roll up into a single overall status that fails when any of them fails and passes when every one passes or is skipped. The title check SHALL report as a separate status, so editing the title never re-runs or skips the module jobs.

#### Scenario: Mixed results
- **WHEN** `logger` passes and `metrics` fails its version check in the same pull request
- **THEN** the summary shows `logger` as passing and `metrics` as failing with the reason, an error is attached to `metrics/VERSION`, and the overall status fails

#### Scenario: Title edited
- **WHEN** a pull request's title is edited and no commit is pushed
- **THEN** only the title check runs again, and the overall status for the module jobs keeps its result

### Requirement: Pull requests scan their modules for known vulnerabilities

CI SHALL scan every library module it selects for lint and test for known vulnerabilities in the code it builds, using the scanner `mise.toml` pins, and SHALL fail that module's job when a vulnerability is reachable from the module's code. A vulnerability in a dependency the module never calls SHALL NOT fail it. The scan SHALL roll into the pull request's overall status like lint and test, and SHALL be skipped, counting as passing, when no module is selected.

#### Scenario: A reachable vulnerability in a changed module
- **WHEN** a pull request changes `logger`, and `logger` calls a function in a dependency version with a known vulnerability
- **THEN** `logger`'s vulnerability job fails, and the overall status fails

#### Scenario: An unreachable vulnerability
- **WHEN** a changed module requires a dependency version with a known vulnerability in a function the module never calls
- **THEN** its vulnerability job passes

#### Scenario: An unchanged module
- **WHEN** a pull request changes only `logger`, and `metrics` has a reachable vulnerability
- **THEN** `metrics` isn't scanned, and the pull request isn't blocked by it

#### Scenario: Root configuration changes
- **WHEN** a pull request edits `.go-version`
- **THEN** every library module is scanned

### Requirement: A weekly scan reports vulnerabilities in a single issue

A scheduled workflow SHALL scan every library module in `go.work`, every tool under `tools/`, and every Go-built tool `mise.toml` pins, once a week, and SHALL also be runnable on demand. Its findings, counting for a module only those reachable from its code, SHALL be reported in at most one open issue carrying the `govulncheck` label. A run that finds vulnerabilities and reports them SHALL succeed.

#### Scenario: A pinned tool's advisory
- **WHEN** the weekly scan finds a vulnerable symbol linked into the binary of a tool `mise.toml` pins
- **THEN** the issue lists that tool with the advisory, as it lists a module

### Requirement: The weekly scan opens and closes its issue

With findings and no open issue carrying the `govulncheck` label, the weekly scan SHALL open one listing, per affected module or tool, each advisory's ID, summary, affected dependency and fixed version. With no findings and such an open issue, it SHALL close the issue with a comment linking the run. With no findings and no such issue, it SHALL leave the issue tracker untouched.

#### Scenario: A new advisory
- **WHEN** the weekly scan finds a reachable vulnerability in `kernel` and no open issue has the `govulncheck` label
- **THEN** an issue labelled `govulncheck` is opened listing `kernel` with the advisory's ID, summary, affected dependency and fixed version, and the run succeeds

#### Scenario: Everything is fixed
- **WHEN** a scan finds no reachable vulnerabilities and the issue is open
- **THEN** the issue is closed with a comment linking the run

### Requirement: The weekly scan updates an open issue

With findings and an open issue carrying the `govulncheck` label, the weekly scan SHALL replace the issue's body with the new report, and SHALL comment on the issue only when the advisories found in each module or tool differ from the previous report's, so an advisory reaching another module, or an advisory gaining or losing a fixed version, counts as a change. When the issue's body no longer records a previous report, it SHALL replace the body without commenting.

#### Scenario: The same findings a week later
- **WHEN** the next weekly scan finds the same advisories
- **THEN** the issue's body is replaced with the new report, and no comment is added

#### Scenario: Another advisory appears
- **WHEN** a later scan finds an advisory the previous report didn't list
- **THEN** the issue's body is replaced, and a comment is added

#### Scenario: An advisory reaches another module
- **WHEN** an advisory the report listed for `log` is now also reachable from `kernel`
- **THEN** the issue's body is replaced, and a comment names the advisory in `kernel`

#### Scenario: A fix becomes available
- **WHEN** an advisory the report listed for `kernel` with no fix now has a fixed version
- **THEN** the issue's body is replaced, and a comment says a fix is available, naming the fixed version

#### Scenario: A hand-edited body
- **WHEN** someone rewrote the issue's body so it no longer records the previous report, and a scan finds the same advisories
- **THEN** the body is replaced with the new report, and no comment is added

#### Scenario: Too many findings to list
- **WHEN** the findings are too many to list in an issue body
- **THEN** the body is cut down to fit, and a later scan still comments when the findings change

### Requirement: The weekly scan's issue tracks a complete run on the default branch

The issue tracks the default branch: a run of the weekly scan on any other branch SHALL report its findings without touching the issue tracker. When any scan fails to run, the workflow SHALL fail and SHALL leave the issue tracker untouched, and its report SHALL still show the other modules' findings, marked incomplete.

#### Scenario: A run on another branch
- **WHEN** the workflow is started by hand on a branch other than the default
- **THEN** its findings appear in the run's report, and the issue isn't opened, edited, commented on or closed

#### Scenario: The scanner can't run
- **WHEN** a module's scan fails, for example because the vulnerability database is unreachable
- **THEN** the run fails, no issue is opened, edited, commented on or closed, and the report shows the other modules' findings marked incomplete

### Requirement: A push to main releases every unreleased version

On every push to main, CI SHALL create a GitHub release, with the module's tag for its VERSION on the pushed commit, for each library module whose tag has no release yet. Modules whose current version already has a release SHALL be left untouched. If the tag exists without a release, CI SHALL create the release for the existing tag without moving it. CI SHALL NOT release a VERSION whose major the module path doesn't take.

#### Scenario: One module bumped
- **WHEN** a merge to main bumps `logger/VERSION` to `0.4.0`
- **THEN** a release `logger/v0.4.0` exists on that commit, and no other module gets a release

#### Scenario: Several modules bumped together
- **WHEN** a merge to main bumps both `logger` and `metrics`
- **THEN** each gets its own release, on the same commit

#### Scenario: Re-run
- **WHEN** the release workflow runs again for a commit whose versions are all released
- **THEN** nothing is created or changed

#### Scenario: Missed release is repaired
- **WHEN** the release for `logger/v0.4.0` failed on its merge and a later push to main leaves `logger/VERSION` at `0.4.0`
- **THEN** that later push creates the `logger/v0.4.0` release

#### Scenario: Tag without a release
- **WHEN** the tag `logger/v0.4.0` exists but has no release
- **THEN** CI creates the release for the existing tag and leaves the tag where it is

#### Scenario: Missed release overtaken by another bump
- **WHEN** the release for `logger/v0.4.0` failed on its merge and the next merge bumps `logger/VERSION` to `0.5.0`
- **THEN** CI releases `logger/v0.5.0`, never `logger/v0.4.0`, and warns that `0.4.0` was skipped

#### Scenario: Major mismatch reaches main
- **WHEN** `logger/VERSION` on main is `2.0.0` and `logger`'s module path has no major suffix
- **THEN** CI creates no release for `logger` and the publish fails

### Requirement: Releases describe only their own module

Each release SHALL be titled with its tag. Its notes SHALL list the subjects of commits that touched the module's directory since that module's previous release, or every commit that touched it, for a first release. Publish SHALL NOT ask GitHub to mark a release as the repository's latest. GitHub still treats the newest full release as latest when none is marked, so in practice the most recently published release of any module is shown as latest.

#### Scenario: Notes exclude other modules
- **WHEN** `logger/v0.4.0` is released after commits touching `logger/` and `metrics/`
- **THEN** its notes list only the commits that touched `logger/`

#### Scenario: Latest is never requested
- **WHEN** publish creates `cli/v0.2.0`
- **THEN** the request tells GitHub not to make it the latest release, and whatever GitHub then shows as latest comes from its own fallback

### Requirement: New versions are announced to the module proxy

After creating a release in a public repository, CI SHALL request the new version from the public Go module proxy, so it resolves straight away. A failed request SHALL be reported as a warning and SHALL NOT fail the publish.

#### Scenario: Proxy unavailable
- **WHEN** the proxy request for `logger@v0.4.0` fails
- **THEN** the release still exists, and the run reports a warning, not a failure

### Requirement: Publishes never overlap

Publish runs SHALL execute one at a time, and a waiting run SHALL NOT be cancelled.

#### Scenario: Two quick merges
- **WHEN** two merges to main land seconds apart
- **THEN** their publish runs execute in sequence, and each new version is released exactly once

### Requirement: Renamed modules are validated without a base

A changed module is renamed when its go.mod at its last release declares a different module path from its go.mod at the pull request head. CI SHALL NOT compare a renamed module's API against its last release; it SHALL validate the module as it would a module with no release, and SHALL fail it when that validation fails. VERSION SHALL still be greater than on the base branch. The summary SHALL name the module's last release and the path it was renamed from.

#### Scenario: Renamed with a patch bump
- **WHEN** `logger` was last released at `0.3.0` as `github.com/sikhlana/pkg/logger`, its go.mod now declares `go.saifmahmud.name/pkg/logger`, and VERSION is `0.3.1`
- **THEN** the check passes for `logger`, and the summary shows `0.3.0` and the old path

#### Scenario: Renamed without a bump
- **WHEN** `logger` is renamed and VERSION is still `0.3.0`, as on the base branch
- **THEN** the check fails, saying VERSION must be newer than `0.3.0`

#### Scenario: Renamed with an unpublished sibling
- **WHEN** `logger` is renamed and its go.mod requires `go.saifmahmud.name/pkg/kernel` at a version that has no release
- **THEN** the check fails for `logger`, naming the missing version

### Requirement: The API comparison is bounded in memory and time

CI SHALL stop a module's API comparison once it uses more than its memory cap, 2 GiB unless the check is told otherwise, or runs longer than its time limit. A stopped comparison SHALL fail the check for that module as a problem in the pull request's check summary and annotations, naming the bound it exceeded and its known causes, and SHALL NOT stop the other changed modules from being checked and reported.

#### Scenario: Comparison exceeds the memory cap
- **WHEN** `logger`'s API comparison against its last release grows past 2 GiB, as one does for a generic method returning its own type instantiated with the method's type parameter
- **THEN** the comparison is stopped within a fraction of a second's growth past the cap, and the check fails for `logger` with a problem naming the 2 GiB cap and cycles of generic methods

#### Scenario: Other modules still checked
- **WHEN** a pull request changes `logger`, whose comparison exceeds the memory cap, and `kernel`, whose comparison passes
- **THEN** the check summary shows `kernel` passing and `logger` failing with its problem, and the check fails overall

#### Scenario: Comparison exceeds the time limit
- **WHEN** `logger`'s API comparison runs past its time limit, for example while a base version's download stalls
- **THEN** it is stopped, and the check fails for `logger` with a problem naming the time limit

#### Scenario: Cap set for one run
- **WHEN** the check runs with a memory cap of 512 MiB and a module's comparison peaks at 330 MiB
- **THEN** that module's comparison completes and is judged as usual

#### Scenario: Cap below one MiB refused
- **WHEN** the check is told to use a memory cap of 0 or a negative number of MiB
- **THEN** it fails before checking any module, naming the flag

#### Scenario: Ordinary comparison under the default cap
- **WHEN** a module's comparison peaks at 330 MiB
- **THEN** it completes and is judged as usual, with no bound mentioned

### Requirement: A memory-cap failure names its remedy

A module's API comparison stopped by the memory cap SHALL fail with a problem that names the known cause, a comparison tool too old to handle a cycle of generic methods (such as a generic method returning its own type instantiated with the method's type parameter), and the remedy: checking the comparison tool's pinned version.

#### Scenario: Remedy named
- **WHEN** `logger`'s comparison is stopped by the memory cap
- **THEN** its problem names cycles of generic methods as the known cause and points the author at the comparison tool's pinned version

#### Scenario: A cycle of generic methods compares normally
- **WHEN** `logger` has a generic method returning its own type instantiated with the method's type parameter, in both its last release and the pull request
- **THEN** its API comparison completes and is judged as usual, within the default memory cap

### Requirement: Generated protobuf code matches its sources

On every pull request, and on every push to main before any release is created, CI SHALL run the buf generation directives in every library module holding a `buf.gen.yaml`, with the generator versions `mise.toml` pins, and SHALL fail when that changes or adds any file, naming each one and showing the difference. A failure on main SHALL stop that run from creating releases.

#### Scenario: A source changed without regenerating
- **WHEN** a pull request adds a field to `broadcast/framepb/frame.proto` and leaves `frame.pb.go` as it was
- **THEN** the check fails, naming `broadcast/framepb/frame.pb.go`

#### Scenario: Generated code edited by hand
- **WHEN** a pull request edits a generated test fixture without changing its `.proto`
- **THEN** the check fails, naming the fixture

#### Scenario: Up to date
- **WHEN** every generated file matches what its directive produces
- **THEN** the check passes

#### Scenario: A new generated package
- **WHEN** a pull request adds a module directory with a `buf.gen.yaml` and its `go:generate` directive
- **THEN** the check covers it without any change to CI

#### Scenario: Drift on main
- **WHEN** a push to main holds generated code that doesn't match its sources
- **THEN** the check fails and no release is created in that run

### Requirement: The tools mise pins are scanned for vulnerabilities

CI SHALL scan the binary of every Go-built tool `mise.toml` pins with the scanner it pins, reporting the vulnerable symbols each binary links. Every tool written in Go SHALL be pinned with the `go:` backend, so it builds with `.go-version`. A pull request SHALL scan, and fail on findings in, only the `go:`-backend tools whose pin it changes, or all of them when it changes `.go-version`. The weekly scan SHALL scan them all.

#### Scenario: A bumped tool with a vulnerable build
- **WHEN** a pull request bumps a `go:`-backend tool in `mise.toml` to a version whose binary links a vulnerable symbol
- **THEN** that tool's scan fails, and the overall status fails

#### Scenario: golangci-lint bumped
- **WHEN** a pull request bumps golangci-lint in `mise.toml`
- **THEN** golangci-lint is built with the Go `.go-version` pins and scanned on the pull request

#### Scenario: An advisory in a tool the pull request didn't touch
- **WHEN** a pull request bumps shellcheck, and golangci-lint's pinned binary links a vulnerable standard-library symbol
- **THEN** golangci-lint isn't scanned, and the pull request isn't blocked by it

#### Scenario: Go bumped
- **WHEN** a pull request changes `.go-version`
- **THEN** every `go:`-backend tool is scanned, golangci-lint, buf and actionlint among them

#### Scenario: A pull request not touching the pins
- **WHEN** a pull request changes only `logger`
- **THEN** no pinned tool is scanned

### Requirement: Module files are tidy

CI SHALL fail a selected library module's lint job when its go.mod or go.sum differs from what `go mod tidy` would write, resolving siblings at their published versions, and SHALL show the difference. The same lint a developer runs locally SHALL fail the same way, and the repository's fix step SHALL tidy the module files.

#### Scenario: A requirement no longer used
- **WHEN** a pull request removes `logger`'s last import of a dependency but leaves it in `logger/go.mod`
- **THEN** `logger`'s lint job fails, showing the line `go mod tidy` would remove

#### Scenario: A missing go.sum entry
- **WHEN** `logger/go.sum` lacks a checksum `go mod tidy` would add
- **THEN** `logger`'s lint job fails

#### Scenario: Tidy files
- **WHEN** `logger`'s go.mod and go.sum are what `go mod tidy` writes
- **THEN** the tidy check passes

### Requirement: Dependencies carry an accepted licence

On every pull request, the release check SHALL fail when a dependency that a changed library module, or any module directly under `tools/`, builds, on Linux, macOS or Windows, has a licence outside MIT, BSD-2-Clause, BSD-3-Clause, 0BSD, ISC, Apache-2.0, Zlib, Unlicense, CC0-1.0 and MPL-2.0, or none that can be recognised. It SHALL name the dependency, its version and its licence against the module's go.mod. Test-only dependencies and the repository's own modules SHALL NOT be classified.

#### Scenario: A copyleft dependency
- **WHEN** a pull request makes `logger` import a package from a module licensed GPL-3.0
- **THEN** the release check fails, naming that module, its version and GPL-3.0 against `logger/go.mod`

#### Scenario: A restrictive licence that isn't copyleft
- **WHEN** a changed module builds a dependency licensed under the Commons Clause or PolyForm Noncommercial
- **THEN** the release check fails, naming the licence as not accepted

#### Scenario: A dependency with no recognisable licence
- **WHEN** a changed module builds a dependency whose module has no licence file, or one that matches no known licence
- **THEN** the release check fails, naming the dependency as unrecognised

#### Scenario: Accepted dependencies
- **WHEN** every dependency a changed module builds is licensed MIT, BSD-3-Clause, Apache-2.0 or MPL-2.0
- **THEN** the licence check passes for that module

#### Scenario: A platform-specific dependency
- **WHEN** a changed module builds a dependency only on Windows, and that dependency is licensed GPL-3.0
- **THEN** the release check fails on it, though CI runs on Linux

#### Scenario: A sibling module
- **WHEN** `httprouter` builds `httpserver`, a library module of this repository with no licence file in its own directory
- **THEN** `httpserver` isn't classified, and the check doesn't fail on it

#### Scenario: A test-only dependency
- **WHEN** a module licensed GPL-3.0 is imported only by `logger`'s tests
- **THEN** the licence check passes, since consumers never build it

#### Scenario: An unchanged module
- **WHEN** a pull request changes only `logger`, and `metrics` builds a GPL-3.0 dependency
- **THEN** `metrics` isn't classified, and the pull request isn't blocked by it

#### Scenario: Dependencies that can't be listed
- **WHEN** a changed module's dependencies can't be listed, because it requires an unpublished sibling version or the module proxy fails
- **THEN** the release check reports a problem against that module's go.mod with the go command's output, and still reports every other module's results

#### Scenario: A tool under tools/
- **WHEN** `tools/gen` has a go.mod and builds a GPL-3.0 dependency, and a pull request changes only `logger`
- **THEN** the release check fails, naming that dependency against `tools/gen/go.mod`

#### Scenario: No tools
- **WHEN** the repository has no `tools/` directory
- **THEN** only the changed modules' dependencies are classified, and the check doesn't fail for the missing directory

### Requirement: go.work can be regenerated

The repository SHALL provide a command that writes the whole of go.work: a go directive, the highest of `.go-version`'s Go version and the listed go.mod go directives sharing its language version, then one `use` block listing, as `./<dir>`, exactly the directories outside `tools/` with a go.mod, sorted. Its go.work SHALL pass the go.work and Go version invariants, and rerunning it SHALL leave an up-to-date go.work unchanged.

#### Scenario: A new module
- **WHEN** `cache/go.mod` is added and the command runs
- **THEN** go.work lists `./cache` in its sorted place, and the go.work invariant passes

#### Scenario: A removed module
- **WHEN** `old/go.mod` is deleted and the command runs
- **THEN** go.work no longer lists `./old`

#### Scenario: Nothing changed
- **WHEN** go.work already lists every module directory, sorted, with the go directive the command would write
- **THEN** the command leaves go.work byte for byte as it was

#### Scenario: A module at a patch release
- **WHEN** `.go-version` holds 1.27, `logger/go.mod` declares go 1.27.1, and the command runs
- **THEN** go.work's go directive is 1.27.1, and the go.work and Go version invariants pass

#### Scenario: A broken go.work
- **WHEN** go.work doesn't parse, such as after a merge conflict, and the command runs
- **THEN** it writes a valid go.work listing every module directory

#### Scenario: Tooling isn't registered
- **WHEN** `tools/gen/go.mod` exists and the command runs
- **THEN** go.work doesn't list `./tools/gen`

### Requirement: Pull requests verify the scaffold against the modules' sources

On every pull request, CI SHALL write each variant and layout `pkg new` offers with the pull request's own `cmd/pkg`,
build each against the pull request's library module sources in place of their releases, and fail when any fails to
generate its mocks, lint, build or pass its tests, naming every failing variant, layout and step. A combination whose
repository modules don't build from those sources SHALL be skipped, naming them, and not fail.

#### Scenario: A module change that breaks a template

- **WHEN** a pull request changes an export of httprouter that a template uses and no sibling's source uses, and leaves the template as it was
- **THEN** the scaffold check fails, naming each variant and layout that uses it and the step that failed

#### Scenario: The template fixed in the same pull request

- **WHEN** that pull request also changes the template in `cmd/pkg` to match
- **THEN** the scaffold check passes

#### Scenario: The first tier of a breaking change

- **WHEN** a pull request breaks an httpserver export that httprouter's source uses, leaving httprouter for the next tier once httpserver is released
- **THEN** each http-service combination is reported as skipped, naming httprouter as not building from the pull request's sources, with a warning on the pull request; the cli-tool combinations, which don't build httprouter, run; and the check doesn't fail on the skips

#### Scenario: A pull request that changes no module

- **WHEN** a pull request changes only documentation
- **THEN** the scaffold check still runs and passes

#### Scenario: A new advisory

- **WHEN** a vulnerability is published in a dependency the scaffold calls, and a pull request changes only documentation
- **THEN** the scaffold check isn't failed by it

### Requirement: cmd/pkg's baked values match their sources

On every pull request, and on every push to main before any release is created, CI SHALL fail when the Go version,
tool versions or module index that `cmd/pkg` bakes in differ from what regenerating them from `.go-version`,
`mise.toml`, `go.work` and the module READMEs gives, naming each stale file and showing the difference.

#### Scenario: A tool bumped without regenerating

- **WHEN** a pull request raises golangci-lint's pin in `mise.toml` and leaves `cmd/pkg`'s baked versions as they were
- **THEN** the check fails, naming `cmd/pkg`'s generated file

#### Scenario: A module added through make gowork

- **WHEN** a pull request adds a module and runs `make gowork`
- **THEN** `go.work` and `cmd/pkg`'s module index both list it, and the check passes

#### Scenario: Drift on main

- **WHEN** a push to main holds baked values in `cmd/pkg` that don't match their sources
- **THEN** the check fails and no release is created in that run

### Requirement: Module READMEs follow their outline

On every pull request, CI SHALL fail when any library module's README departs from the outline for its place,
annotating each departure on its line. A module's own lint, which a developer runs locally and CI runs for each selected
module, SHALL report the same departures for that module.

#### Scenario: A selected module's README

- **WHEN** a pull request changes httphealth and removes the With fx subsection from its README
- **THEN** httphealth's lint job fails with an annotation on the README's Usage heading, and the pull request fails

#### Scenario: An outline change that an untouched README breaks

- **WHEN** a pull request changes the outline in `cmd/pkg` so that the README of a module the pull request doesn't touch no longer passes
- **THEN** the pull request fails, naming that README
