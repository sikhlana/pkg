# pkg Specification

## Purpose

A released command that writes create-go-project scaffolds, serves this repository's module recipes at the version a
project uses, and checks module READMEs against the outline those recipes are read from.

## Requirements

### Requirement: Runs from the module proxy

`pkg` SHALL run as `go run go.saifmahmud.name/pkg/cmd/pkg@<version>` on a machine with only Go installed, without a
checkout of this repository. A subcommand that reaches the network SHALL do so only through the go command, so the
module proxy and checksum database settings of the host apply.

#### Scenario: Running the newest release

- **WHEN** a user with Go and no checkout of this repository runs `go run go.saifmahmud.name/pkg/cmd/pkg@latest new --help`
- **THEN** the command prints the usage of `new`

### Requirement: New writes the chosen scaffold

`pkg new` SHALL write every file of the chosen variant, an HTTP service or a command-line tool, and layout, its own
repository or a unit in a monorepo, into its target directory, creating the directory when it's missing, with the
project's name, module path and environment prefix substituted throughout.

#### Scenario: A standalone HTTP service

- **WHEN** `pkg new` runs for an HTTP service named `billing-api` with module path `github.com/acme/billing-api` as its own repository
- **THEN** the target directory holds the service's files, its `go.mod` declares `module github.com/acme/billing-api`, and its config examples use the `BILLING_API_` prefix

#### Scenario: A command-line tool

- **WHEN** `pkg new` runs for a command-line tool
- **THEN** the files it writes include a runnable command and no HTTP server or health probe packages

### Requirement: New writes only inside its target directory

`pkg new` SHALL create and change files only under its target directory. The additions a monorepo unit needs in the
repository's root files SHALL be reported, not written.

#### Scenario: A unit in a monorepo

- **WHEN** `pkg new` scaffolds `services/billing-api` as a unit inside a repository with a root `.gitignore`, `.gitattributes`, `go.work` and `.golangci.yml`
- **THEN** no file outside `services/billing-api` changes, and the report lists the line each root file needs and how to register the module in `go.work`

### Requirement: A unit's place comes from its repository

For a unit, `pkg new` SHALL find the enclosing git repository's root, place the unit in the target directory, which is
`services/<name>` under that root unless given, and derive the unit's references to the root's shared files and the
reported root-file additions from the unit's path. It SHALL refuse a unit outside a git repository, writing nothing.

#### Scenario: A unit outside services

- **WHEN** `pkg new` scaffolds a unit with target directory `apps/billing-api` in a repository
- **THEN** the unit's Makefile includes the root's shared make files from two levels up, and the reported `.gitignore` and `go.work` additions name `apps/billing-api`

#### Scenario: No repository

- **WHEN** `pkg new` scaffolds a unit in a directory that isn't inside a git repository
- **THEN** it exits non-zero saying a unit needs a repository, and writes nothing

### Requirement: New never overwrites a file

When a file the scaffold would write already exists, `pkg new` SHALL leave it unchanged and report it as skipped, and
SHALL still write every other file.

#### Scenario: An existing agent file

- **WHEN** `pkg new` writes a standalone scaffold into a directory that already has an `AGENTS.md`
- **THEN** that `AGENTS.md` is unchanged, the report lists it as skipped, and every other file is written

#### Scenario: Running twice

- **WHEN** `pkg new` runs again with the same inputs on a directory it already scaffolded
- **THEN** no file changes and the report lists every file as skipped

### Requirement: New refuses invalid inputs before writing

`pkg new` SHALL refuse, writing nothing, a name that doesn't start with a lowercase letter, end with a lowercase letter
or digit, and hold only lowercase letters, digits and `-` between, a module path the go command would reject, and a
variant or layout it doesn't offer, and SHALL name the input that's wrong.

#### Scenario: An uppercase name

- **WHEN** `pkg new` runs with the name `BillingAPI`
- **THEN** it exits non-zero naming the name as invalid, and the target directory is untouched

#### Scenario: A name starting with a digit or ending with a hyphen

- **WHEN** `pkg new` runs with the name `2fa-api`, or with the name `api-`
- **THEN** it exits non-zero naming the name as invalid, and writes nothing

#### Scenario: An invalid module path

- **WHEN** `pkg new` runs with a module path containing a space
- **THEN** it exits non-zero naming the module path as invalid, and the target directory is untouched

### Requirement: New names the binary after the module path

The scaffold's ignore lines for the built binary SHALL name the last element of the module path, which `go build .`
names the binary after, and the report SHALL say so when that element differs from the project's name.

#### Scenario: A module path ending in another name

- **WHEN** `pkg new` runs with the name `billing-api` and the module path `github.com/acme/billing`
- **THEN** the scaffold ignores a binary named `billing`, and the report notes that the binary is `billing`, not `billing-api`

### Requirement: New reports what's left to do

After writing, `pkg new` SHALL report the files it wrote, the files it skipped, the root-file additions a unit needs,
and, in order, the commands that fetch, generate, fix, lint, build, test, scan and smoke-test that scaffold, as text by
default and as JSON when asked.

