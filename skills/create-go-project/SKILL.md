---
name: create-go-project
description: >
  Scaffold a new Go service or Go CLI on go.saifmahmud.name/pkg: fx graph on the shared kernel, Cobra commands,
  configloader + configvalidator operator config, slog logging, OpenTelemetry, httprouter on Echo v5 with
  public :8080 / internal :8090 and httphealth probes on :9090, testify + gomock tests, golangci-lint, make targets
  on mise-pinned host tools, Dockerfile and CI. Use whenever the user wants a new Go service, Go microservice, Go CLI
  or command-line tool, or asks to scaffold, bootstrap or start a Go project or app, even if they don't name the
  modules.
---

# Create Go Project

Scaffold a Go service (`http-service`) or command-line tool (`cli-tool`) on `go.saifmahmud.name/pkg`. Every file
the scaffold needs is inlined below: write them as given, substituting the placeholders. Don't improvise wiring;
the templates were built and tested against the real module APIs. A target repository's own `AGENTS.md` or
`CLAUDE.md` wins over anything here.

Prerequisites: `mise`, `git`, `curl` and `make` on the host. Go, golangci-lint and modernize come through mise
(Step 5). Scaffolding reaches only public sources: the Go module proxy, the modules' public tags and Go version on
GitHub, the tool releases mise installs, and the Go vulnerability database.

