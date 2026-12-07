# Spec Delta

## ADDED Requirements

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

CI SHALL scan the binary of every Go-built tool `mise.toml` pins with the scanner it pins, reporting the vulnerable symbols each binary links. A pull request SHALL scan, and fail on findings in, only the `go:`-backend tools, which build with `.go-version`: those whose pin it changes, or all of them when it changes `.go-version`. Prebuilt upstream tools SHALL be scanned only weekly. The weekly scan SHALL scan them all.

#### Scenario: A bumped tool with a vulnerable build
- **WHEN** a pull request bumps a `go:`-backend tool in `mise.toml` to a version whose binary links a vulnerable symbol
- **THEN** that tool's scan fails, and the overall status fails

#### Scenario: A prebuilt tool bumped
- **WHEN** a pull request bumps golangci-lint, whose upstream binary links a vulnerable standard-library symbol
- **THEN** golangci-lint isn't scanned on the pull request, and the weekly issue lists it

#### Scenario: An advisory in a tool the pull request didn't touch
- **WHEN** a pull request bumps shellcheck, and golangci-lint's pinned binary links a vulnerable standard-library symbol
- **THEN** golangci-lint isn't scanned, and the pull request isn't blocked by it

#### Scenario: Go bumped
- **WHEN** a pull request changes `.go-version`
- **THEN** every `go:`-backend tool is scanned, and prebuilt tools such as golangci-lint aren't

#### Scenario: A pull request not touching the pins
- **WHEN** a pull request changes only `logger`
- **THEN** no pinned tool is scanned

## MODIFIED Requirements

### Requirement: Pull requests select the modules they change

For a pull request, CI SHALL treat a library module as changed when its files, other than the `Makefile` at its root, differ between merge base and head. A file counts for its owning module in each layout, so one whose owner changes, as a go.mod is added or removed below it, changes both. A change to root configuration (`.go-version`, `.golangci.yml`, `go.work`, `mise.toml`, `make/module.mk`) SHALL select every module, and one to a module's root `Makefile` that module, for lint and test with no version rules.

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

### Requirement: Pull requests scan their modules for known vulnerabilities

CI SHALL scan every library module it selects for lint and test, and `tools/release`, for known vulnerabilities in the code it builds, using the scanner `mise.toml` pins, and SHALL fail that module's job when a vulnerability is reachable from the module's code. A vulnerability in a dependency the module never calls SHALL NOT fail it. The scan SHALL roll into the pull request's overall status like lint and test, and SHALL be skipped, counting as passing, when no module is selected.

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

A scheduled workflow SHALL scan every library module in `go.work`, every tool under `tools/`, and every Go-built tool `mise.toml` pins, once a week, and SHALL also be runnable on demand. The issue tracks the default branch: a run on any other branch SHALL report its findings without touching the issue tracker. Its findings, counting for a module only those reachable from its code, SHALL be reported in at most one open issue carrying the `govulncheck` label:

- with findings and no such open issue, it SHALL open one listing, per affected module or tool, each advisory's ID, summary, affected dependency and fixed version;
- with findings and such an open issue, it SHALL replace the issue's body with the new report, and SHALL comment on the issue only when the advisories found in each module or tool differ from the previous report's, so an advisory reaching another module, or an advisory gaining or losing a fixed version, counts as a change; when the issue's body no longer records a previous report, it SHALL replace the body without commenting;
- with no findings and such an open issue, it SHALL close the issue with a comment linking the run;
- with no findings and no such issue, it SHALL leave the issue tracker untouched.

When any scan fails to run, the workflow SHALL fail and SHALL leave the issue tracker untouched, and its report SHALL still show the other modules' findings, marked incomplete. A run that finds vulnerabilities and reports them SHALL succeed.

#### Scenario: A new advisory
- **WHEN** the weekly scan finds a reachable vulnerability in `kernel` and no open issue has the `govulncheck` label
- **THEN** an issue labelled `govulncheck` is opened listing `kernel` with the advisory's ID, summary, affected dependency and fixed version, and the run succeeds

#### Scenario: A pinned tool's advisory
- **WHEN** the weekly scan finds a vulnerable symbol linked into the binary of a tool `mise.toml` pins
- **THEN** the issue lists that tool with the advisory, as it lists a module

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

#### Scenario: A run on another branch
- **WHEN** the workflow is started by hand on a branch other than the default
- **THEN** its findings appear in the run's report, and the issue isn't opened, edited, commented on or closed

#### Scenario: A hand-edited body
- **WHEN** someone rewrote the issue's body so it no longer records the previous report, and a scan finds the same advisories
- **THEN** the body is replaced with the new report, and no comment is added

#### Scenario: Too many findings to list
- **WHEN** the findings are too many to list in an issue body
- **THEN** the body is cut down to fit, and a later scan still comments when the findings change

#### Scenario: Everything is fixed
- **WHEN** a scan finds no reachable vulnerabilities and the issue is open
- **THEN** the issue is closed with a comment linking the run

#### Scenario: The scanner can't run
- **WHEN** a module's scan fails, for example because the vulnerability database is unreachable
- **THEN** the run fails, no issue is opened, edited, commented on or closed, and the report shows the other modules' findings marked incomplete