#### Scenario: Steps for a fresh service

- **WHEN** `pkg new` writes a standalone HTTP service
- **THEN** the report's steps include the fetch, gate and smoke commands for an HTTP service, and none of a command-line tool's

#### Scenario: A JSON report

- **WHEN** `pkg new` runs with JSON output requested
- **THEN** it prints one JSON document holding the written files, the skipped files, the root-file additions and the steps

### Requirement: The skill's invocations stay compatible

Every release of `pkg` SHALL accept, with the same meaning, every invocation earlier releases accepted that the skill's
text uses: `new`'s flags, `docs`'s module and topic arguments and `--section` values, `docs layout` and `version`; and
SHALL keep every field of `new`'s JSON report earlier releases printed, since installed copies of the skill run the
newest release. A release MAY add to them.

#### Scenario: A skill written against an earlier release

- **WHEN** a copy of the skill written against release 0.1.0 runs the newest release with 0.1.0's invocations and reads 0.1.0's JSON fields
- **THEN** the command accepts each invocation and its JSON report holds those fields

### Requirement: Scaffolds pin modules at fetch time and tools at release time

The fetch step `pkg new` reports SHALL resolve each of this repository's modules the scaffold uses at its newest
release. The scaffold SHALL declare the Go version, and pin the golangci-lint, modernize, mockgen and govulncheck
versions, that this repository's `.go-version` and `mise.toml` held when the running release of `pkg` was made.

#### Scenario: A module released after the command

- **WHEN** httprouter has a release newer than the newest release of `pkg`, and a scaffold written by `pkg` is fetched
- **THEN** the scaffold requires that newer httprouter release

#### Scenario: Tool versions of the release

- **WHEN** a release of `pkg` was made while `.go-version` held `1.27` and `mise.toml` pinned golangci-lint `v2.15.0`
- **THEN** a scaffold it writes holds `1.27` in `.go-version` and its `go.mod` go line, and pins golangci-lint `2.15.0` in its `mise.toml`

### Requirement: Docs prints a module's usage at the project's version

`pkg docs <module>` SHALL print the Usage section of the module's README as the Go module in the current directory
resolves it, a workspace counting as a module: at the version it requires, or from the local directory a workspace or
replacement points it at. With no module there, or one that doesn't use it, it SHALL use the newest release; any other
failure to resolve it SHALL fail the command. A module is named by its package name or module path.

#### Scenario: Inside a project

- **WHEN** `pkg docs httphealth` runs in a project whose `go.mod` requires httphealth `v0.4.0`, and a newer httphealth release exists
- **THEN** it prints the Usage section of httphealth `v0.4.0`'s README

#### Scenario: Inside a workspace

- **WHEN** `pkg docs httphealth` runs inside a workspace whose `go.work` uses a local httphealth directory
- **THEN** it prints the Usage section of the README in that directory

#### Scenario: At a workspace root with no go.mod

- **WHEN** `pkg docs httphealth` runs in the directory holding a `go.work` that uses a local httphealth directory, with no go.mod of its own
- **THEN** it prints the Usage section of the README in that directory, not the newest release's

#### Scenario: A project the go command rejects

- **WHEN** `pkg docs httphealth` runs in a project whose go.mod needs a newer Go than the one installed, with `GOTOOLCHAIN=local`
- **THEN** it exits non-zero with the go command's error, rather than printing the newest release

#### Scenario: Outside any project

- **WHEN** `pkg docs httphealth` runs in a directory with no `go.mod` above it
- **THEN** it prints the Usage section of httphealth's newest release

#### Scenario: A README without a Usage section

- **WHEN** the version the project requires has a README with no Usage section
- **THEN** `pkg docs` prints the whole README, saying it predates the outline

#### Scenario: An unknown module

- **WHEN** `pkg docs` runs with a name no module of this repository has
- **THEN** it exits non-zero saying no module has that name, and that `pkg docs` alone lists them

### Requirement: Docs prints one topic or section

`pkg docs <module> <topic>` SHALL print only the heading under Usage, at any depth, whose text matches the topic,
ignoring case and treating spaces and hyphens alike, with everything below it, and SHALL fail listing the headings under
Usage when none matches. Asked by option, not by topic, for the Configuration, Exported Members or Test Helpers section,
it SHALL print that section instead of Usage.

#### Scenario: A topic

- **WHEN** `pkg docs httprouter precognition` runs
- **THEN** it prints httprouter's Precognition subsection and nothing else from the README

#### Scenario: A topic below a subsection

- **WHEN** `pkg docs cache read-through` runs, and Read-through is a heading inside one of cache's Usage subsections
- **THEN** it prints that heading and the text below it, up to the next heading at its level or above

#### Scenario: An unknown topic

- **WHEN** `pkg docs httprouter caching` runs and httprouter's Usage has no such heading
- **THEN** it exits non-zero listing the headings under httprouter's Usage