The shape, in one breath: `main.go` hands `cli.Main` the command tree; `cmd/` is wiring only (each command picks
the runners its app runs); `internal/app` builds the one `kernel.App` whose shared graph has three tiers, each its own
function (`InfrastructureModules`, `DomainModules`, `ServiceModules`); each server lives in a package of its own
(`internal/public`, `internal/private`) that declares it with `httprouter.ProvideServer`, from a Spec holding its
operator Config beside its developer Settings (the drain delay among them), listing every handler it serves; probes
come from `httphealth`, which follows the servers a command runs; `Config` holds only operator-tunable values, loaded
and validated by `configloader` at startup; every named constructor provided to fx takes one `Params` struct
embedding `fx.In`, while inline adapters (hello's one-line `Greeter` binding) are exempt; run loops are opt-in per
command; tests are white-box through `export_test.go`, assert with testify, mock with gomock.

## Step 1: Gather inputs

Ask before creating anything, batching the questions with a recommended default for each: the
placeholders below, plus purpose, deploy target and environments, CI/release flow, licence and
visibility. Never fill a gap with a guess, and write nothing until every answer is in:

| Placeholder | Meaning | Example |
|-------------|---------|---------|
| {{NAME}} | Binary and app name: lowercase letters, digits, - | billing-api |
| {{MODULE}} | Go module path | github.com/acme/billing-api |
| {{ENV}} | Env prefix: {{NAME}} uppercased, - to _ (configloader derives it; you only need it for docs and tests) | BILLING_API |
| {{GO_VERSION}} | Go version (Step 2) | 1.27 |
| type | http-service or cli-tool | |
| layout | its own repo, or a unit inside a monorepo (services/{{NAME}}/) | |

Propose a `{{MODULE}}` whose last element is `{{NAME}}`, and ask the user to keep them equal: `go build .` names the
binary after the module path's last element, and the `.gitignore` lines in Step 3 name it `{{NAME}}`. If the user
wants a different last element, write that element in place of the binary's `{{NAME}}` in those `.gitignore` lines.

If the target is an existing repo, read its `AGENTS.md`/`CLAUDE.md` first; if it already has a Go unit, match that
unit's structure where it differs from this skill.

## Step 2: Resolve versions

Use the newest released version of every `go.saifmahmud.name/pkg` module, and the Go version it is built for. The
modules' source and tags live in their GitHub repository; these two commands only read its public data and need no
Go:

```sh
# Latest <module>/vX.Y.Z tag per module.
git ls-remote --tags --refs https://github.com/sikhlana/pkg | sed 's#.*refs/tags/##' | sort -V \
  | awk -F/v '{latest[$1]=$0} END {for (m in latest) print latest[m]}' | sort

# Go version the modules declare: becomes .go-version and the go.mod go line.
curl -fsSL https://raw.githubusercontent.com/sikhlana/pkg/main/.go-version
```

A tag `http/httprouter/v0.16.0` is the module `go.saifmahmud.name/pkg/http/httprouter` at `v0.16.0`. The templates were
last verified with these; anything newer from the commands above wins, and when a minor version moved, skim that
module's README (Step 7) before writing:

| Module | Verified | http-service | cli-tool |
|--------|----------|--------------|----------|
| go.saifmahmud.name/pkg/cli | v0.5.1 | yes | yes |
| go.saifmahmud.name/pkg/kernel | v0.6.0 | yes | yes |
| go.saifmahmud.name/pkg/kernelrun | v0.6.0 | yes (tests) | yes |
| go.saifmahmud.name/pkg/config/configloader | v0.5.0 | yes | add with a Config |
| go.saifmahmud.name/pkg/config/configvalidator | v0.4.0 | yes | add with a Config |
| go.saifmahmud.name/pkg/log | v0.4.0 | yes | yes |
| go.saifmahmud.name/pkg/http/httpserver | v0.11.0 | yes | no |
| go.saifmahmud.name/pkg/http/httprouter | v0.16.0 | yes | no |
| go.saifmahmud.name/pkg/http/httphealth | v0.4.0 | yes | no |
| go.saifmahmud.name/pkg/http/httpnegotiation | v0.5.0 | yes | no |
| go.saifmahmud.name/pkg/http/httpvalidation | v0.5.0 | yes | no |
| go.saifmahmud.name/pkg/telemetry | v0.8.0 | yes | yes |
| github.com/labstack/echo/v5 | v5.4.7 | yes | no |
| go.uber.org/mock (mockgen tool) | v0.6.0 | yes | yes |
| golang.org/x/vuln (govulncheck tool) | v1.10.0 | yes | yes |
| golangci-lint (pinned in mise.toml) | v2.15.0 | yes | yes |
| modernize (pinned in mise.toml) | v0.53.0 | yes | yes |

Go `{{GO_VERSION}}` was 1.27 at verification. The scaffold doesn't import `tls/tlsconfig`, `url/urlmask`,
`http/httpproblem` or `config/configvalue` itself, and any of them can be added when the service needs it:
httpserver and telemetry already pull tlsconfig in for TLS settings and httprouter renders problems through
httpproblem; urlmask makes a URL safe to log, and a configvalue field carries a value an operator may give as a file.

## Step 3: Baseline files

Standalone repo:

1. `git init` (or branch off `origin/<default>` in an existing repo), then write `.go-version` containing exactly
   `{{GO_VERSION}}`, the `go.mod` template and the `mise.toml` template from Step 4.
2. Write `AGENTS.md`, `.editorconfig`, `.gitattributes`, `.gitignore` and `.dockerignore` from the templates below,
   then link `CLAUDE.md` to `AGENTS.md`, so every agent reads the one file: `ln -s AGENTS.md CLAUDE.md`. Never
   overwrite one the repo already has; merge the project's lines into it instead.
3. Write `make/common.mk` and `make/service.mk` below, unchanged.
4. Write CI: `ci.yaml`, `pr-title.yaml` and `vulncheck.yaml` to `.github/workflows/`; `dependabot.yaml` and
   `actionlint.yaml` to `.github/`. CI installs Go and golangci-lint with mise-action from `.go-version` and
   `mise.toml`, so the versions `make lint` uses are pinned once.

Unit in a monorepo (`services/{{NAME}}/`): `.go-version`, `mise.toml`, `.golangci.yml`, `make/` and CI live at the
repo root already; don't add copies, and skip `AGENTS.md`, `.editorconfig` and CI below. Write `.dockerignore` into
the unit's own directory, beside its `Dockerfile`: `make image` builds from there, and Docker reads `.dockerignore`
only at the root of the build context, so without it the unit's `.envrc`, tooling and tests reach the build stage.
Append the unit's project lines to the root files the monorepo owns, unless they're already there:
`/services/{{NAME}}/{{NAME}}` to `.gitignore` (the binary `go build .` leaves in the unit) and
`mock_*_test.go linguist-generated=true` to `.gitattributes`. Write the unit `Makefile` below as the unit's
`Makefile` and add the extra targets of Step 4's `Makefile` below its includes; set `local-prefixes` in the root
`.golangci.yml` if the module path isn't covered. Register the module in `go.work` with the repo's own target for
it if it has one (a target that regenerates the file keeps its `use` list ordered and complete, where
`go work use` appends), otherwise with `go work use ./services/{{NAME}}` from the repo root (`go work init
./services/{{NAME}}` when the repo has no `go.work` yet).

#### `AGENTS.md`

Point, don't restate, and never copy versions into it. A cli-tool drops the `internal/config` row unless it has a
`Config`, and the server row.

````markdown
# {{NAME}}

TODO: what {{NAME}} is, in one or two sentences.

## Read these first

| File | Owns |
|------|------|
| internal/app/app.go | The fx graph: the modules every command shares, one function per tier |
| internal/config | The operator config: every value an operator can set, its defaults and its validation |
| internal/public, internal/private | One server each: its name, config, settings, default port, middleware and the handlers it serves |
| .golangci.yml | Lint and format rules, including the "use X, not Y" bans |

## Build, test, run

Tools run on the host, pinned by mise (`mise install` once); run make through direnv (`direnv exec . make <target>`).

- `make install` / `make tidy`: fetch modules (with `make vulncheck`, the only steps with network)
- `make generate`: regenerate mocks
- `make fix`, then `make lint`
- `make build`, `make test`, `make test-short`
- `make vulncheck`
- `make image`
````

#### `.editorconfig`

```ini
root = true

[*]
charset = utf-8
end_of_line = lf
indent_size = 2
indent_style = space
insert_final_newline = true
trim_trailing_whitespace = true

[*.go]
indent_size = 4
indent_style = tab

[*.{php,py}]
indent_size = 4

[*.md]
trim_trailing_whitespace = false

[{Makefile,*.mk}]
indent_style = tab
```

#### `.gitattributes`

```text
* text=auto eol=lf

# Go
*.go diff=golang
go.sum linguist-generated=true
# mockgen output.
mock_*_test.go linguist-generated=true
```

#### `.gitignore`

```text
# direnv: .envrc is local; each unit commits an .envrc.example
.envrc

# Editor / OS noise
**/.DS_Store
**/.idea/
**/.vscode/
**/*.swp
**/*.swo

# Logs and runtime droppings
**/*.log
/tmp/

# Tooling caches (containerised toolchains write here)
.cache/

# Build outputs: anchored to the root, so a Go package such as internal/build is still committed.
/dist/
/build/
/out/

# Go: go.work is committed, go.work.sum is local-only
go.work.sum
vendor/
*.test
*.out

# Local-only agent files and secrets: never committed.
CLAUDE.local.md
AGENTS.local.md
.claude/settings.local.json
*.pem
*.p12
.envrc*
!.envrc.example

# The binary `go build .` leaves in the root.
/{{NAME}}
```

#### `.dockerignore`

```text
# Keep the build context small and never ship secrets, VCS or vendored trees.
# Each image builds from its own directory; this is the baseline for that directory.
**/.git/
**/.github/
**/.infra/
**/.cache/
**/node_modules/
**/vendor/
**/.venv/
**/__pycache__/
/dist/
/build/
**/.envrc*
**/.DS_Store
**/*.swp
**/*.swo
.idea/
.vscode/
docs/
tests/
tmp/
.dockerignore
.editorconfig
.gitattributes
.gitignore
Dockerfile
README.md

# Tooling and tests stay out of the image's context.
Makefile
make/
.golangci.yml
AGENTS.md
CLAUDE.md
**/*_test.go
```

#### `make/common.mk`

```make
# make/common.mk: every toolchain runs on the host, pinned per repo by mise; run `mise install` once.
# Include from a unit Makefile with a relative path: include ../../make/common.mk
#
# Rules this encodes:
# - Tool versions come from the root .<tool>-version files and mise.toml (the single sources).
# - Only the fetch steps use the network; build, test and codegen run offline against the fetched cache.
# - Dependency code runs as you on the host: it sees the unit's .envrc and all of $HOME. Accepted; the
#   mitigations are install scripts off unless allow-listed, frozen lockfiles, and no secrets in a unit's
#   .envrc.

REPO_ROOT ?= $(abspath $(dir $(lastword $(MAKEFILE_LIST)))/..)
export REPO_ROOT

GO_VERSION     := $(shell cat $(REPO_ROOT)/.go-version 2>/dev/null)
NODE_VERSION   := $(shell cat $(REPO_ROOT)/.node-version 2>/dev/null)
PYTHON_VERSION := $(shell cat $(REPO_ROOT)/.python-version 2>/dev/null)

# Go: only the fetch step reaches the module proxy; the rest run with GOPROXY=off. GOTOOLCHAIN=local keeps
# Go on the version mise installed from .go-version, as CI does: a go.mod asking for a newer one fails
# instead of downloading it.
GO_FETCH = GOTOOLCHAIN=local
GO_RUN   = GOTOOLCHAIN=local GOPROXY=off GOFLAGS=-mod=readonly

# Node/Python install steps run arbitrary code (postinstall, build backends) and need the network.
NODE_FETCH = pnpm
NODE_RUN   = pnpm_config_offline=true pnpm

PY_FETCH = uv
PY_RUN   = UV_OFFLINE=1 uv
```

#### `make/service.mk`

```make
# make/service.mk: default targets per language. A unit Makefile sets UNIT_LANG and includes this
# after common.mk; override any target below the includes when a unit needs to. Not LANG: make passes
# a variable it overrides on to recipes, so every tool would get LANG=go and lose its locale.

ifeq ($(UNIT_LANG),go)
.PHONY: install tidy lint fix test test-short build
install:
	$(GO_FETCH) go mod download
tidy:
	$(GO_FETCH) go mod tidy
lint:
	$(GO_RUN) golangci-lint run ./...
fix:
	$(GO_RUN) sh -c 'modernize -fix ./... && golangci-lint run --fix ./...'
test:
	$(GO_RUN) go test -count=1 ./...
test-short:
	$(GO_RUN) go test -count=1 -short ./...
build:
	$(GO_RUN) go build ./...
endif

ifeq ($(UNIT_LANG),node)
.PHONY: install lint fix typecheck test build
install:
	$(NODE_FETCH) install --frozen-lockfile --ignore-scripts
lint:
	$(NODE_RUN) lint
fix:
	$(NODE_RUN) exec eslint --fix .
typecheck:
	$(NODE_RUN) typecheck
test:
	$(NODE_RUN) test
build:
	$(NODE_RUN) build
endif

ifeq ($(UNIT_LANG),python)
.PHONY: install lint test
install:
	$(PY_FETCH) sync --frozen
lint:
	$(PY_RUN) run ruff check .
test:
	$(PY_RUN) run pytest
endif
```

#### Unit `Makefile` (monorepo unit)

```make
# {{NAME}}: run from this directory through direnv, so the unit's .envrc loads: `direnv exec . make test`.
UNIT_LANG := go
include ../../make/common.mk
include ../../make/service.mk
```

#### `.github/workflows/ci.yaml`

```yaml
# Go repo CI: lint, test and vulnerability scan on PRs and in the merge queue, with one aggregator
# check ("CI OK") for branch protection.
# mise installs Go from .go-version and golangci-lint from mise.toml, the versions make uses locally.
name: CI

on:
  pull_request:
  merge_group:

permissions:
  contents: read

concurrency:
  group: ci-${{ github.event.pull_request.number || github.ref }}
  cancel-in-progress: true

env:
  GOTOOLCHAIN: local

jobs:
  lint:
    name: Lint Go Code
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - name: Check Out Repository
        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - name: Set Up Pinned Tools
        uses: jdx/mise-action@924e7c586e33d7d4bae9c14e26c5d22e2beb6e78 # v5.3.0
        with:
          # Only what this job runs; modernize is a local `make fix` tool.
          install_args: go golangci-lint
      - name: Run golangci-lint
        run: golangci-lint run ./...

  test:
    name: Test Go Code
    runs-on: ubuntu-latest
    timeout-minutes: 20
    steps:
      - name: Check Out Repository
        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - name: Set Up Pinned Tools
        uses: jdx/mise-action@924e7c586e33d7d4bae9c14e26c5d22e2beb6e78 # v5.3.0
        with:
          install_args: go
      - name: Run Go Tests
        run: go test -count=1 ./...

  vulncheck:
    name: Scan for Vulnerabilities
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - name: Check Out Repository
        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - name: Set Up Pinned Tools
        uses: jdx/mise-action@924e7c586e33d7d4bae9c14e26c5d22e2beb6e78 # v5.3.0
        with:
          install_args: go
      # govulncheck is a tool directive in go.mod (`go get -tool golang.org/x/vuln/cmd/govulncheck`),
      # so its version is pinned and bumped like any dependency.
      - name: Run govulncheck
        run: go tool govulncheck ./...

  # The one check branch protection requires. Skipped jobs count as passing.
  ci-ok:
    name: CI OK
    if: always()
    needs: [lint, test, vulncheck]
    runs-on: ubuntu-latest
    timeout-minutes: 5
    steps:
      - name: Fail If Any Job Failed or Was Cancelled
        if: contains(needs.*.result, 'failure') || contains(needs.*.result, 'cancelled')
        run: exit 1
```

#### `.github/workflows/pr-title.yaml`

```yaml
# Squash merges make the PR title the commit subject. With an associated ticket it's
# `<TICKET>: <title>` (e.g. `ABC-123: Add image retention job`); otherwise a Conventional Commit.
# Kept out of ci.yaml so editing a title doesn't re-run CI.
name: PR Title

on:
  pull_request:
    types: [opened, edited, reopened, synchronize]

permissions: {}

concurrency:
  group: pr-title-${{ github.event.pull_request.number }}
  cancel-in-progress: true

jobs:
  pr-title:
    name: Check PR Title
    runs-on: ubuntu-latest
    timeout-minutes: 5
    permissions:
      pull-requests: read
    steps:
      # The title is untrusted input: read it from the environment, never interpolate it into the script.
      - name: Check for a Ticket-Prefixed Title
        id: ticket
        env:
          TITLE: ${{ github.event.pull_request.title }}
        run: |
          if [[ "${TITLE}" =~ ^[A-Z][A-Z0-9]+-[0-9]+:\ [^[:space:]] ]]; then
            echo "Ticket-prefixed title: ${TITLE%%:*}"
            echo "ticket=true" >> "${GITHUB_OUTPUT}"
          else
            echo "ticket=false" >> "${GITHUB_OUTPUT}"
          fi
      - name: Check the Title Is a Conventional Commit
        if: steps.ticket.outputs.ticket != 'true'
        uses: amannn/action-semantic-pull-request@48f256284bd46cdaab1048c3721360e808335d50 # v6.1.1
        env:
          GITHUB_TOKEN: ${{ github.token }}
        with:
          types: |
            feat
            fix
            perf
            refactor
            test
            docs
            build
            ci
            chore
            revert
          subjectPattern: ^[a-z].*[^.]$
          subjectPatternError: |
            The description "{subject}" in "{title}" must start with a lowercase letter and must not end with a period.
```

#### `.github/workflows/vulncheck.yaml`

```yaml
# Weekly scan of the default branch, so new advisories surface without a PR.
name: Vulnerability Scan

on:
  schedule:
    - cron: "17 6 * * 1"
  workflow_dispatch:

permissions:
  contents: read

concurrency:
  group: vulncheck
  cancel-in-progress: false

env:
  GOTOOLCHAIN: local

jobs:
  scan:
    name: Scan Go Dependencies
    runs-on: ubuntu-latest
    timeout-minutes: 30
    steps:
      - name: Check Out Repository
        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - name: Set Up Pinned Tools
        uses: jdx/mise-action@924e7c586e33d7d4bae9c14e26c5d22e2beb6e78 # v5.3.0
        with:
          install_args: go
      - name: Run govulncheck
        run: go tool govulncheck ./...
```

#### `.github/dependabot.yaml`

```yaml
# Commit messages follow Conventional Commits.
version: 2

updates:
  # "/" covers .github/workflows; local composite actions are listed too.
  - package-ecosystem: github-actions
    directories:
      - /
      - /.github/actions/*
    schedule:
      interval: weekly
    # New releases wait 7 days before a PR; security updates are exempt.
    cooldown:
      default-days: 7
    commit-message:
      prefix: ci
      include: scope

  - package-ecosystem: gomod
    directory: /
    schedule:
      interval: weekly
    allow:
      - dependency-type: direct
    cooldown:
      default-days: 7
    commit-message:
      prefix: build
      include: scope

  # Versioned base-image tags in Dockerfiles; floating tags need no bumps.
  - package-ecosystem: docker
    directory: /
    schedule:
      interval: weekly
    cooldown:
      default-days: 7
    commit-message:
      prefix: build
      include: scope
```

#### `.github/actionlint.yaml`

```yaml
# Every ignore carries the reason it exists and when it can go.
paths:
  .github/workflows/**/*.yaml:
    ignore: []
```

## Step 4: Write the files

Write every file below for the chosen type: unmarked headings apply to both types, `(http-service)` and
`(cli-tool)` to one. Substitute `{{NAME}}`, `{{MODULE}}`, `{{ENV}}` and `{{GO_VERSION}}` everywhere; replace each
`TODO` text with the real description when the user gave one.

Resulting tree (http-service; the cli-tool has `cmd/` `root.go hello.go export_test.go hello_test.go`,
`internal/hello/` `runner.go module.go export_test.go runner_test.go`, and no servers or `internal/config`):

```text
.go-version  mise.toml  .golangci.yml  .envrc.example  Dockerfile  Makefile  make/  .github/  README.md
AGENTS.md  CLAUDE.md -> AGENTS.md  .editorconfig  .gitattributes  .gitignore  .dockerignore
go.mod  main.go
cmd/                root.go  serve.go  export_test.go  serve_test.go
internal/app/       app.go                   one kernel.App, a function per tier, and the probes
internal/config/    config.go  defaults.go  errors.go  module.go  config_test.go  configtest/configtest.go
internal/public/    the public server, its settings and its routes: module.go + tests
internal/private/   the private server, its settings and its routes: module.go + tests
internal/greeting/  domain example (no HTTP), with a readiness check
internal/hello/     service example: a handler the public server lists, consumes greeting through an interface
```

`greeting` and `hello` are a worked example of the tiers, a consumer-declared interface and a gomock test. Keep them
until the first real domain module replaces them, then delete both (and their lines in `internal/app/app.go`).

### Project files

#### `go.mod`

```text
module {{MODULE}}

go {{GO_VERSION}}
```

#### `mise.toml`

```toml
# Tools on the host, pinned here and in .go-version; `mise install` once. CI installs the same with mise-action.
[settings]
idiomatic_version_file_enable_tools = ["go"]
# Go comes from .go-version only, not from a toolchain or patch-level go line in go.mod or go.work.
idiomatic_version_file_disable_files = ["go:go.mod", "go:go.work"]

[tools]
golangci-lint = "2.15.0"
# Built with the Go from .go-version; a go.mod tool directive would pull x/tools into the module graph.
"go:golang.org/x/tools/go/analysis/passes/modernize/cmd/modernize" = "v0.53.0"
```

#### `.envrc.example`

```sh
# {{NAME}}: local dev environment. Copy to .envrc, then run `direnv allow` yourself.
# Every variable the service reads is listed here. Secrets stay outside the repo; this file only points at them.

# Inherit a parent directory's .envrc, if any.
source_up_if_exists

# Config keys bind to {{ENV}}_-prefixed env vars (dots -> underscores). A secret is a configvalue field: set it to a
# file: URI, such as file:///run/secrets/db, never to the secret itself.
export {{ENV}}_PUBLIC_PORT="8080"
export {{ENV}}_PRIVATE_PORT="8090"
export {{ENV}}_HEALTH_PORT="9090"
# Traces and metrics export only once an endpoint is set (here or through OTEL_EXPORTER_OTLP_ENDPOINT).
export {{ENV}}_TELEMETRY_ENDPOINT=""

# Tools come from mise (mise.toml and .go-version), not from here: never `use mise`.
```

The cli-tool's `.envrc.example` lists only `source_up_if_exists`, the mise note and, if wanted,
`OTEL_EXPORTER_OTLP_ENDPOINT`.

#### `Makefile`

```make
# {{NAME}}: run through direnv, e.g. `direnv exec . make test`. Toolchains run on the host, pinned by mise
# (mise.toml, .go-version); see make/common.mk.
UNIT_LANG := go
include make/common.mk
include make/service.mk

# lint and fix come from make/service.mk and run golangci-lint and modernize at the versions in mise.toml,
# which CI installs too.
.PHONY: generate vulncheck image

# Mocks come from mockgen, pinned by the tool directive in go.mod.
generate:
	$(GO_RUN) go generate ./...

# Needs the vulnerability database, so it runs with network.
vulncheck:
	GOTOOLCHAIN=local go tool govulncheck ./...

image:
	docker build --build-arg GO_VERSION="$(GO_VERSION)" \
		--build-arg VERSION="$$(git describe --tags --always --dirty)" \
		--build-arg REVISION="$$(git rev-parse HEAD)" \
		--build-arg TIME="$$(TZ=UTC git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ)" \
		-t {{NAME}} .
```

#### `Dockerfile`

```dockerfile
# syntax=docker/dockerfile:1
#
# Build from this directory: `make image`, or
#   docker build --build-arg GO_VERSION="$(cat .go-version)" -t {{NAME}} .

# No default: a forgotten build arg fails the build instead of silently using a stale version.
ARG GO_VERSION
# The build image: official, on the floating tag .go-version names.
FROM golang:${GO_VERSION} AS build
WORKDIR /src
COPY go.mod go.sum ./
# The only step with network. The modules land in this layer, not a cache mount, so the offline build below still
# finds them when BuildKit has pruned its cache but kept the layer.
RUN go mod download
COPY . .
# The build has no .git, so the version comes in as build args; empty ones fall back to what cli can work out.
ARG VERSION
ARG REVISION
ARG TIME
RUN --network=none \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOPROXY=off GOFLAGS=-mod=readonly \
    go build -trimpath -ldflags "-s -w \
      -X 'go.saifmahmud.name/pkg/cli.Version=${VERSION}' \
      -X 'go.saifmahmud.name/pkg/cli.Revision=${REVISION}' \
      -X 'go.saifmahmud.name/pkg/cli.Time=${TIME}'" \
    -o /out/app .

# Shipped base: distroless static on a floating tag, so each rebuild picks up base fixes. Multi-arch, so it runs on
# arm64 laptops and amd64 nodes; non-root by default.
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/app /app
USER nonroot:nonroot
# Public server, private server, health probes.
EXPOSE 8080 8090 9090
ENTRYPOINT ["/app"]
CMD ["serve"]
```

For a cli-tool, drop the `EXPOSE` line, the comment above it and the `CMD`, so the image runs the tool's root
command.

#### `README.md` (http-service)

````markdown
# {{NAME}}

TODO: what {{NAME}} does, in one or two sentences.

## Run

```sh
{{NAME}} serve              # public :8080, private :8090, health :9090
{{NAME}} --help             # commands and the --debug, --quiet, --format and --config flags
{{NAME}} version
```

Configuration comes from built-in defaults, then a config file (`--config <file>`, else the first of
`.{{NAME}}.<ext>` in the working directory, `~/.config/{{NAME}}/config.<ext>`, `~/.{{NAME}}/config.<ext>`,
`/etc/{{NAME}}/config.<ext>`), then `{{ENV}}_*` environment variables: `public.port` is `{{ENV}}_PUBLIC_PORT`.
`.envrc.example` lists them.

## Deploy

Point the orchestrator's probes at the health port: liveness at `/healthz`, readiness at `/readyz`. Readiness
answers 200 once the public and private servers serve and the app's checks pass, and 503 from the moment they start
draining. On SIGTERM the servers keep accepting for a 5s drain delay while readiness fails, so the orchestrator stops
routing to the pod first, then drain for up to `shutdown_timeout` (10s by default). Keep the drain delay plus
`shutdown_timeout` under the orchestrator's grace period (Kubernetes' default is 30s); no preStop sleep is needed.

