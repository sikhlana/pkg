# Spec Delta

## MODIFIED Requirements

### Requirement: Library modules are the directories listed in go.work

CI SHALL treat exactly the directories listed in the root go.work as library modules. Directories under `tools/` SHALL NOT be library modules, even when they contain a go.mod. Commands under `cmd/` are listed in go.work and SHALL be library modules for every rule CI applies, versioned, tagged and released the same way.

#### Scenario: Tooling is not a library module
- **WHEN** `tools/release` contains a go.mod and go.work lists only `logger`
- **THEN** CI treats `logger` as the only library module, and never versions, tags or releases `tools/release`

#### Scenario: A command is released like a library module
- **WHEN** go.work lists `cmd/pkg` and a pull request changes it
- **THEN** CI checks its VERSION, tag, API minimum, licences and vulnerabilities as it does any library module's, and a push to main releases it

## ADDED Requirements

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
