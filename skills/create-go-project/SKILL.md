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

Scaffold a Go service (`http-service`) or command-line tool (`cli-tool`) on `go.saifmahmud.name/pkg`. The `pkg`
command writes every file of the scaffold, from the templates of its newest release, which this repository's CI builds
and tests against the modules on every change. This skill gathers the inputs, runs `pkg new`, merges what it skipped,
runs the steps it reports, and reports back. Don't write scaffold files by hand or improvise wiring. A target
repository's own `AGENTS.md` or `CLAUDE.md` wins over anything here.

Prerequisites: `mise`, `git`, `curl` and `make` on the host. Go, golangci-lint and modernize come through mise.
Scaffolding reaches only public sources: the Go module proxy and checksum database, the releases mise installs, and
the Go vulnerability database.

Run every `pkg` command, `new`, `docs` and `version` alike, as:

```sh
mise exec go@latest -- go run go.saifmahmud.name/pkg/cmd/pkg@latest <command> [arguments]
```

Below, `pkg` stands for that whole line. `go@latest` because before a scaffold exists no Go is installed for it, and
inside one mise's Go follows the project's `.go-version`, which can be older than the Go a newer `pkg` needs; the
newest Go runs every release. `@latest` always, never a pinned version or a `go install`ed binary, so the templates and
recipes are the newest.

## Step 1: Gather inputs

Ask before creating anything, batching the questions with a recommended default for each: the inputs below, plus
purpose, deploy target and environments, CI and release flow, licence and visibility. Never fill a gap with a guess,
and write nothing until every answer is in:

| Input | pkg new flag | Meaning | Example |
|-------|--------------|---------|---------|
| type | --type | http-service or cli-tool | http-service |
| name | --name | Binary and app name: a lowercase letter, then lowercase letters, digits and -, ending in a letter or digit | billing-api |
| module path | --module | The Go module path | github.com/acme/billing-api |
| layout | --layout | standalone, its own repository, or unit, a unit inside a monorepo | standalone |
| directory | --dir | Where it goes, relative to the current directory: by default the current directory for standalone, services/name under the repository root for a unit | services/billing-api |
| description | --description | What it does, in one or two sentences; replaces the templates' TODO text | Bills customers monthly. |

The name is the rule `pkg new` checks, and it refuses any other, naming the input; it also becomes the environment
prefix, uppercased with - as _ (BILLING_API_PUBLIC_PORT). Propose a module path whose last element is the name, and ask
the user to keep them equal: `go build .` names the binary after the module path's last element, which is what the
scaffold's ignore lines name, and the report says so when the two differ.

If the target is an existing repository, read its `AGENTS.md` or `CLAUDE.md` first; if it already has a Go unit, match
that unit's structure where it differs from the scaffold.

## Step 2: Write the scaffold

For its own repository, `git init` a new directory (or branch off `origin/<default>` in an existing repository) and
run, from that directory:

```sh
pkg new --type http-service --name billing-api --module github.com/acme/billing-api \
  --description "Bills customers monthly." --json
```

A unit relies on files at the monorepo's root, where this scaffold's standalone layout writes them: `.go-version`,
`mise.toml` pinning golangci-lint and modernize, `.golangci.yml`, and `make/common.mk` and `make/service.mk`, which the
unit's Makefile includes. `pkg new` doesn't write them for a unit, and its root additions only add lines to them. Check
for them before writing a unit; if any is missing, tell the user and ask how to proceed, rather than scaffolding the
unit. A standalone scaffold written into an empty directory has all of them to copy.

For a unit, run it inside the monorepo's git repository with `--layout unit`. Without `--dir` it goes in
`services/<name>` under the repository root, wherever you run it from. `--dir`, like every path `pkg new` takes, is
relative to the current directory, so give it from the repository root (`--dir apps/billing-api`), or as an absolute
path. `pkg new` checks every input before writing anything, creates the directory when it's missing, writes only inside
it and never replaces a file that exists.

Keep the JSON report it prints: `written` and `skipped` list the files, `binary` names the binary, `root_additions`
lists what a unit needs in the repository's root files, `notes` says what to know before the steps, and `steps` are
the commands that finish the scaffold, in order.

## Step 3: Merge what it skipped