## Develop

Toolchains run on the host, pinned by mise: run `mise install` once, then make through direnv
(`direnv exec . make <target>`).

| Target | Does |
|--------|------|
| make install / make tidy | Fetches modules (with make vulncheck, the only steps with network) |
| make generate | Regenerates mocks |
| make fix / make lint | fix runs modernize -fix, then golangci-lint run --fix; lint is the no-fix run |
| make test / make test-short | All tests / without integration tests |
| make build | Compiles everything |
| make vulncheck | govulncheck |
| make image | Builds the container image |
````

#### `README.md` (cli-tool)

````markdown
# {{NAME}}

TODO: what {{NAME}} does, in one or two sentences.

## Run

```sh
{{NAME}} hello [name]       # prints a greeting
{{NAME}} --help             # commands and the --debug, --quiet and --format flags
{{NAME}} version
```

Traces export once `OTEL_EXPORTER_OTLP_ENDPOINT` is set.

## Develop

Toolchains run on the host, pinned by mise: run `mise install` once, then make through direnv
(`direnv exec . make <target>`).

| Target | Does |
|--------|------|
| make install / make tidy | Fetches modules (with make vulncheck, the only steps with network) |
| make generate | Regenerates mocks |
| make fix / make lint | fix runs modernize -fix, then golangci-lint run --fix; lint is the no-fix run |
| make test / make test-short | All tests / without integration tests |
| make build | Compiles everything |
| make vulncheck | govulncheck |
| make image | Builds the container image |
````

#### `.golangci.yml`

