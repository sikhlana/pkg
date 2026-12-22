# go-project-scaffolding Specification

## Purpose

An agent skill, published from this repository, that scaffolds a Go service or command-line tool on its modules: installable by anyone, needing only public sources and this repository's released pkg command, which writes the scaffold, and producing a project that builds and passes its own gates on the modules' current releases.

## Requirements

### Requirement: Installable from the repository

The skill SHALL be installable from this repository by name with the skills CLI, for any agent that CLI supports, and SHALL be discoverable without extra configuration.

#### Scenario: Installing by name
- **WHEN** a user runs `npx skills add sikhlana/pkg --skill create-go-project`
- **THEN** the skill is installed for the agents they choose, and their agent offers it when they ask to scaffold a Go service or CLI

#### Scenario: Listing the repository's skills
- **WHEN** a user runs `npx skills add sikhlana/pkg --list`
- **THEN** create-go-project is listed with its description

### Requirement: Self-contained

Every scaffold file SHALL come from the skill's text or from a release of this repository's `pkg` command, run from the Go module proxy. The skill SHALL NOT refer to paths, scripts or rule files on the author's machine, and SHALL NOT name modules or services that aren't public. It SHALL state its prerequisites, and scaffolding and verifying SHALL reach only public sources over the network: the Go module proxy and checksum database, the releases mise installs, and the vulnerability database.

#### Scenario: A machine without the author's files
- **WHEN** an agent follows the skill on a machine that has only mise, git, curl and make, with Go and the linters installed through mise as the skill says
- **THEN** it writes every file of the scaffold through `pkg new` and runs its gates without reading any private or machine-local source

#### Scenario: No private references
- **WHEN** the skill's text is searched for machine-local paths or non-public module paths
- **THEN** none are found

### Requirement: Inputs are gathered before anything is written

The skill SHALL have the agent ask for the project's name, module path, variant and layout, with a recommended default for each, before writing any file, and SHALL NOT have it fill a missing answer with a guess.

#### Scenario: Missing answers
- **WHEN** a user asks for a new service without giving its module path
- **THEN** the agent asks for it, proposing a default, and writes nothing until it's answered

### Requirement: Two variants, two layouts

The skill SHALL scaffold either an HTTP service or a command-line tool, each either as its own repository or as a unit inside an existing monorepo. A command-line tool SHALL have no servers and no health probes. A monorepo unit SHALL reuse the repository's existing root tooling rather than adding copies.

#### Scenario: A command-line tool
- **WHEN** a user scaffolds a command-line tool
- **THEN** the project has a runnable command, no HTTP servers and no health endpoints

#### Scenario: A unit in a monorepo
- **WHEN** a user scaffolds a service inside a monorepo that already has root lint, make and CI configuration
- **THEN** the unit gets its own module and Makefile, and no second copy of the root configuration

### Requirement: Current module releases

The scaffold SHALL pin the newest released version of every module of this repository it uses, resolved when its dependencies are first fetched, and SHALL declare the Go version, and pin the tool versions, that this repository declared when the release of `pkg` that wrote it was made.

#### Scenario: A module released since the skill was written
- **WHEN** a module the scaffold uses has a release newer than the skill's text and the newest release of `pkg`
- **THEN** the scaffold pins that newer release

#### Scenario: Tool versions follow the command's release
- **WHEN** the release of `pkg` that wrote a scaffold was made while this repository's `.go-version` held `1.27` and its `mise.toml` pinned golangci-lint `v2.15.0`
- **THEN** the scaffold declares Go `1.27` and pins golangci-lint `2.15.0`

### Requirement: The scaffold passes its own gates

A freshly scaffolded project SHALL fetch, generate its mocks, pass its linter with no findings, build, pass its tests and its vulnerability scan, and leave no change behind when its dependencies are tidied, using only the commands the scaffold itself provides.

#### Scenario: Gates on a fresh scaffold
- **WHEN** either variant is scaffolded and its fix, lint, build, test and vulnerability targets are run
- **THEN** each succeeds, the tests are seen running, and tidying the dependencies leaves the tree unchanged

### Requirement: API servers declare their routes

A scaffolded HTTP service SHALL serve a public API and an internal API on separate listeners, each declaring every route it serves in one place, and SHALL answer errors, unknown paths included, as RFC 9457 problem details.

#### Scenario: Default listeners
- **WHEN** a scaffolded service runs `serve` with no config
- **THEN** its public API answers on 8080 and its internal API on 8090

#### Scenario: Unknown paths
- **WHEN** a path no route serves is requested from the public API
- **THEN** the response is a 404 with an `application/problem+json` body

### Requirement: Probes follow the servers and the app's checks

A scaffolded HTTP service SHALL answer liveness and readiness probes on a listener of their own, with readiness failing until its API servers serve and from the moment they start draining, and running at least one example check from the app's own code.

#### Scenario: Probes while serving
- **WHEN** the service is serving on its default ports and its example check passes, and `/healthz` and `/readyz` are requested on 9090
- **THEN** both answer 200

### Requirement: Shutdown drains after a delay

Once told to stop, a scaffolded HTTP service SHALL keep accepting on its API listeners for a drain delay while readiness fails, then drain and exit cleanly.

#### Scenario: Stopping
- **WHEN** the running service is interrupted
- **THEN** readiness fails while the API listeners still accept, and the process exits 0 once they have drained

### Requirement: Server telemetry comes from the modules

A scaffolded HTTP service SHALL trace and measure its API servers' requests through the modules' own instrumentation, listing the telemetry modules for traces and metrics, and SHALL carry no tracing middleware of its own. Its public server SHALL start its own traces by default, and its internal server SHALL continue its callers'.

#### Scenario: A traced request
- **WHEN** a scaffolded service runs `serve` with a collector endpoint configured and its public API is requested
- **THEN** the collector receives a server span named after the request's method and matched route, and the HTTP server metrics for it

#### Scenario: No tracing code in the scaffold
- **WHEN** a service is scaffolded
- **THEN** none of its server packages wraps the router in otelhttp, and its go.mod doesn't require otelhttp directly

#### Scenario: The public server starts its own traces
- **WHEN** a scaffolded service runs `serve` with no config and a collector endpoint, and its public API is requested with a `traceparent` with trace id T
- **THEN** the exported server span has a trace id other than T and links to the incoming span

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
