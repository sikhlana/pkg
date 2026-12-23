# Spec Delta

## MODIFIED Requirements

### Requirement: Self-contained

Every scaffold file SHALL come from the skill's text or from a release of this repository's `pkg` command, run from the Go module proxy. The skill SHALL NOT refer to paths, scripts or rule files on the author's machine, and SHALL NOT name modules or services that aren't public. It SHALL state its prerequisites, and scaffolding and verifying SHALL reach only public sources over the network: the Go module proxy and checksum database, the releases mise installs, and the vulnerability database.

#### Scenario: A machine without the author's files
- **WHEN** an agent follows the skill on a machine that has only mise, git, curl and make, with Go and the linters installed through mise as the skill says
- **THEN** it writes every file of the scaffold through `pkg new` and runs its gates without reading any private or machine-local source

#### Scenario: No private references
- **WHEN** the skill's text is searched for machine-local paths or non-public module paths
- **THEN** none are found

### Requirement: Current module releases

The scaffold SHALL pin the newest released version of every module of this repository it uses, resolved when its dependencies are first fetched, and SHALL declare the Go version, and pin the tool versions, that this repository declared when the release of `pkg` that wrote it was made.

#### Scenario: A module released since the skill was written
- **WHEN** a module the scaffold uses has a release newer than the skill's text and the newest release of `pkg`
- **THEN** the scaffold pins that newer release

#### Scenario: Tool versions follow the command's release
- **WHEN** the release of `pkg` that wrote a scaffold was made while this repository's `.go-version` held `1.27` and its `mise.toml` pinned golangci-lint `v2.15.0`
- **THEN** the scaffold declares Go `1.27` and pins golangci-lint `2.15.0`

## ADDED Requirements

### Requirement: Installed copies scaffold with the current templates

A copy of the skill installed before a template changed SHALL scaffold with the templates of the newest `pkg` release,
since the skill carries no templates of its own.

#### Scenario: A template fixed after install

- **WHEN** a user installed the skill, a template fix was then released in `pkg`, and the user scaffolds a project
- **THEN** the scaffold has the fix without the skill being reinstalled

### Requirement: Existing files are merged, not replaced

When `pkg new` skips a file that already exists, the skill SHALL have the agent merge the scaffold's lines into it
rather than replace it. For a monorepo unit, it SHALL have the agent apply the root-file additions the command reports,
following the repository's own conventions.

#### Scenario: An existing ignore file

- **WHEN** a standalone scaffold is written into a repository that already has a `.gitignore`
- **THEN** the `.gitignore` keeps its own lines and gains the scaffold's

#### Scenario: A repository that regenerates go.work

- **WHEN** a unit is scaffolded into a monorepo with its own target that rewrites `go.work`
- **THEN** the unit is registered in `go.work` through that target