```yaml
# golangci-lint v2. Based on go.saifmahmud.name/pkg's config (itself from maratori's golden config), with the
# service's bans. Run through `make lint` / `make fix`; formatting comes from `--fix`, never by hand.
version: "2"

issues:
  max-same-issues: 50

formatters:
  enable:
    - gofumpt
    - goimports
    - golines
  settings:
    goimports:
      # This module's own path: shared modules sort as third-party.
      local-prefixes:
        - {{MODULE}}
    golines:
      max-len: 120

linters:
  enable:
    - asasalint
    - asciicheck
    - bidichk
    - bodyclose
    - canonicalheader
    - copyloopvar
    - cyclop
    - depguard
    - dupl
    - durationcheck
    - errcheck
    - errname
    - errorlint
    - exhaustive
    - exptostd
    - fatcontext
    - forbidigo
    - funcorder
    - funlen
    - gocheckcompilerdirectives
    - gochecknoinits
    - gochecksumtype
    - gocognit
    - goconst
    - gocritic
    - gocyclo
    - godot
    - gomoddirectives
    - goprintffuncname
    - gosec
    - govet
    - iface
    - ineffassign
    - intrange
    - loggercheck
    - makezero
    - mirror
    - modernize
    - musttag
    - nakedret
    - nestif
    - nilerr
    - nilnesserr
    - nilnil
    - noctx
    - nolintlint
    - nonamedreturns
    - nosprintfhostport
    - perfsprint
    - predeclared
    - reassign
    - recvcheck
    - revive
    - rowserrcheck
    - sloglint
    - spancheck
    - sqlclosecheck
    - staticcheck
    - testableexamples
    - testifylint
    - testpackage
    - tparallel
    - unconvert
    - unparam
    - unused
    - usestdlibvars
    - usetesting
    - wastedassign
    - whitespace
    - wsl_v5

  settings:
    cyclop:
      max-complexity: 30
      package-average: 15.0

    depguard:
      rules:
        non-test files:
          files:
            - "!$test"
          deny:
            - pkg: math/rand$
              desc: Use math/rand/v2 instead.
        all files:
          files:
            - "$all"
          deny:
            - pkg: log$
              desc: Use the injected *slog.Logger.
            - pkg: github.com/labstack/echo/v4
              desc: Use github.com/labstack/echo/v5.
            - pkg: github.com/golang/mock
              desc: Use go.uber.org/mock.

    errcheck:
      check-type-assertions: true

    exhaustive:
      check:
        - switch
        - mapliteral

    forbidigo:
      # Resolve identifiers through type information, so methods match as <pkg>.<Type>.<Method> and import aliases
      # can't dodge a ban. Every "use X, not Y" convention whose Y is a symbol belongs here.
      analyze-types: true
      forbid:
        - pattern: ^testing\.(T|B|F|TB)\.(Fatal|Fatalf|Error|Errorf|Fail|FailNow)$
          pkg: ^testing$
          msg: Report failures through testify (require.* to stop, assert.* to continue).
        - pattern: ^errors\.As$
          pkg: ^errors$
          msg: Use errors.AsType[T] instead.
        - pattern: ^fx\.Shutdowner$
          pkg: ^go\.uber\.org/fx$
          msg: Return from a kernelrun runner instead; kernelrun.Run never listens for a shutdown request.
        - pattern: ^os\.Exit$
          pkg: ^os$
          msg: Return cli.Exit(code, err) from the command; os.Exit skips deferred cleanup and fx's stop hooks.
        - pattern: ^os\.(Getenv|LookupEnv|Environ)$
          pkg: ^os$
          msg: Operator settings come through Config, loaded by configloader.
        - pattern: ^http\.(ListenAndServe|ListenAndServeTLS|Serve|ServeTLS)$
          pkg: ^net/http$
          msg: Declare servers with httprouter.ProvideServer and run them with a command's httpserver.ProvideRunner.
        - pattern: ^echo\.Echo\.(Start|StartTLS)$
          pkg: ^github\.com/labstack/echo/v5$
          msg: Declare the server with httprouter.ProvideServer; httpserver owns the listener.
        - pattern: ^otel\.(Tracer|Meter|GetTracerProvider|GetMeterProvider|GetTextMapPropagator)$
          pkg: ^go\.opentelemetry\.io/otel$
          msg: Take the trace.TracerProvider or propagation.TextMapPropagator by injection.
        - pattern: ^otel\.(SetTracerProvider|SetMeterProvider|SetTextMapPropagator)$
          pkg: ^go\.opentelemetry\.io/otel$
          msg: List telemetry.InstallGlobals instead.

    funcorder:
      struct-method: false

    funlen:
      lines: 100
      statements: 50

    gochecksumtype:
      default-signifies-exhaustive: false

    gocognit:
      min-complexity: 20

    gocritic:
      settings:
        captLocal:
          paramsOnly: false
        underef:
          skipRecvDeref: false

    govet:
      enable-all: true
      disable:
        - fieldalignment
      settings:
        shadow:
          strict: true

    nakedret:
      max-func-lines: 0

    nolintlint:
      allow-no-explanation: [funlen, gocognit, golines]
      require-explanation: true
      require-specific: true

    perfsprint:
      strconcat: false

    reassign:
      patterns:
        - ".*"

    sloglint:
      attr-only: true
      no-global: all
      context: scope

    staticcheck:
      checks:
        - all
        - -ST1000
        - -ST1016
        - -QF1008

    usetesting:
      os-temp-dir: true
      context-background: true
      context-todo: true

    wsl_v5:
      cuddle-max-statements: 0
      enable:
        - after-block

  exclusions:
    warn-unused: true
    presets:
      - std-error-handling
      - common-false-positives
    rules:
      # A defer stays directly under the statement that acquired what it releases.
      - text: "too many statements above defer"
        linters: [wsl_v5]
      - path: '_test\.go'
        linters:
          - bodyclose
          - dupl
          - errcheck
          - funlen
          - goconst
          - gosec
          - noctx
```

### Entry point and commands

#### `main.go`

```go
// Command {{NAME}} TODO: one-line description.
package main

import (
	"go.saifmahmud.name/pkg/cli"

	"{{MODULE}}/cmd"
)

func main() {
	cli.Main(cmd.Root)
}
```

#### `cmd/root.go` (http-service)

```go
// Package cmd wires the command tree. Commands only pick the runners their app runs; behaviour lives in internal/.
package cmd

import (
	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/cli"

	"{{MODULE}}/internal/app"
)

// Root returns the program's command tree.
func Root() *cobra.Command {
	k := app.New()

	root := k.RootCommand(app.Name, "TODO: one-line description")
	root.AddCommand(
		cli.NewVersionCommand(),
		newServeCommand(k),
	)

	return root
}
```

#### `cmd/serve.go` (http-service)

```go
package cmd

import (
	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httphealth"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/kernel"

	"{{MODULE}}/internal/private"
	"{{MODULE}}/internal/public"
)

func newServeCommand(k kernel.App) *cobra.Command {
	return k.Command("serve", "Serve the public and private servers and the health probes", serveRunners())
}

// serveRunners opts serve in to running the public and private servers, and the health server whose readiness
// follows them. The graph and drain tests run the same set.
func serveRunners() fx.Option {
	return fx.Options(
		httpserver.ProvideRunner(public.Name),
		httpserver.ProvideRunner(private.Name),
		httphealth.ProvideRunner(),
	)
}
```

#### `cmd/export_test.go` (http-service)

```go
package cmd

var ServeRunners = serveRunners
```

`fx.ValidateApp` resolves the graph without running constructors, so `TestServeGraph` catches a missing provider that
would otherwise only show as a crash-loop at boot. `TestServeDrains` runs the same graph on free ports and checks the
shutdown the orchestrator relies on: readiness fails while the public listener still accepts, then the run returns
cleanly. Both must list exactly the runners `serve` lists, which is why they read `serveRunners`. Give every new
runner-bearing command the graph test, reading its runners the same way, as the cli-tool's `TestHelloGraph` does.

#### `cmd/serve_test.go` (http-service)

```go
package cmd_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httphealth"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/log"

	"{{MODULE}}/cmd"
	"{{MODULE}}/internal/app"
	"{{MODULE}}/internal/config/configtest"
	"{{MODULE}}/internal/public"
)

// TestServeGraph resolves serve's whole graph without running it, so a missing provider fails here rather than as a
// crash at boot.
func TestServeGraph(t *testing.T) {
	err := fx.ValidateApp(
		log.Module,
		app.Config(""),
		app.Modules(),
		cmd.ServeRunners(),
		fx.Invoke(fx.Annotate(func([]kernelrun.Runner) {}, fx.ParamTags(kernelrun.RunnerGroup))),
	)
	require.NoError(t, err)
}

// served is what TestServeDrains reads from serve's graph once it's built.
type served struct {
	public *httpserver.Server
	probes *httphealth.Handler
}

// TestServeDrains runs serve's graph on free ports, isolated from the caller's config, stops it, and checks that
// readiness fails while the public listener still accepts, then that the run returns cleanly. It waits out the drain
// delay.
func TestServeDrains(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the drain delay")
	}

	configtest.LeakDeveloperEnv(t)
	file := configtest.Isolate(t)

	for _, listener := range []string{"PUBLIC", "PRIVATE", "HEALTH"} {
		t.Setenv("{{ENV}}_"+listener+"_HOST", "127.0.0.1")
		t.Setenv("{{ENV}}_"+listener+"_PORT", "0")
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	built := make(chan served, 1)
	done := make(chan error, 1)

	go func() {
		done <- kernelrun.Run(ctx, kernelrun.Options{},
			log.Module,
			app.Config(file),
			app.Modules(),
			cmd.ServeRunners(),
			fx.Invoke(fx.Annotate(
				func(s *httpserver.Server, h *httphealth.Handler) { built <- served{public: s, probes: h} },
				fx.ParamTags(httpserver.NameTag(public.Name)),
			)),
		)
	}()

	var s served

	select {
	case s = <-built:
	case err := <-done:
		require.NoError(t, err)
		require.FailNow(t, "serve returned before building its servers")
	}

	require.Eventually(t, func() bool {
		return readiness(t, s.probes).Code == http.StatusOK
	}, 10*time.Second, 20*time.Millisecond, "readiness never answered 200")

	cancel()

	var rec *httptest.ResponseRecorder

	// Every server starts draining at once, but each reports it on its own, so wait for the public one.
	require.Eventually(t, func() bool {
		rec = readiness(t, s.probes)

		return rec.Code == http.StatusServiceUnavailable &&
			strings.Contains(rec.Body.String(), "httpserver:"+public.Name)
	}, public.DrainDelay, 20*time.Millisecond, "readiness never answered 503 for the public server")

	// A new connection: the listener still accepts through the drain delay, and the router answers.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"http://"+s.public.Addr().String()+"/missing",
		nil,
	)
	require.NoError(t, err)

	res, err := client.Do(req)
	require.NoError(t, err)

	defer res.Body.Close()

	assert.Equal(t, http.StatusNotFound, res.StatusCode)
	assert.Equal(t, "application/problem+json", res.Header.Get("Content-Type"))

	require.NoError(t, <-done)
}

// readiness measures readiness through the probes' handler, which shares the health server's Checker.
func readiness(t *testing.T, probes http.Handler) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	probes.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil))

	return rec
}
```

