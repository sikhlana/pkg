# release Specification

## Purpose

A released command that plans, checks and publishes the module releases of any repository laid out like this one, public
or private, and scans its modules for known vulnerabilities. The `release-ci` spec holds the rules it applies.

## Requirements

### Requirement: Runs from the module proxy

`release` SHALL run as `go run go.saifmahmud.name/pkg/cmd/release@<version>`, and install with `go install` or as a tool
pinned in `mise.toml`, on a machine with Go and git and without a checkout of this repository. `release version` SHALL
print the version that was installed.

#### Scenario: Pinned in another repository

- **WHEN** a repository's `mise.toml` pins `go:go.saifmahmud.name/pkg/cmd/release` at a released version and `mise install` runs
- **THEN** `release version` prints that version

#### Scenario: Run without installing

- **WHEN** a user with Go and no checkout of this repository runs `go run go.saifmahmud.name/pkg/cmd/release@latest check --help`
- **THEN** the command prints the usage of `check`

### Requirement: Works in any repository with this layout

`release` SHALL apply the same rules in any git repository whose root holds a `go.work`, a `.go-version` and a
`.module-path`, whoever owns it. It SHALL NOT need its own source, or a `tools/` directory, in that repository.

#### Scenario: A repository with no copy of the tool

- **WHEN** an installed `release check` runs in a repository that has library modules, no `cmd/release` and no `tools/`
- **THEN** it checks every changed module's version, API, licences and the repository's invariants, and reports them as it does here

#### Scenario: Publishing another repository's modules

- **WHEN** `release publish` runs on the default branch of another repository, with that repository and a token for it in its settings
- **THEN** each library module there whose version has no release gets one, tagged as the go command expects

### Requirement: The repository declares its module path

`release` SHALL take the path its library modules are named under from `.module-path` at the repository's root, one line
holding a valid module path. When the file is missing or doesn't hold one, `plan`, `check`, `publish` and `vulncheck`
SHALL fail, naming the file, before they check, release or scan anything.

#### Scenario: A path that isn't the repository's address

- **WHEN** `.module-path` holds `example.com/libs` and the module in `logger` declares `example.com/libs/logger`
- **THEN** the module path check passes for `logger`, wherever the repository is hosted

#### Scenario: A module outside the declared path

- **WHEN** `.module-path` holds `example.com/libs` and the never-released module in `logger` declares `example.com/other/logger`
- **THEN** `release check` fails, naming `logger/go.mod` and `example.com/libs/logger`

#### Scenario: No declared path

- **WHEN** `release publish` runs in a repository with no `.module-path`
- **THEN** it fails, naming `.module-path`, and creates no release

#### Scenario: Not a module path

- **WHEN** `.module-path` is empty or holds `https://example.com/libs`
- **THEN** `release check` fails, naming `.module-path` and the value it holds

#### Scenario: Run below the root

- **WHEN** `release check` runs from a directory inside the repository
- **THEN** it reads `.module-path` from the repository's root

### Requirement: A private repository's versions are never announced

`release publish` SHALL request a new version from the module proxy only when GitHub reports the repository it was
released in as public. For any other repository, and when it can't learn which it is, it SHALL send the proxy nothing,
still create the tags and releases, and say in its report that the versions weren't announced.

#### Scenario: A private repository

- **WHEN** `release publish` creates `logger/v0.4.0` in a private repository
- **THEN** the release exists, the proxy receives no request, and the report says the version wasn't announced because the repository isn't public

#### Scenario: A repository visible only inside its organisation

- **WHEN** `release publish` creates `logger/v0.4.0` in a repository whose visibility is internal
- **THEN** the proxy receives no request

#### Scenario: Visibility can't be read

- **WHEN** GitHub fails the request for the repository's visibility after `logger/v0.4.0` is created
- **THEN** the release still exists, the proxy receives no request, and the run succeeds with one warning, however many versions it created

#### Scenario: A public repository

- **WHEN** `release publish` creates `logger/v0.4.0` in a public repository
- **THEN** the version is requested from the proxy
