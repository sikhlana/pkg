# Spec Delta

## MODIFIED Requirements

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

On every pull request, whatever it changes, CI SHALL verify all of the following:
- go.work lists every directory outside `tools/` that contains a go.mod, and only those;
- every library module has a README.md and a VERSION file;
- every library module's module path is the repository's path followed by its directory, or the path it was last released under;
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

## ADDED Requirements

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