#### `cmd/root.go` (cli-tool)

```go
// Package cmd wires the command tree. Commands only pick the runners their app runs; behaviour lives in internal/.
package cmd

import (
	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/cli"

	"{{MODULE}}/internal/app"
)

// Root returns the program's command tree.
func Root() *cobra.Command {
	k := app.New()

	root := k.RootCommand(app.Name, "TODO: one-line description")
	root.AddCommand(
		cli.NewVersionCommand(),
		newHelloCommand(k),
	)

	return root
}
```

A command with arguments or flags of its own calls `k.Run` from `RunE`; one without uses `k.Command(use, short,
runners...)`, as `serve` does.

#### `cmd/hello.go` (cli-tool)

```go
package cmd

import (
	"github.com/spf13/cobra"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernel"

	"{{MODULE}}/internal/hello"
)

func newHelloCommand(k kernel.App) *cobra.Command {
	return &cobra.Command{
		Use:   "hello [name]",
		Short: "Print a greeting",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := hello.Request{Out: cmd.OutOrStdout()}

			if len(args) == 1 {
				req.Name = args[0]
			}

			return k.Run(cmd, helloRunners(req))
		},
	}
}

// helloRunners opts hello in to printing the greeting for a request. The graph test runs the same set.
func helloRunners(req hello.Request) fx.Option {
	return fx.Options(
		hello.WithRequest(req),
		hello.ProvideRunner(),
	)
}
```

#### `cmd/export_test.go` (cli-tool)

```go
package cmd

var HelloRunners = helloRunners
```

#### `cmd/hello_test.go` (cli-tool)

```go
package cmd_test

import (
	"io"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/log"

	"{{MODULE}}/cmd"
	"{{MODULE}}/internal/app"
	"{{MODULE}}/internal/hello"
)

// TestHelloGraph resolves hello's whole graph without running it, so a missing provider fails here rather than when
// an operator runs the command.
func TestHelloGraph(t *testing.T) {
	err := fx.ValidateApp(
		log.Module,
		app.Modules(),
		cmd.HelloRunners(hello.Request{Out: io.Discard}),
		fx.Invoke(fx.Annotate(func([]kernelrun.Runner) {}, fx.ParamTags(kernelrun.RunnerGroup))),
	)
	require.NoError(t, err)
}
```

### The graph

#### `internal/app/app.go` (http-service)

```go
// Package app assembles the program's fx graph. Every command builds its app from New, so they all share one graph
// and differ only in the runners they opt in to.
package app

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cli"
	"go.saifmahmud.name/pkg/http/httphealth"
	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpvalidation"
	"go.saifmahmud.name/pkg/kernel"
	"go.saifmahmud.name/pkg/log"
	"go.saifmahmud.name/pkg/telemetry"
	"go.saifmahmud.name/pkg/telemetry/metric"
	"go.saifmahmud.name/pkg/telemetry/trace"

	"{{MODULE}}/internal/config"
	"{{MODULE}}/internal/greeting"
	"{{MODULE}}/internal/hello"
	"{{MODULE}}/internal/private"
	"{{MODULE}}/internal/public"
)

// Name is the program's name: its root command, its config file and env prefix, and its telemetry service name.
const Name = "{{NAME}}"

// New returns the program's kernel. Its Command and Run are the one way every command runs an app.
func New() kernel.App {
	return kernel.New(kernel.Options{
		Format: log.FormatJSON,
		Config: Config,
		Shared: Modules(),
	})
}

// Config loads the operator config, given --config's path, empty for the search.
func Config(path string) fx.Option {
	return config.Provide(Name, path)
}

// Modules returns the graph every command shares: its three tiers.
func Modules() fx.Option {
	return fx.Options(
		InfrastructureModules(),
		DomainModules(),
		ServiceModules(),
	)
}

// InfrastructureModules returns the tier the others build on: telemetry, logging, the HTTP stack and the probes.
func InfrastructureModules() fx.Option {
	version := cli.ReadBuildInfo().Version

	return fx.Options(
		telemetry.Module,
		trace.Module,
		metric.Module,
		telemetry.WithServiceName(Name),
		telemetry.WithServiceVersion(version),
		log.WithMiddleware(telemetry.LogMiddleware{}),
		httpserver.Module,
		httprouter.Module,
		httpnegotiation.Module,
		httpvalidation.Module,
		httphealth.Module,
		httphealth.WithComponentName(Name),
		httphealth.WithComponentVersion(version),
	)
}

// DomainModules returns the domain tier, which knows nothing about HTTP, with the readiness checks on its
// dependencies.
func DomainModules() fx.Option {
	return fx.Options(
		greeting.Module,
		// An example readiness check: replace it with a real dependency's ping, such as a database client's.
		httphealth.ProvideCheck("greeting", func(s *greeting.Service) httphealth.CheckFunc { return s.Ready }),
	)
}

// ServiceModules returns the service tier: the servers, each listing the handlers it serves, and the handlers'
// bindings.
func ServiceModules() fx.Option {
	return fx.Options(
		public.Module,
		private.Module,
		hello.Module,
	)
}
```

#### `internal/app/app.go` (cli-tool)

```go
// Package app assembles the program's fx graph. Every command builds its app from New, so they all share one graph
// and differ only in the runners they opt in to.
package app

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cli"
	"go.saifmahmud.name/pkg/kernel"
	"go.saifmahmud.name/pkg/log"
	"go.saifmahmud.name/pkg/log/charm"
	"go.saifmahmud.name/pkg/telemetry"
	"go.saifmahmud.name/pkg/telemetry/trace"

	"{{MODULE}}/internal/greeting"
	"{{MODULE}}/internal/hello"
)

// Name is the program's name: its root command and its telemetry service name.
const Name = "{{NAME}}"

// New returns the program's kernel. Its Command and Run are the one way every command runs an app.
func New() kernel.App {
	return kernel.New(kernel.Options{
		Format:      log.FormatText,
		TextHandler: charm.New,
		Shared:      Modules(),
	})
}

// Modules returns the graph every command shares: its three tiers.
func Modules() fx.Option {
	return fx.Options(
		InfrastructureModules(),
		DomainModules(),
		ServiceModules(),
	)
}

// InfrastructureModules returns the tier the others build on: telemetry and logging. Telemetry stays off until the
// operator sets OTEL_EXPORTER_OTLP_ENDPOINT.
func InfrastructureModules() fx.Option {
	return fx.Options(
		telemetry.Module,
		trace.Module,
		telemetry.WithServiceName(Name),
		telemetry.WithServiceVersion(cli.ReadBuildInfo().Version),
		log.WithMiddleware(telemetry.LogMiddleware{}),
	)
}

// DomainModules returns the domain tier, which knows nothing about how it's invoked.
func DomainModules() fx.Option {
	return fx.Options(
		greeting.Module,
	)
}

// ServiceModules returns the service tier: the runners' bindings.
func ServiceModules() fx.Option {
	return fx.Options(
		hello.Module,
	)
}
```

### Operator config (http-service)

`Config` embeds `fx.Out`, so each section reaches its module as that module's own `Config` type with no adapter
functions. Only operator-tunable values go here. Developer wiring is code: the service name, version and text handler
are typed values supplied with a `WithX` helper, as `internal/app` does, and a server's settings (its drain delay,
timeouts, body limit, CORS methods and CSRF) are the Settings in the Spec its package's `ProvideServer` constructor
returns, so none of them is a config key. Defaults are a `Config` value, so they can't name a key that doesn't
exist; env names bind automatically for every leaf (`{{ENV}}_PUBLIC_PORT`). A value an operator may give as a file,
such as a secret, is a `config/configvalue` field: its text is a literal or a `file:` URI, such as
`{{ENV}}_DB_PASSWORD=file:///run/secrets/db`, and the module that uses it opens the file and keeps it current as it
rotates.

No `validate:"required"` on anything a mode might leave dormant: put presence and cross-field rules in a
`Validate() error` returning exported sentinels. configvalidator calls only the outermost `Validate` in each branch,
so `Config.Validate` owns the whole tree: it runs each section's own checks through `configvalidator.ValidateField`,
and a section added to `Config` must be listed there too.

#### `internal/config/config.go` (http-service)

```go
// Package config holds the operator config: every value an operator can change through the config file or the
// environment, and nothing else.
package config

import (
	"errors"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httphealth"
	"go.saifmahmud.name/pkg/telemetry"

	"{{MODULE}}/internal/private"
	"{{MODULE}}/internal/public"
)

// Config is the program's operator config. It embeds fx.Out, so each section reaches its module as that module's own
// Config type.
type Config struct {
	fx.Out

	Public    public.Config     `mapstructure:"public"`
	Private   private.Config    `mapstructure:"private"`
	Health    httphealth.Config `mapstructure:"health"`
	Telemetry telemetry.Config  `mapstructure:"telemetry"`
}

// Validate owns the whole tree's checks: configvalidator calls only the outermost Validate in each branch, so this one
// runs every section's own through ValidateField, and a section added to Config must be listed here too. It also
// returns ErrSharedPort under the later key when two listeners share a port; port 0 picks a free one and never clashes.
func (c Config) Validate() error {
	errs := []error{
		configvalidator.ValidateField(&c, &c.Public),
		configvalidator.ValidateField(&c, &c.Private),
		configvalidator.ValidateField(&c, &c.Health),
		configvalidator.ValidateField(&c, &c.Telemetry),
	}

	seen := map[int]bool{}

	for _, l := range []struct {
		key  string
		port int
	}{
		{"public.port", c.Public.Port},
		{"private.port", c.Private.Port},
		{"health.port", c.Health.Port},
	} {
		if l.port == 0 {
			continue
		}

		if seen[l.port] {
			errs = append(errs, &configvalidator.Error{Key: l.key, Err: ErrSharedPort})
		}

		seen[l.port] = true
	}

	return errors.Join(errs...)
}
```

