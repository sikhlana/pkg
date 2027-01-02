# ci-tool-setup Specification

## Purpose

A GitHub action, `mise-tools`, that installs the tools a repository pins for a CI job, with Go and the cache key always
in agreement, for this repository's workflows and for any other repository's that calls it.

## Requirements

### Requirement: A job gets the tools its repository pins

The action SHALL install the Go release that the calling repository's `.go-version` resolves to, unless the job asks for
no Go, and the tools the job names, or all of them, at the versions its `mise.toml` pins, using the mise version that
file's `min_version` names. The job's later steps SHALL run exactly that Go, or the action SHALL fail. It SHALL need no
other file in the calling repository.

#### Scenario: Called from another repository

- **WHEN** a workflow in a repository with a `mise.toml`, a `.go-version` and no Makefile calls `sikhlana/pkg/.github/actions/mise-tools` and names one pinned tool
- **THEN** the job's later steps run that tool and Go at the versions the calling repository pins

#### Scenario: Only what the job names

- **WHEN** a job names one of the five tools `mise.toml` pins
- **THEN** the other four aren't installed

#### Scenario: Every tool

- **WHEN** a job asks for all tools
- **THEN** every tool `mise.toml` pins is installed

#### Scenario: A job that runs no Go

- **WHEN** a job names only shellcheck and asks for no Go
- **THEN** shellcheck is installed at its pinned version, and no Go is

#### Scenario: mise doesn't read .go-version

- **WHEN** the calling repository's `mise.toml` doesn't enable mise's reading of `.go-version` for Go
- **THEN** the action fails, naming that setting, rather than letting later steps run the runner's own Go

#### Scenario: No mise version

- **WHEN** the calling repository's `mise.toml` has no `min_version` line
- **THEN** the step fails, saying which line is missing

### Requirement: Private modules are opt-in

The action SHALL set up private module access only when its `private-modules` input holds module path patterns, in the
form `GOPRIVATE` takes. The job's later steps SHALL then fetch matching modules straight from their repositories, never
through the public module proxy or checksum database, using the job's own token for the calling repository.

#### Scenario: A private sibling

- **WHEN** a job passes `private-modules: example.com/libs`, whose modules live in the calling repository, and a later step builds a module that requires a released sibling
- **THEN** the sibling resolves from the calling repository, and no request for it reaches the public proxy or checksum database

#### Scenario: A token that can't read the repository

- **WHEN** the job's token has no read access to the calling repository's contents and `private-modules` is set
- **THEN** the action's own step fails, rather than a later build or check

#### Scenario: Input left out

- **WHEN** a job calls the action without `private-modules`
- **THEN** the action leaves git's and Go's configuration as it found them, and no token in either