1. Each file in `skipped` existed already and is unchanged. Merge the scaffold's lines into it rather than replacing
   it, keeping the repository's own lines. To see the scaffold's version, write it elsewhere: for a standalone
   scaffold, run the same `pkg new` command with `--dir "$(mktemp -d)"`; for a unit, whose directory must be below a
   repository root, `git init` a new temporary directory, change into it, and run the same command there without
   `--dir` (or with the same relative `--dir`). Then compare.
2. For a unit, apply each of `root_additions` to its `file` at the repository root as its `note` says, unless the file
   holds it already, following the repository's own conventions. A `lines` value isn't always a line to append: for
   `.golangci.yml` it's an entry of `formatters.settings.goimports.local-prefixes`, needed only when no entry there
   already covers the module path. Register the unit in `go.work` through the repository's own target for it if it has
   one (a target that regenerates the file keeps its `use` list ordered and complete), otherwise with the reported
   `command`, run from the repository root.

## Step 4: Run the report's steps

Run the steps in order. Run all of a step's commands in one shell session, as one script, in the step's `dir`: later
commands rely on what earlier ones set, such as the fetch's `export GOTOOLCHAIN=local` and the smoke test's `bin`
variable, which a fresh shell per command would lose. Start each step's script with `set -e`, so it stops at its first
failing command: otherwise the step's status is its last command's, and `make test-short` passing would hide
`make build test` failing. Check each step's `note`, which says what passing looks like.
The steps install the tools, fetch the modules at their newest releases, generate the mocks, fix and lint, build and
test, scan for vulnerabilities, smoke-test, check tidiness and list the pinned versions.

An http-service's smoke step lists `serve` in the foreground, which would block the commands after it, so run this
script in its place, in the step's `dir`. It does what the step's note asks: it starts the service, waits until it's
ready (readiness fails until the public and private servers serve), checks the answers, sends Ctrl-C (SIGINT), checks readiness fails while the servers drain, and waits for
a clean exit. Any failed check stops it with a non-zero status:

```sh
set -eu
bin="$(mktemp -d)/app"
go build -o "$bin" .
"$bin" serve &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT
for _ in $(seq 50); do curl -fs -o /dev/null localhost:9090/readyz && break; sleep 0.2; done
curl -fsS -o /dev/null localhost:9090/healthz
curl -fsS -o /dev/null localhost:9090/readyz
curl -fsS 'localhost:8080/hello?name=x' | grep -q '"message"'
test "$(curl -s -o /dev/null -w '%{http_code} %{content_type}' localhost:8080/missing)" = '404 application/problem+json'
kill -INT "$pid"
sleep 1
test "$(curl -s -o /dev/null -w '%{http_code}' localhost:9090/readyz)" = 503
wait "$pid"
echo "serve drained and exited 0"
```

The servers keep serving for the 5s drain delay after Ctrl-C, with `/readyz` answering 503, before `serve` exits. A
cli-tool's smoke step runs as given.

Throughout:

- Never run `direnv allow`, `mise trust`, or `mise install -y` on an untrusted config yourself: if mise reports
  `mise.toml` untrusted, tell the user and stop.
- Run make through direnv (`direnv exec . make <target>`) once the project has an `.envrc`.
- Fix code that fights a lint rule; `//nolint` only for a genuine false positive, with the linter and the reason.
- Confirm the tests ran (`go test -v` shows each), not just compiled.
- If the scaffold doesn't compile against a module's newer release, read that module's recipe with `pkg docs`, fix the
  scaffold, and tell the user which file drifted.

## Step 5: Report

Tell the user what was generated, the files skipped and what you merged into them, the module versions pinned (the
last step's command lists them), the `pkg` release that wrote it (`pkg version`), which steps ran and passed, and the
next steps the last step's note gives.

## Extending

Never guess an API. Before using an export the scaffold doesn't, read its recipe, running from the project's
directory so it matches the version the project pins:

- `pkg docs <module> [topic]` prints a module's Usage section, or one topic under it, and where its wiring goes in the
  scaffold, such as the function that lists readiness checks. A module is named by its package name (`httphealth`) or
  its module path; an unknown topic lists the topics there. `--section configuration`, `exported-members` or
  `test-helpers` prints that section instead.
- `pkg docs` lists every module with what it does.
- `pkg docs layout` prints the scaffold's shape and tree, and the recipes for a domain module, a handler, a server, a
  command, request ids, a command-line tool's operator config and a new "use X, not Y" lint ban.

The reasons behind the modules' patterns are in `docs/<topic>.md`, and their conventions in `openspec/config.yaml`, at
https://github.com/sikhlana/pkg.