#### `internal/config/errors.go` (http-service)

```go
package config

import "errors"

// ErrSharedPort is a listener whose port another listener already uses.
var ErrSharedPort = errors.New("port shared with another listener")
```

#### `internal/config/defaults.go` (http-service)

```go
package config

import (
	"go.saifmahmud.name/pkg/http/httphealth"
	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"

	"{{MODULE}}/internal/private"
	"{{MODULE}}/internal/public"
)

// DefaultHealthPort is the health server's port: the orchestrator's probes.
const DefaultHealthPort = 9090

// defaults returns the values an operator inherits when they set nothing.
func defaults() Config {
	return Config{
		Public:  public.Config{Config: httprouter.Config{Port: public.DefaultPort, PublicEndpoint: true}},
		Private: private.Config{Config: httprouter.Config{Port: private.DefaultPort}},
		Health:  httphealth.Config{Config: httpserver.Config{Port: DefaultHealthPort}},
	}
}
```

#### `internal/config/module.go` (http-service)

```go
package config

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configloader"
)

// Provide loads and validates Config from the defaults, the config file at path (empty searches for one) and the
// environment, whose names take name as their prefix.
func Provide(name, path string) fx.Option {
	return configloader.Provide(configloader.Options[Config]{
		Name:     name,
		Filename: path,
		Defaults: defaults(),
	})
}
```

#### `internal/config/configtest/configtest.go` (http-service)

Tests that load the config or build the app's graph run under `direnv exec . make test`, so the developer's `.envrc`
is in their environment. `Isolate` keeps out what the config and telemetry read from it: every `{{ENV}}_` and
`OTEL_` variable, unset and restored once the test ends. It also returns an empty config file for the test to load
with `config.Provide` or `app.Config`: given a file, configloader reads only that one, so no config file in the
working directory, under `$HOME` or under `/etc/{{NAME}}/` is read. A test that searches with an empty path instead
would still read those. `LeakDeveloperEnv` sets variables a developer might export, so each test proves `Isolate`
keeps them out.

```go
// Package configtest isolates tests from the operator config and telemetry settings the caller's environment holds.
package configtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// EnvPrefix starts the name of every environment variable the config reads.
const EnvPrefix = "{{ENV}}_"

// otelPrefix starts the name of every OpenTelemetry variable telemetry reads.
const otelPrefix = "OTEL_"

// Isolate unsets every EnvPrefix and OTEL_ variable, restoring them once the test ends, and returns the path of an
// empty config file, the only file the config reads when the test passes it to config.Provide or app.Config. Set the
// variables the test needs after calling it.
func Isolate(t *testing.T) string {
	t.Helper()

	for _, kv := range os.Environ() { //nolint:forbidigo // Reads the caller's environment only to keep it out.
		k, _, _ := strings.Cut(kv, "=")

		if !strings.HasPrefix(k, EnvPrefix) && !strings.HasPrefix(k, otelPrefix) {
			continue
		}

		t.Setenv(k, "")
		require.NoError(t, os.Unsetenv(k))
	}

	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, nil, 0o600))

	return path
}

// LeakDeveloperEnv sets variables a developer's .envrc might export, as direnv exec passes them on, for tests showing
// that Isolate keeps them out. Call it before Isolate.
func LeakDeveloperEnv(t *testing.T) {
	t.Helper()

	t.Setenv(EnvPrefix+"PRIVATE_PORT", "8091")
	t.Setenv(EnvPrefix+"PUBLIC_CORS_ALLOW_ORIGINS", "http://localhost:3000")
	t.Setenv("OTEL_TRACES_EXPORTER", "bogus")
}
```

#### `internal/config/config_test.go` (http-service)

```go
package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httphealth"
	"go.saifmahmud.name/pkg/http/httprouter"

	"{{MODULE}}/internal/config"
	"{{MODULE}}/internal/config/configtest"
	"{{MODULE}}/internal/private"
	"{{MODULE}}/internal/public"
)

func TestProvideDefaultsAndEnv(t *testing.T) {
	configtest.LeakDeveloperEnv(t)
	file := configtest.Isolate(t)
	t.Setenv("{{ENV}}_PUBLIC_PORT", "18080")

	var (
		publicCfg  public.Config
		privateCfg private.Config
		healthCfg  httphealth.Config
	)

	fxtest.New(t,
		config.Provide("{{NAME}}", file),
		fx.Populate(&publicCfg, &privateCfg, &healthCfg),
	).RequireStart().RequireStop()

	assert.Equal(t, 18080, publicCfg.Port)
	assert.Equal(t, private.DefaultPort, privateCfg.Port)
	assert.Equal(t, config.DefaultHealthPort, healthCfg.Port)
	assert.Empty(t, publicCfg.CORS.AllowOrigins)
	assert.True(t, publicCfg.PublicEndpoint, "the public server starts its own traces")
	assert.False(t, privateCfg.PublicEndpoint, "the private server continues its callers' traces")
}

func TestProvideRejects(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    error
		wantKey string
	}{
		{
			name:    "public and private share a port",
			env:     map[string]string{"{{ENV}}_PRIVATE_PORT": "8080"},
			want:    config.ErrSharedPort,
			wantKey: "private.port",
		},
		{
			name:    "private and health share a port",
			env:     map[string]string{"{{ENV}}_HEALTH_PORT": "8090"},
			want:    config.ErrSharedPort,
			wantKey: "health.port",
		},
		{
			// A section's own check still runs through the root's Validate.
			name:    "cors without origins",
			env:     map[string]string{"{{ENV}}_PUBLIC_CORS_ENABLED": "true"},
			want:    httprouter.ErrCORSNoOrigins,
			wantKey: "public.cors.allow_origins",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configtest.LeakDeveloperEnv(t)
			file := configtest.Isolate(t)

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			err := fx.New(
				fx.NopLogger,
				config.Provide("{{NAME}}", file),
				fx.Invoke(func(public.Config) {}),
			).Err()
			require.ErrorIs(t, err, tt.want)
			assert.ErrorContains(t, err, tt.wantKey+": "+tt.want.Error())
		})
	}
}
```

### The servers (http-service)

Each server lives in a package of its own, as the modules' READMEs show a module that serves HTTP owning its server:
the package holds the server's name, its `Config` (its own section of `internal/config.Config`), its default port,
its drain delay, its `httprouter.ProvideServer` call listing every handler it serves, and its tests. The call's
constructor returns the server's `httprouter.Spec`: the operator's `Config` beside the developer's `Settings`, where
each API server sets its drain delay; the health server, which drains last, needs none. httpserver instruments every
server from the app's telemetry, so a server package wires no tracing of its own. Public and private traffic are
separate listeners, not path rules. The scaffold's two are `internal/public` (server
`public`, port 8080) and `internal/private` (server `private`, port 8090); rename either to what it serves, such as
`internal/admin`, keeping its server name, config key and env names in step, and never name one `internal/internal`.

A handler package exports a constructor returning an `httprouter.Handler`; the server package that serves it lists
it in its `ProvideServer` call. Every error, unknown paths included, becomes an RFC 9457 `application/problem+json`
response; handlers return `echo.NewHTTPError(...)`/`echo.Err*` for standard statuses and `*echo.ProblemError`
(`Type: "urn:{{NAME}}:<slug>"`) for their own. Handlers bind with `c.Bind`, validate with `c.Validate` and answer
with `httpnegotiation.Respond`, through the modules `internal/app` lists.

#### `internal/public/module.go` (http-service)

```go
// Package public declares the public server, the routed API, with every handler it serves. Commands opt in to running
// it with httpserver.ProvideRunner(Name).
package public

import (
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"

	"{{MODULE}}/internal/hello"
)

const (
	// Name is the public server's name.
	Name = "public"

	// DefaultPort is the public server's port.
	DefaultPort = 8080

	// DrainDelay is how long the public server keeps accepting once told to stop, while readiness fails, so the
	// orchestrator stops routing to it before it drains. With httpserver's default 10s shutdown timeout it stays
	// under Kubernetes' 30s grace period.
	DrainDelay = 5 * time.Second
)

// Config is the public server's operator config: its router's settings, its listener's among them. A type of its
// own, so it reaches this package through internal/config's fx.Out apart from the private server's.
type Config struct {
	httprouter.Config `mapstructure:",squash"`
}

// Module declares the public server, built only in the commands that run or inject it, from the operator's Config
// and its developer Settings.
var Module = fx.Module("public",
	httprouter.ProvideServer(Name,
		func(c Config) httprouter.Spec {
			return httprouter.Spec{
				Config:   c.Config,
				Settings: httprouter.Settings{Settings: httpserver.Settings{DrainDelay: DrainDelay}},
			}
		},
		hello.NewHandler,
	),
)
```

#### `internal/public/config_test.go` (http-service)

```go
package public_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httprouter"

	"{{MODULE}}/internal/public"
)

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		config  public.Config
		want    error
		wantKey string
	}{
		{
			name:   "default port",
			config: public.Config{Config: httprouter.Config{Port: public.DefaultPort}},
		},
		{
			name:   "free port",
			config: public.Config{},
		},
		{
			name:    "cors without origins",
			config:  public.Config{Config: httprouter.Config{CORS: httprouter.CORSConfig{Enabled: true}}},
			want:    httprouter.ErrCORSNoOrigins,
			wantKey: "cors.allow_origins",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := configvalidator.Validate(&tt.config)

			if tt.want == nil {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, tt.want)
			assert.ErrorContains(t, err, tt.wantKey+": ")
		})
	}
}
```

#### `internal/public/module_test.go` (http-service)