#### Scenario: The configuration section

- **WHEN** `pkg docs httpserver` runs with the option for the Configuration section
- **THEN** it prints httpserver's Configuration section and not its Usage

### Requirement: Docs says where a module's wiring goes in a scaffold

For a module whose wiring has a set place in a scaffolded project, `pkg docs <module>` SHALL follow the module's usage
with where that wiring goes in the scaffold. `pkg docs layout` SHALL print the scaffold's layout and its recipes that
belong to no module.

#### Scenario: A readiness check

- **WHEN** `pkg docs httphealth` runs
- **THEN** after httphealth's usage, it says which function of the scaffold's app package lists readiness checks

#### Scenario: The layout

- **WHEN** `pkg docs layout` runs
- **THEN** it prints the scaffold's tiers and server packages, the steps for adding a domain module, a handler, a server and a command, and the recipes for request ids, operator config in a command-line tool, and a new lint ban

### Requirement: Docs lists the modules

`pkg docs` with no module SHALL list every library module of this repository as of the running release, each with its
module path and its README's overview paragraph, without reaching the network.

#### Scenario: Listing offline

- **WHEN** `pkg docs` runs with no module on a machine with no network access
- **THEN** it lists every library module of this repository with its overview

### Requirement: Readme lint checks module READMEs against their outline

`pkg readme lint <dir>...` SHALL report each way a module's README departs from the outline for its place, each against
the README's path and line, and exit non-zero when it reports any. A directory under `cmd/` takes the command outline;
any other directory holding a go.mod takes the library outline; a directory under `tools/` has none and SHALL be
accepted; any other directory SHALL be reported.

#### Scenario: A conforming library README

- **WHEN** `pkg readme lint` checks a library module whose README has a title, an overview, a Configuration section, an Exported Members section holding a table of Name and Description, and a Usage section with Standalone then With fx subsections
- **THEN** it reports nothing and exits zero

#### Scenario: No configuration

- **WHEN** a library module's Configuration section is prose saying the module has no config, with no table headed Field
- **THEN** `pkg readme lint` accepts it

#### Scenario: A configuration table

- **WHEN** a table in a library module's Configuration section starts with a Field column but its next column isn't Type or its last isn't Description
- **THEN** `pkg readme lint` reports it against the table's header line

#### Scenario: Extra tables and subsections

- **WHEN** a library module's Configuration or Exported Members section holds `###` subsections and tables with other columns, beside what its outline requires
- **THEN** `pkg readme lint` accepts them

#### Scenario: A missing subsection

- **WHEN** a library module's Usage section has a Standalone subsection but no With fx subsection
- **THEN** `pkg readme lint` reports the missing With fx subsection against the Usage heading's line and exits non-zero

#### Scenario: Topics anywhere under Usage

- **WHEN** a library module's Usage section has topic headings before Standalone, between Standalone and With fx, after With fx, and inside them
- **THEN** `pkg readme lint` accepts their placement

#### Scenario: Two headings naming the same topic

- **WHEN** two headings under a module's Usage have the same text once case is ignored and spaces and hyphens are treated alike
- **THEN** `pkg readme lint` reports the second against its line

#### Scenario: Test helpers

- **WHEN** a module has a `testing/<package>test` module but its README has no Test Helpers section, or has one without such a module
- **THEN** `pkg readme lint` reports it

#### Scenario: A table cell

- **WHEN** a table in a module's README has a backtick in a cell, or a row with a different number of columns from its header
- **THEN** `pkg readme lint` reports it against that row's line

#### Scenario: A tool directory

- **WHEN** `pkg readme lint` is given `tools/release`
- **THEN** it reports nothing for it

#### Scenario: A directory without a module

- **WHEN** `pkg readme lint` is given a directory outside `tools/` with no go.mod
- **THEN** it reports that the directory holds no module and exits non-zero

### Requirement: Readme new writes a README the lint accepts

`pkg readme new <dir>` SHALL write a README skeleton for the module in that directory, titled with the directory's path
from the repository root and holding every section the outline for its place requires, including Test Helpers exactly
when a `testing/<package>test` module exists, which `pkg readme lint` accepts as written. It SHALL refuse to replace an
existing README.

#### Scenario: A new module

- **WHEN** `pkg readme new` runs for a new library module directory with a go.mod and no README, before it's listed in go.work
- **THEN** it writes a README that `pkg readme lint` accepts

#### Scenario: An existing README

- **WHEN** `pkg readme new` runs for a directory that already has a README
- **THEN** it exits non-zero and the README is unchanged

### Requirement: Docs reads every section the lint accepts

Every section and every heading under Usage of a README that `pkg readme lint` accepts SHALL be printable by
`pkg docs`, so a README that passes the check is always readable through the command.

#### Scenario: A README that passes

- **WHEN** a module's README passes `pkg readme lint`
- **THEN** `pkg docs` prints its Usage section, its Standalone and With fx subsections, each heading under Usage, and its Configuration and Exported Members sections