```go
package public_test

import (
	"context"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpserver"

	"{{MODULE}}/internal/app"
	"{{MODULE}}/internal/config/configtest"
	"{{MODULE}}/internal/public"
)

// TestServerAnswersProblems serves the public server from the app's graph, isolated from the caller's telemetry
// settings, and checks that an unknown path gets a problem-details 404. Stopping it waits out the drain delay.
func TestServerAnswersProblems(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the drain delay")
	}

	configtest.LeakDeveloperEnv(t)
	configtest.Isolate(t)

	var srv *httpserver.Server

	fxApp := fxtest.New(
		t,
		app.Modules(),
		fx.Supply(
			slog.New(slog.DiscardHandler),
			public.Config{Host: "127.0.0.1"},
		),
		fx.Invoke(
			fx.Annotate(func(s *httpserver.Server) { srv = s }, fx.ParamTags(httpserver.NameTag(public.Name))),
		),
	)

	fxApp.RequireStart()
	defer fxApp.RequireStop()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	require.NoError(t, srv.Listen(ctx))

	done := make(chan error, 1)

	go func() { done <- srv.Serve(ctx) }()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.Addr().String()+"/missing", nil)
	require.NoError(t, err)

	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)

	defer res.Body.Close()

	assert.Equal(t, http.StatusNotFound, res.StatusCode)
	assert.Equal(t, "application/problem+json", res.Header.Get("Content-Type"))

	cancel()
	require.NoError(t, <-done)
}
```

#### `internal/private/module.go` (http-service)

```go
// Package private declares the private server, reachable only from inside the network, with every handler it serves.
// It serves none yet: list a handler constructor in its ProvideServer call to add one. Commands opt in to running it
// with httpserver.ProvideRunner(Name).
package private

import (
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
)

const (
	// Name is the private server's name.
	Name = "private"

	// DefaultPort is the private server's port.
	DefaultPort = 8090

	// DrainDelay is how long the private server keeps accepting once told to stop, while readiness fails, so the
	// orchestrator stops routing to it before it drains. With httpserver's default 10s shutdown timeout it stays
	// under Kubernetes' 30s grace period.
	DrainDelay = 5 * time.Second
)

// Config is the private server's operator config: its router's settings, its listener's among them. A type of its
// own, so it reaches this package through internal/config's fx.Out apart from the public server's.
type Config struct {
	httprouter.Config `mapstructure:",squash"`
}

// Module declares the private server, built only in the commands that run or inject it, from the operator's Config
// and its developer Settings.
var Module = fx.Module("private",
	httprouter.ProvideServer(Name,
		func(c Config) httprouter.Spec {
			return httprouter.Spec{
				Config:   c.Config,
				Settings: httprouter.Settings{Settings: httpserver.Settings{DrainDelay: DrainDelay}},
			}
		},
	),
)
```

#### `internal/private/module_test.go` (http-service)

```go
package private_test

import (
	"context"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpserver"

	"{{MODULE}}/internal/app"
	"{{MODULE}}/internal/config/configtest"
	"{{MODULE}}/internal/private"
)

// TestServerAnswersProblems serves the private server from the app's graph, isolated from the caller's telemetry
// settings, and checks that an unknown path gets a problem-details 404. Stopping it waits out the drain delay.
func TestServerAnswersProblems(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the drain delay")
	}

	configtest.LeakDeveloperEnv(t)
	configtest.Isolate(t)

	var srv *httpserver.Server

	fxApp := fxtest.New(
		t,
		app.Modules(),
		fx.Supply(
			slog.New(slog.DiscardHandler),
			private.Config{Host: "127.0.0.1"},
		),
		fx.Invoke(
			fx.Annotate(func(s *httpserver.Server) { srv = s }, fx.ParamTags(httpserver.NameTag(private.Name))),
		),
	)

	fxApp.RequireStart()
	defer fxApp.RequireStop()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	require.NoError(t, srv.Listen(ctx))

	done := make(chan error, 1)

	go func() { done <- srv.Serve(ctx) }()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.Addr().String()+"/missing", nil)
	require.NoError(t, err)

	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)

	defer res.Body.Close()

	assert.Equal(t, http.StatusNotFound, res.StatusCode)
	assert.Equal(t, "application/problem+json", res.Header.Get("Content-Type"))

	cancel()
	require.NoError(t, <-done)
}
```

### Domain example

#### `internal/greeting/greeting.go`

```go
// Package greeting is the domain: it builds greetings and knows nothing about HTTP.
package greeting

import "context"

// DefaultName is who Greet greets when given no name.
const DefaultName = "world"

// Service builds greetings.
type Service struct{}

// New returns a Service.
func New() *Service {
	return &Service{}
}

// Greet returns the greeting for name, or for DefaultName when name is empty.
func (*Service) Greet(name string) string {
	if name == "" {
		name = DefaultName
	}

	return "Hello, " + name + "!"
}

// Ready reports whether the Service can serve, for the app's readiness check. It needs nothing, so it's always ready:
// a real domain module reports its dependency's state here, such as its database client's ping.
func (*Service) Ready(context.Context) error {
	return nil
}
```

#### `internal/greeting/module.go`

```go
package greeting

import "go.uber.org/fx"

// Module provides the Service.
var Module = fx.Module("greeting",
	fx.Provide(New),
)
```

#### `internal/greeting/greeting_test.go`

```go
package greeting_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"{{MODULE}}/internal/greeting"
)

func TestGreet(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "named", in: "Ada", want: "Hello, Ada!"},
		{name: "default", in: "", want: "Hello, world!"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, greeting.New().Greet(tt.in))
		})
	}
}

func TestReady(t *testing.T) {
	require.NoError(t, greeting.New().Ready(t.Context()))
}
```

### Service example

The consumer declares and exports the interface it needs (`Greeter`); the module binds the domain type to it. The
mock is generated into the external test package and committed.

#### `internal/hello/handler.go` (http-service)

```go
// Package hello serves the greeting: a handler internal/public lists with the public server.
package hello

//go:generate go tool mockgen -destination=mock_greeter_test.go -package=hello_test . Greeter

import (
	"net/http"

	"github.com/labstack/echo/v5"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httprouter"
)

// Greeter builds the greeting the handler returns.
type Greeter interface {
	Greet(name string) string
}

// HandlerParams is what NewHandler takes from the graph.
type HandlerParams struct {
	fx.In

	Greeter Greeter
}

type handler struct {
	greeter Greeter
}

// NewHandler returns the handler serving GET /hello?name=, for a server to list with httprouter.ProvideServer.
func NewHandler(p HandlerParams) httprouter.Handler {
	return &handler{greeter: p.Greeter}
}

func (h *handler) Register(g *echo.Group) {
	g.GET("/hello", h.hello)
}

type response struct {
	Message string `json:"message"`
}

func (h *handler) hello(c *echo.Context) error {
	return httpnegotiation.Respond(c, http.StatusOK, response{Message: h.greeter.Greet(c.QueryParam("name"))})
}
```

#### `internal/hello/module.go` (http-service)

```go
package hello

import (
	"go.uber.org/fx"

	"{{MODULE}}/internal/greeting"
)

// Module binds the domain's Service as the handler's Greeter. internal/public lists the handler with its server.
var Module = fx.Module("hello",
	fx.Provide(func(s *greeting.Service) Greeter { return s }),
)
```

#### `internal/hello/handler_test.go` (http-service)

```go
package hello_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
	"go.saifmahmud.name/pkg/http/httprouter"

	"{{MODULE}}/internal/hello"
)

func TestHello(t *testing.T) {
	greeter := NewMockGreeter(gomock.NewController(t))
	greeter.EXPECT().Greet("Ada").Return("Hi, Ada")

	provider := httprouter.NewProvider(httprouter.ProviderParams{
		Codecs: []httpnegotiation.Codec{httpnegotiation.JSON{}},
	})

	e, err := provider(
		httprouter.Spec{},
		[]httprouter.Handler{hello.NewHandler(hello.HandlerParams{Greeter: greeter})},
	)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/hello?name=Ada", nil))

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"message":"Hi, Ada"}`, rec.Body.String())
}
```

#### `internal/hello/runner.go` (cli-tool)

```go
// Package hello prints a greeting: a one-shot runner, opted in to by the hello command.
package hello

//go:generate go tool mockgen -destination=mock_greeter_test.go -package=hello_test . Greeter

import (
	"context"
	"fmt"
	"io"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
)

// DefaultRunnerName is the runner ProvideRunner registers.
const DefaultRunnerName = "hello"

// Greeter builds the greeting the runner prints.
type Greeter interface {
	Greet(name string) string
}

// Request is what one run does, supplied by the command from its arguments.
type Request struct {
	// Name is who to greet; empty greets the default.
	Name string

	// Out receives the greeting.
	Out io.Writer
}

// WithRequest supplies the Request the runner serves.
func WithRequest(r Request) fx.Option {
	return fx.Supply(r)
}

// RunnerParams is what the runner takes from the graph.
type RunnerParams struct {
	fx.In

	Greeter Greeter
	Request Request
}

// ProvideRunner opts a command in to printing the greeting. The runner returns once it has, which ends the app.
func ProvideRunner() fx.Option {
	return kernelrun.ProvideRunner(DefaultRunnerName, newRunner)
}

func newRunner(p RunnerParams) kernelrun.Func {
	return func(context.Context) error {
		if _, err := fmt.Fprintln(p.Request.Out, p.Greeter.Greet(p.Request.Name)); err != nil {
			return fmt.Errorf("writing greeting: %w", err)
		}

		return nil
	}
}
```

#### `internal/hello/module.go` (cli-tool)

```go
package hello

import (
	"go.uber.org/fx"

	"{{MODULE}}/internal/greeting"
)

// Module binds the domain's Service as the runner's Greeter.
var Module = fx.Module("hello",
	fx.Provide(func(s *greeting.Service) Greeter { return s }),
)
```

#### `internal/hello/export_test.go` (cli-tool)

```go
package hello

var NewRunner = newRunner
```

#### `internal/hello/runner_test.go` (cli-tool)

```go
package hello_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/kernelrun"

	"{{MODULE}}/internal/greeting"
	"{{MODULE}}/internal/hello"
)

func TestRunnerPrintsGreeting(t *testing.T) {
	greeter := NewMockGreeter(gomock.NewController(t))
	greeter.EXPECT().Greet("Ada").Return("Hi, Ada")

	var out bytes.Buffer

	run := hello.NewRunner(hello.RunnerParams{Greeter: greeter, Request: hello.Request{Name: "Ada", Out: &out}})

	require.NoError(t, run(t.Context()))
	assert.Equal(t, "Hi, Ada\n", out.String())
}

// TestRun runs the real modules the way the hello command does.
func TestRun(t *testing.T) {
	var out bytes.Buffer

	err := kernelrun.Run(t.Context(), kernelrun.Options{},
		greeting.Module,
		hello.Module,
		hello.WithRequest(hello.Request{Out: &out}),
		hello.ProvideRunner(),
	)
	require.NoError(t, err)
	assert.Equal(t, "Hello, world!\n", out.String())
}
```

## Step 5: Fetch, generate, verify

Tools run on the host, pinned by mise. Run `mise install` in the repo root first: it installs Go from `.go-version`,
then golangci-lint and modernize from `mise.toml`. Run make through direnv (`direnv exec . make <target>`) when the
project has an `.envrc`. Never run `direnv allow` yourself. Never run `mise trust` (or `mise install -y` on an
untrusted config) yourself either: if mise reports `mise.toml` untrusted, tell the user and stop.

1. **Fetch** (with `make vulncheck`, the only step with network): pin the modules from Step 2 and the tools, then
   tidy. `GOTOOLCHAIN=local` keeps Go on the version mise installed, as make and CI do. The versions
   below are the verified set; use the newer ones Step 2's commands printed.

   ```sh
   export GOTOOLCHAIN=local
   # http-service
   go get go.saifmahmud.name/pkg/cli@v0.5.1 go.saifmahmud.name/pkg/kernel@v0.6.0 \
     go.saifmahmud.name/pkg/kernelrun@v0.6.0 go.saifmahmud.name/pkg/log@v0.4.0 \
     go.saifmahmud.name/pkg/config/configloader@v0.5.0 go.saifmahmud.name/pkg/config/configvalidator@v0.4.0 \
     go.saifmahmud.name/pkg/http/httpserver@v0.11.0 go.saifmahmud.name/pkg/http/httprouter@v0.16.0 \
     go.saifmahmud.name/pkg/http/httphealth@v0.4.0 go.saifmahmud.name/pkg/http/httpnegotiation@v0.5.0 \
     go.saifmahmud.name/pkg/http/httpvalidation@v0.5.0 go.saifmahmud.name/pkg/telemetry@v0.8.0 \
     github.com/labstack/echo/v5@v5.4.7
   # cli-tool
   go get go.saifmahmud.name/pkg/cli@v0.5.1 go.saifmahmud.name/pkg/kernel@v0.6.0 \
     go.saifmahmud.name/pkg/kernelrun@v0.6.0 go.saifmahmud.name/pkg/log@v0.4.0 \
     go.saifmahmud.name/pkg/telemetry@v0.8.0
   # both
   go get -tool go.uber.org/mock/mockgen@v0.6.0
   go get -tool golang.org/x/vuln/cmd/govulncheck@v1.10.0
   go mod tidy
   ```

   Later fetches are `make tidy` / `make install`.
2. **Generate** the mocks offline: `make generate`.
3. **Fix, then lint**: `make fix` (runs `modernize -fix`, then `golangci-lint run --fix`), then `make lint` (the
   no-fix run is the source of truth). Fix code that fights a rule; `//nolint` only for a genuine false positive,
   with the linter and reason.
4. **Build and test** offline: `make build test`, then `make test-short`. Confirm the tests ran (`go test -v` shows
   each), not just compiled. `make test` includes the drain test, which waits out the 5s drain delay.
5. **Scan**: `make vulncheck` finds no vulnerability.
6. **Smoke** (http-service): `make build` proves compilation only. Build the binary outside the repo
   (`go build -o "$(mktemp -d)/app" .`) and run it with `serve`, then check: `curl -i localhost:9090/healthz` and
   `curl -i localhost:9090/readyz` answer 200; `curl 'localhost:8080/hello?name=x'` answers JSON; a missing path on
   8080 answers a 404 with `application/problem+json`. Ctrl-C must keep serving for the 5s drain delay while
   `/readyz` answers 503, then drain and exit 0. A cli-tool's smoke is running `hello`, which prints the greeting
   and exits 0.
7. `make tidy` leaves no diff, and `git status` shows only the scaffold.

If a template no longer compiles against a newer module version, read that module's README (Step 7), fix the
scaffold, and tell the user which template drifted.

## Step 6: Report

Tell the user what was generated, the module versions pinned, which verification steps ran and passed, and the next
steps: replace `greeting`/`hello` with the first real module, and its readiness check with a real dependency's ping;
add handlers by listing their constructors in the `ProvideServer` call of the server package that serves them; add a
server as a package of its own, as `internal/public` is; add a command with its own runners and its graph test.

## Step 7: Extending

Read the module's README at `https://github.com/sikhlana/pkg/blob/main/<module>/README.md`, where `<module>` is the
path after `go.saifmahmud.name/pkg/`, before using an export not in the templates; the "why" lives in
`docs/<topic>.md` and the conventions in `openspec/config.yaml` of the same repository. Never guess an API.

- **A domain module**: `internal/<name>/` with `module.go` (fx only: `fx.Module("<name>", ...)`), its constructor
  taking one `Params` struct with `fx.In` (lifecycle field named `Lifecycle`), its own `Config` in `config.go` if
  operators tune it, added as a field of `internal/config.Config` and to `Config.Validate`'s `ValidateField` list,
  and listed in `DomainModules()`.
- **A handler**: a package exporting a constructor that takes one `fx.In` Params struct and returns an
  `httprouter.Handler`, whose `Register(g *echo.Group)` adds its routes. List the constructor in the
  `httprouter.ProvideServer` call of the server package that serves it (`internal/public/module.go` for the public
  server), and list the handler package's own `Module` (its bindings) in `ServiceModules()`. Bind with `c.Bind`,
  validate with `c.Validate` and answer with `httpnegotiation.Respond`.
- **A server**: a package of its own, as `internal/public` is: a `Name`, `DefaultPort` and `DrainDelay` constant, a
  `Config` embedding `httprouter.Config` (squashed) as a field of `internal/config.Config`, with a default in
  `defaults.go`, its key in `Config.Validate`'s `ValidateField` list and its port in the shared-port check, its
  `httprouter.ProvideServer` call with a constructor returning its `httprouter.Spec` (the Config beside the Settings
  that carry its drain delay), and its tests; set `PublicEndpoint: true` in its default when it faces clients you
  don't control. List its `Module` in `ServiceModules()` and its `httpserver.ProvideRunner(Name)` in the commands that
  serve it.
- **A server's developer settings**: its timeouts, body limit and context timeout are fields of the Settings in its
  Spec (`httprouter.Settings`, which embeds `httpserver.Settings`), set in code and the same in every environment,
  never keys of its `Config`. Each module's README lists which of its values are operator config and which are
  Settings.
- **Server middleware**: `httpserver.ProvideMiddleware(public.Name, constructor)` in the server's package (or
  `private.Name` in `internal/private`) for middleware that wraps the whole router, such as auth that must see a CORS
  preflight, returning an `httpserver.Middleware`, wrapped in `httpserver.Ordered` when its place matters (lower runs
  outer). Tracing and HTTP metrics aren't middleware to add: httpserver instruments every server. Middleware for
  one handler's routes goes on its group with `g.Use`, before the routes it covers.
- **Request id**: an `httpserver.ProvideMiddleware` per server: keep a well-formed incoming `X-Request-Id`, else mint
  a UUIDv7; carry it on `context.Context`.
- **Readiness checks**: `httphealth.ProvideCheck("<name>", constructor)` in `DomainModules()`, the constructor taking the
  dependency and returning its ping as an `httphealth.CheckFunc`, with `httphealth.WithCheckTimeout` when the default
  5s is too long. Checks run one at a time on every probe, so keep them short.
- **A one-shot command or a background loop**: `kernelrun.ProvideRunner(name, constructor)` in the owning package's
  `runner.go` with a `DefaultRunnerName` constant and its own `ProvideRunner()`; the command lists it. A loop
  prepares in OnStart, serves in the runner until its context ends, releases in OnStop. Never start goroutines from
  `fx.Invoke`, and never use `fx.Shutdowner`: return from the runner.
- **Exit codes**: return `cli.Exit(code, err)` from a runner or `RunE`; never `os.Exit`.
- **Operator config for a cli-tool**: copy the http-service's `internal/config` pattern (with only the sections the
  tool needs) and set `kernel.Options.Config`.
- **CORS or CSRF on a server**: operators enable `<server>.cors` and list its `allow_origins`, such as `public.cors`
  (httprouter's Config); the allowed methods, headers and credentials are `Settings.CORS` in the server's Spec. CSRF
  is the code's: turn it on with `Settings.CSRF.Enabled` in the Spec, leaving operators `<server>.csrf`'s
  `cookie_domain`, `cookie_secure` and `trusted_origins`.
- **Backends, instances and other declared names**: no module registers a backend implicitly, so list the local or
  in-memory one you want, such as `lock.ProvideLocal()`, `queue.ProvideLocal()`, `broadcast.ProvideLocal()` or
  `cache.ProvideMemory()`, and `mode`, or a cache instance's `store`, resolves to it when it's the only one listed.
  Every name operator config can give is declared in code (`cache.ProvideInstance`, `httpratelimit.DeclareLimiter`,
  `jwt.DeclareIssuer`), and a config entry naming nothing declared fails startup. A queue's `queues.<name>` entry
  accepts only a queue with a handler in the app; `queue.DeclareQueue` declares a queue the app only sends to, as a
  send target, not as a config key. Declare them in the shared tiers of `internal/app`, so every command's graph
  declares what the one config file names. Names are lowercase letters, digits, `-` and `_`.
- **TLS on a listener**: operators enable `<server>.tls` or `health.tls` (httpserver's
  `tlsconfig.ServerConfig`); key pairs rotate without a restart.
- **gRPC export**: both exporter packages are named `otlpgrpc`, so alias them and list each `ProvideExporter()` in
  `InfrastructureModules()`: `traceotlpgrpc.ProvideExporter()` for traces and, in the http-service,
  `metricotlpgrpc.ProvideExporter()` for metrics.

  ```go
  import (
  	metricotlpgrpc "go.saifmahmud.name/pkg/telemetry/metric/otlpgrpc"
  	traceotlpgrpc "go.saifmahmud.name/pkg/telemetry/trace/otlpgrpc"
  )
  ```
- **Third-party code that reads OpenTelemetry's globals**: list `telemetry.InstallGlobals` in
  `InfrastructureModules()`.
- **A new "use X, not Y" rule**: add it to `forbidigo` in `.golangci.yml` with a message naming X.
