# Design

## Context

See proposal.md, Why. The state this design starts from:

- `skills/create-go-project/SKILL.md` is 2,690 lines, 2,080 of them fenced templates for some 57 files. Step 2 lists tags
  with `git ls-remote` and reads `.go-version` with `curl`, then shows a "Verified" table; Step 5's `go get` lines
  hard-code that table's versions; Step 7 holds the extend recipes. The unit layout hard-codes `services/{{NAME}}`: the
  unit Makefile includes `../../make/common.mk`, and the root additions name `/services/{{NAME}}/{{NAME}}` and
  `./services/{{NAME}}`. [docs/skills.md](../../../docs/skills.md) says why everything is inlined: agents skip
  referenced files, and an installed skill's path differs per agent.
- The constitution says `tools/` is repo tooling that is never released, and that every file a skill has an agent write
  is inlined in its SKILL.md. Commit scopes are module package names, and a new module adds a root Modules row.
- The 60 module READMEs share the Documentation rules' level-2 outline: 53 have Configuration, Exported Members and
  Usage, and 7 add Test Helpers. Within it they vary:
  - **Configuration:** 28 open with a Field, Type, Description table; telemetry's adds a Variables column; 29 are
    prose, which codec starts with "None." and the rest phrase their own way ("has no Config"); configsize and
    configvalue hold Text and Result tables.
  - **Exported Members:** every one holds a Name, Description table; 7 add other tables (the faults modules, llmclient,
    llmprompt; postgresfaults has two).
  - **Subsections:** 16 have `###` subsections under Configuration or Exported Members.
  - **Usage:** every one has Standalone then With fx; 10 add `###` topics before, between or after them, and recipes
    also sit in `####` headings inside them (cache has 9, broadcast 6, amqpclient 4).
  - **Titles:** 51 are the module's directory path, 9 its package name.

  Nothing checks any of it.
- Release CI bumps a changed module's VERSION, tags it on merge, selects only changed modules, and lints and tests them
  against published siblings ("Lint and test see published siblings only"). Interdependent modules release one pull
  request per tier, and tiered breaking changes are routine (#125 to #128, #154 to #156, #161 and #162).
- The scaffold's make targets run the go command with `GOPROXY=off`; only its fetch step reaches the network.
- `go:embed` can't name files outside its module's directory, nor symbolic links, and a directory holding a `go.mod`
  is another module. The root `.gitignore` ignores `.envrc*`.
- `go mod download -json <module>@<version>` works outside any module and returns the module's directory in the cache
  (checked offline against the local cache). Outside a module, `go env GOMOD` prints `/dev/null`, as it does at a
  workspace root with no go.mod of its own, where `go env GOWORK` names the `go.work`; for a module a workspace or
  replacement supplies, `go list -m -json` gives its directory and no version, and `go list -m -e -json` reports a
  module the build doesn't use as "not a known dependency".
- `mise.toml` pins golangci-lint v2.15.0, modernize v0.53.0, mockgen v0.6.0 and govulncheck v1.10.0, the versions the
  skill's table records.
- The `cli` module depends only on cobra.
- CI's golangci-lint problem matcher matches `.go` paths only.

## Goals / Non-Goals

**Goals:**

- At scaffold time the agent's context holds the skill and the command's report, not the templates.
- A module change that breaks a template can't merge, except while a tiered breaking change leaves a sibling unbuildable
  from source; the tier that fixes the sibling then carries the template fix.
- Agents get a module's recipes at the version their project resolves.
- One parser decides what a README section is, for checking and for reading.

**Non-Goals:**

- Generators for an existing scaffold (`pkg add handler`) or upgrading a scaffold's pins: parked.
- Scanning the scaffold for vulnerabilities or checking its tidiness in CI, or running it against published releases:
  candidates for the weekly workflow as a follow-up. The skill's gates do all three at scaffold time.
- The HTTP smoke test in CI: serve's tests already cover the listeners, the probes and the drain.
- Changing what a scaffold contains: the templates move as they are, except for the placeholders the command now fills
  in (Decision 4).
- Distribution other than `go run` and `go install`.

## Decisions

### 1. A released command writes the scaffold, per Saif's call

`go.saifmahmud.name/pkg/cmd/pkg` writes the files; the skill runs it, merges what it skipped and runs the gates.

Alternatives:

- **Inlined templates (today):** the agent reads about 21k tokens and types 2,000 lines back out; pins and installed
  copies go stale; verification is by hand.
- **Reference files beside SKILL.md:** the constitution's reasons still hold (agents skip them, paths differ per agent),
  and the agent still types every file.
- **The command prints templates for the agent to write**, as `openspec instructions` does: keeps the output cost and
  the copying errors. Saif chose writing.
- **A go-git clone of main**, in memory or cached in the user cache directory: a depth-1 snapshot is 3.6 MB compressed
  (1,944 files) to read about 25 KB of templates and 60 VERSION files; VERSION files on main lead their tags until
  publish finishes, or stay ahead if it fails; a binary and main's template format can drift apart; integrity rests on
  TLS rather than module checksums; go-git brings a large dependency tree with advisories; and the cache needs locking,
  pruning and recovery written by hand. The Go module cache is already a checksummed, locked, offline cache, and the
  repo's precedent (`tools/release/git`) runs the `git` binary rather than go-git.
- **Templates assembled from per-module README fragments:** the files that matter most are where modules meet
  (`internal/app/app.go`, `internal/config/config.go`, `cmd/serve_test.go`), which fragments can't build without a
  slotted skeleton and an engine to fill it; and the scaffold's tiers appear in no module README or doc, so fragments
  would teach 60 library READMEs one scaffold's layout.
- **Prebuilt binaries on GitHub releases:** the repository's latest release is whichever module published last, so an
  installer asking for "latest" gets the wrong release.

Rollup: docs/skills.md, replacing "Why every template is inlined".

### 2. cmd/pkg, a released command module

The module path is `go.saifmahmud.name/pkg/cmd/pkg`, tagged `cmd/pkg/v<version>`, starting at 0.1.0. `make gowork`
lists it in `go.work`, since the release tool lists every directory outside `tools/` with a `go.mod`, and release CI
treats every directory in `go.work` as a library module: VERSION rules, tag, API floor (an empty API, so only go.mod
changes move it), licence and vulnerability passes, and lint and test with `GOWORK` off. release-ci's definition gains a
sentence saying so, so "library module" covers commands throughout the spec.

The constitution gains a `cmd/` rule: it holds released commands, one directory each, named for the command, as
`package main`; a command is a module (go.mod, VERSION, README.md, Makefile) released like a library module; the
library-only rules don't bind it, so it may use `internal/` and exports nothing; its README follows the command outline
(Decision 8), its spec is `openspec/specs/<command>`, its commit scope is the command's name, and a new command adds a
row to the root README's Commands table rather than Modules; the rest of the code and test standards bind it.

The name is `pkg`, per Saif. It clashes with FreeBSD's and Termux's package manager only for someone who `go install`s
it there; the skill always uses `go run`.

### 3. Built on cli, without an fx graph

cli gives the entry point, the root and `version` commands (the version comes from build info, so the skill can report
which release scaffolded), exit codes and signal handling, and pulls in only cobra. pkg is a one-shot command with no
long-lived dependencies, so it builds no fx graph: constructors take their dependencies as parameters, with no
package-level mutable state, and `go run` doesn't compile fx for nothing. Plain cobra would repeat what cli does; the
standard library's flag package has no nested subcommands or generated help.

### 4. Templates embedded under neutral names, substituted by exact tokens

- **Storage:** templates live under `cmd/pkg/internal/scaffold/templates/`, embedded with `//go:embed templates`. Every
  file is stored as `<name>.tmpl` with any leading dot dropped (`gitignore.tmpl`, `github/workflows/ci.yaml.tmpl`,
  `go.mod.tmpl`, `main.go.tmpl`), and the manifest maps it to its real name. So no template is live in this
  repository: a stored `.gitignore` or `.gitattributes` would apply to the templates directory, a stored `go.mod`
  would make the directory another module, which `go:embed` refuses and the release tool would list in `go.work`, the
  root `.gitignore` would drop a stored `.envrc.example`, and gopls and the linters would type-check Go holding
  placeholders. A test checks that every manifest entry is in the embedded tree, so a file git ignores, missing from
  CI's checkout, fails it there.
- **The CLAUDE.md link:** `go:embed` can't hold a symbolic link, so the manifest has a link entry, created with
  `os.Symlink` and skipped like any file when the path exists.
- **Manifest:** a Go table mapping each template to its output path and the variants and layouts that get it.
- **Placeholders:** today's `{{NAME}}`, `{{MODULE}}`, `{{ENV}}` and `{{GO_VERSION}}`; `{{BINARY}}` for the binary's
  ignore lines; `{{GOLANGCI_LINT_VERSION}}` and `{{MODERNIZE_VERSION}}` in `mise.toml`; and for a unit, `{{UNIT_DIR}}`
  (its path from the repository root) and `{{ROOT_REL}}` (the relative path back to the root, for the Makefile's
  includes). One `strings.NewReplacer` fills them. `text/template` was rejected: the CI workflow templates hold
  `${{ ... }}` expressions that collide with its default delimiters, and no template needs a conditional, since
  variants and layouts are file sets. Other delimiters would add escaping rules to every template for a feature nothing
  uses. `TODO` description text is replaced when `--description` is given, as Step 4 asks the agent to do today.
- **Writing:** each file is created with `O_CREATE|O_EXCL`, so an existing file is never replaced, even one that appears
  between a check and the write. Output paths come from the manifest, never from input, so nothing lands outside the
  target directory.
- **Inputs:** the name starts with a lowercase letter, ends with a lowercase letter or digit, and holds only lowercase
  letters, digits and `-` (`^[a-z]([a-z0-9-]*[a-z0-9])?$`, per Saif: a leading digit makes environment variables a
  shell can't export, and a leading or trailing hyphen an image name `make image` rejects); the module path goes through
  golang.org/x/mod's `module.CheckPath`; the environment prefix is the name uppercased with `-` as `_`, as configloader
  derives it. The binary is the module path's last element less any major-version suffix, as `go build` names it.
- **Units:** `--dir` is the unit's directory, `services/<name>` under the repository root by default. The root comes
  from `git rev-parse --show-toplevel` (git is already a prerequisite); outside a repository a unit is refused.
  `{{UNIT_DIR}}`, `{{ROOT_REL}}` and the root additions derive from the unit's path.
- **Report:** text by default and one JSON document with `--json`: files written, files skipped, a unit's root-file
  additions (the lines for `.gitignore` and `.gitattributes`, how to register the module in `go.work`, the
  `local-prefixes` entry for `.golangci.yml`), and the steps, which are today's Step 5 and Step 6 for the chosen
  variant and layout, with the fetch's module list at `@latest` and the tool versions filled in.
- **Compatibility:** every installed skill runs the newest release, so every invocation the skill's text uses is a
  contract that gorelease can't see in a `package main` module: `new`'s flags and its JSON report's fields, `docs`'s
  module and topic arguments, its `--section` values, `docs layout` and `version`. Releases only add to them; a test
  decodes a frozen 0.1.0 report fixture and runs 0.1.0's invocations.

### 5. Modules at fetch time, tools at release time, per Saif's call

The fetch step runs `go get <module>@latest` for each of this repository's modules the variant imports. Third-party
modules (echo/v5, fx, cobra) aren't named: the scaffold gets the versions this repository's modules require, through
minimum version selection, which those modules' own CI verified. Today's hand pin of echo/v5 goes. The Go version and
the four tool versions come from a generated file in cmd/pkg (Decision 7).

Snapshotting every VERSION file into the binary was rejected: `go:embed` can't reach them, so it would be a generated
copy, and every module release would regenerate cmd/pkg and bump its VERSION, which is nearly every pull request.

A scaffold fetched minutes after a release may resolve the previous version while the proxy catches up; publish
already announces each new version to proxy.golang.org. Noted, not acted on.

### 6. The scaffold check: every pull request, against the modules' sources, per Saif's call

`make check-scaffold` (root Makefile, with its script in `make/`) builds cmd/pkg from the checkout and writes each of
the four variant and layout combinations into a temporary directory; a unit goes into a scratch git repository made
from the standalone service's root files, as the publish change's verification did, and gets its reported root
additions. For each combination it:

1. **Fetches, with network:** writes the scaffold's requirements, each of this repository's modules at its newest
   published version as the proxy reports it (`go list -m -json <module>@latest`; CI's shallow checkout has no tags),
   which for a module the pull request changes is its previous release, adds the mockgen and govulncheck tool
   directives at the baked versions, writes a `go.work` using the scaffold and every module in the repository's
   `go.work`, and downloads the build list. `go.work`'s `use` directives supply every repository module's source, so
   no requirement names an unpublished version. A module never released can't be required, so a template can only use
   it after its release, which tier order already gives.
2. **Builds the siblings:** builds the repository packages the scaffold depends on, tests included (`go list -deps
   -test` over the scaffold, filtered to this repository's module paths, so kernelrun, which only the scaffold's tests
   import, counts), from the workspace. If any fails, as the first tier of a
   breaking change leaves a dependent, the combination is reported as skipped, naming the modules, and the check
   doesn't fail; per Saif, the tier that fixes the sibling surfaces and fixes any template break then.
3. **Runs the gates offline:** the scaffold's own targets to generate mocks, lint, build and test.

It runs every combination, prints a line per combination (passed, skipped with the modules, or failed with the step)
and the count, emits a GitHub `::warning::` annotation for each skip so a lasting one shows on the pull request, and
fails at the end if any failed. Task 1.1's spike runs this fetch with an empty `GOMODCACHE`, so a
warm local cache can't hide a missing download.

Task 1.1 settled it (2026-12-22; log at `.scratch/2026-12-22-add-pkg-command/runs/20261222T145707-spike-fetch/log.txt`,
script beside it in `scripts/spike-fetch-2026-12-22.sh`, both local to the author's checkout). These commands worked,
on an empty `GOMODCACHE`, with httphealth swapped for an edited copy carrying an export its release lacks, used by an
extra scaffold file:

1. `GOWORK=off go list -m -json <module>@latest`, run outside any module, for every module `go list -m` lists in the
   repository's `go.work`: all 60 resolved.
2. `go mod edit -require=<module>@<version>` for each, plus `-require=go.uber.org/mock@<mockgen>`,
   `-require=golang.org/x/vuln@<govulncheck>`, `-tool=go.uber.org/mock/mockgen` and
   `-tool=golang.org/x/vuln/cmd/govulncheck`. No `go get` or `go mod tidy`: workspace mode accepts the scaffold's
   direct third-party imports (cobra, fx, echo, testify, gomock) without requirements of its own.
3. A `go.work` holding `go <.go-version>` and `use` for the scaffold (`.`) and every module's absolute directory.
4. `GOWORK=<that go.work> go mod download`: 332 module zips, about 1.3 GB, in about 25 seconds; it writes
   `go.work.sum`.
5. `make generate`, `make lint` and `make build test` with `GOPROXY=off` and the same `GOWORK`: all passed; httphealth
   resolved to the edited copy's directory and the scaffold file using its new export compiled.

What had to change: the check takes the repository's pinned tools from `eval "$(mise env -s bash)"` run at the
repository root, not from mise's shims. Inside the scaffold a shim reads the scaffold's own `mise.toml`, which mise
refuses until someone trusts it, and golangci-lint needs the `GOROOT` mise sets, since it can be built with another Go
patch than the `go` on `PATH`.

Two gates stay out:

- **Vulnerability scan:** a new advisory reachable from the scaffold would fail every pull request, documentation-only
  ones included, which release-ci's per-PR scan deliberately avoids for unchanged modules.
- **Tidiness:** `go mod tidy` ignores `go.work`, so workspace mode can't check it.

The skill's gates run both at scaffold time; a weekly run is a follow-up (Non-Goals).

It runs on every pull request rather than when `plan` selects a module the scaffold uses: the scaffold builds on more
modules than it names (tlsconfig, httpproblem, codec and configvalue arrive through the ones it imports), and teaching
`plan` that closure saves a few minutes of a job that runs beside the module jobs. Its job joins the CI OK aggregator.
It isn't part of cmd/pkg's own tests, because a module's tests build against published siblings, and cmd/pkg's module
zip carries no siblings. cmd/pkg's tests cover rendering (file sets, substitution, skips, inputs, the report) without
building a scaffold.

Rollup: docs/release.md, on why the scaffold check runs on every pull request against sources, and skips while a
sibling doesn't build.

### 7. Generated values: tool versions and the module index

`cmd/pkg/internal/gen`, run by `//go:generate go run ./internal/gen` in cmd/pkg, finds the repository root by walking
up to `go.work` and reads `.go-version`, the golangci-lint, modernize, mockgen and govulncheck pins in `mise.toml`
(go-toml v2, as tools/release reads it), `go.work`'s `use` list (golang.org/x/mod's `modfile.ParseWork`), and each
library module README's overview paragraph through the outline package (Decision 8). It writes Go files carrying the
"Code generated ... DO NOT EDIT." header. Commands aren't in the index, since `pkg docs` serves library modules.

`make gowork` runs the release tool's `gowork`, then cmd/pkg's generator, and `make check-generated` runs the generator
and fails on a difference, so the existing generated-code job and the release workflow's pre-publish check cover it with
no new job. Saif chose this over reading the root README from GitHub at run time (tied to the code host, needs network)
or no listing.

The cost: any pull request that changes what the generator reads regenerates cmd/pkg and bumps its patch version, which
release check enforces. That's adding or removing a module, editing a README's overview paragraph, changing
`.go-version`, or bumping golangci-lint, modernize, mockgen or govulncheck in `mise.toml`. Two such pull requests in
flight conflict on `cmd/pkg/VERSION`; the second re-bumps after the first merges, since release check refuses a tag
that already exists.

### 8. One outline package for lint, new and docs

`cmd/pkg/internal/readme` parses a README with goldmark and its GFM table extension into sections by heading, and
checks them against the outline the directory's place picks: under `tools/`, none (accepted as is, since
tools/release's Makefile includes `make/module.mk` too); under `cmd/`, the command outline; any other directory holding
a go.mod, the library outline; anything else is reported. Place, not `go.work` membership, picks it, since "Adding a
module" writes the README before `make gowork` lists the module.

- **Library outline,** the constitution's, written to fit every README today:
  - an H1 title and an overview paragraph;
  - `## Configuration`, free in content, except that a table whose first column is Field has Type next and Description
    last;
  - `## Exported Members`, holding at least one table of Name and Description;
  - `###` subsections and other tables are allowed in both;
  - `## Usage`, with `### Standalone` before `### With fx`, and any other heading under Usage at any depth (per Saif,
    so no README moves), no two headings under Usage with the same text compared as topics are (ignoring case, spaces
    and hyphens alike), so each topic names one heading;
  - `## Test Helpers` exactly when `testing/<package>test` exists;
  - no other level-2 section, and the level-2 sections in that order;
  - every table with the same column count in each row and no backticks in its cells.

  All 60 READMEs pass these rules today (checked with a script against each README's sections).
- **Command outline,** new here: an H1 title; an overview paragraph; `## Running`, with the `go run` and `go install`
  lines; `## Commands`, with a `###` per subcommand.
- **`pkg readme new`** renders an outline's skeleton, titled with the directory's path from the repository root, as 51
  of the 60 READMEs are (the lint doesn't check a title's text), with Test Helpers when the module has a double. Per
  Saif, this is the template: one source, so it can't fail its own check.
- **`pkg docs`** addresses the same sections, so whatever the lint accepts, docs can print. A topic is any heading
  under Usage; docs prints a README's source from that heading to the next heading at its level or above, so the
  markdown appears as written.
- **Output:** `<absolute path>:<line>:<column>: <message>`, with a new `.github/matchers/readme.json` matching `.md`
  paths.
- **Where it runs, per Saif:** `make/module.mk`'s lint target runs `go run -C $(REPO_ROOT)/cmd/pkg . readme lint
  $(CURDIR)`, with `GOWORK` off, which builds cmd/pkg against its own go.mod; every module's Makefile defines
  `REPO_ROOT` already. `make check-readmes` runs it over every module in `go.work`, on every pull request in the scaffold
  job, so an outline change in cmd/pkg reaches READMEs of modules the pull request doesn't select.

goldmark is CommonMark-compliant, has GFM tables and gives an AST with source positions. Splitting on lines that start
with `#` would read the comments in the READMEs' shell blocks as headings.

### 9. pkg docs reads the module cache through the go command

A module is named by its package name, looked up in the index, or by its path. The current directory is inside a
project when `go env GOMOD` names a go.mod (neither empty nor `/dev/null`, `os.DevNull`) or `go env GOWORK` names a
workspace (neither empty nor `off`), as at this repository's root. There, `go list -m -e -json <path>` gives the
module as the project resolves it: when it reports a directory (a workspace or a replacement supplies the module, or it
is already in the cache), docs reads that directory; otherwise docs downloads the reported version. When it reports
"not a known dependency", or outside a project, docs takes the newest release; any other error it reports is printed
and fails the command, so a broken go.sum or toolchain never falls back silently. A go.sum missing the module's entry
isn't an error to `go list -m -e`: it reports the version go.mod requires, with no directory, and docs downloads and
prints that version, which is the project's and not a fallback. A go.mod needing a newer Go than the one installed,
under `GOTOOLCHAIN=local`, is an error go reports, and fails the command. Downloads run
`go mod download -json <path>@<version>` from a temporary directory with `GOWORK=off`, so they never touch the
project's go.sum, and return the module's directory, holding its README. The go command honours the host's `GOPROXY`,
`GOPRIVATE`, `GONOSUMDB`, `GOFLAGS` and the checksum database, and Go is on the machine already, since pkg runs
through it; fetching from the proxy over HTTP would reimplement all of that.

A version whose README predates the outline and has no Usage section is printed whole, with a line saying so. The
Configuration, Exported Members and Test Helpers sections are chosen with a `--section` option rather than a topic, so
they can't collide with a heading under Usage.

Where wiring goes comes from a table in cmd/pkg keyed by module, built from Step 7's layout bullets: readiness checks in
`DomainModules()`, server middleware in the server's package, runners in a command's runner list, backends and named
instances in the shared tiers, exporters and `InstallGlobals` in `InfrastructureModules()`. `pkg docs layout` prints the
skill's "shape in one breath" paragraph, the tree, Step 7's recipes for a domain module, a handler, a server and a
command, and Step 7's recipes that belong to no module: request ids, operator config for a command-line tool, and a new
"use X, not Y" lint ban. No module's package is named `layout`.

Tests drive the real go command offline, against a file-based `GOPROXY` built in `t.TempDir()` from testdata modules
and a temporary `GOMODCACHE`, plus a temporary workspace for the local-directory case.

### 10. The skill after the change

The skill keeps its description, its prerequisites (mise, git, curl, make), Step 1's inputs dialog, the precedence of a
target repository's own `AGENTS.md`, and the rule never to fill a gap with a guess. Every pkg invocation, `new`, `docs`
and `version` alike, runs as `mise exec go@latest -- go run go.saifmahmud.name/pkg/cmd/pkg@latest ...`: before a
scaffold exists Go isn't installed until mise reads the `.go-version` pkg writes, and inside one mise's Go follows the
project's `.go-version`, which can be older than the Go a newer pkg declares. The newest Go is at least the Go any pkg
release declares. Making Go on `PATH` a prerequisite was the alternative, at the cost of one more prerequisite and the
same version mismatch inside a project.

The agent then merges skipped files, applies a unit's root additions (through the repository's own `go.work` target
when it has one), runs the report's steps in order, and reports, including `pkg version`. The skill drops the versions
table, the templates of Steps 3 and 4, Step 5's hard-coded fetch, and Step 7, which becomes
`pkg docs <module> [topic]` and `pkg docs layout`. broadcast's Usage doesn't show `ProvideLocal`, which Step 7's
backends bullet relies on, so broadcast's README gains it in the second tier; httprouter's and httpserver's cover
`public_endpoint`, and every other module bullet in Step 7 already has its recipe in a Usage section. CLAUDE.md's rule
that a skill is verified by running it still applies to its text; template correctness is now `make check-scaffold`'s.

### 11. Constitution amendments

- **Skills:** a skill's scaffold files come inlined in its SKILL.md or from a released command under `cmd/` that writes
  them, never from files beside SKILL.md, since agents skip referenced files and an installed skill's path differs per
  agent.
- **Commands:** the `cmd/` rule in Decision 2, with its commit scope and Commands row.
- **Documentation:** the outline is what `pkg readme lint` checks and `pkg readme new` writes, as Decision 8 states it;
  command READMEs follow the command outline.
- **Specs:** a command's spec is named after the command.
- **Tooling:** `make lint` also checks the README; `check-scaffold` and `check-readmes` join the root targets; touching
  cmd/pkg's templates adds `make check-scaffold` to the verification chain; a pull request that changes what cmd/pkg's
  generator reads runs `make gowork` (or cmd/pkg's `make generate`) and bumps cmd/pkg.

## Review fixes

Round 1 (2026-12-22), on the tier 1 implementation:

- **Task 7.1, a go.sum missing the module's entry:** `go list -m -e -json` reports the version go.mod requires with no
  error, so docs prints that version (Decision 9 now says so). The pkg spec's scenario "A project that can't resolve
  it" became "A project the go command rejects": a go.mod needing a newer Go under `GOTOOLCHAIN=local` fails with the
  go command's error (TestResolveProjectTheGoCommandRejects).
- **Finding 1, the name rule:** `^[a-z0-9-]+$` accepted `9svc`, whose `.envrc.example` exports `9SVC_PUBLIC_PORT`, which
  a shell rejects, and `-api`, an image name docker rejects. The rule is now `^[a-z]([a-z0-9-]*[a-z0-9])?$` (Decision
  4's Inputs bullet), with a pkg spec scenario refusing `2fa-api` and `api-`, and cases in TestRefusesInvalidInputs.
- **Finding 2, a skip's evidence:** `make check-scaffold` threw away the output of a sibling build that failed, so a
  skip couldn't be told apart from, say, a missing download. It now prints each broken module's build output, indented,
  under the SKIP line, as it does for a FAIL. A skip still doesn't fail the check, even when nothing passes: a break in
  a module every variant uses would otherwise bring back the deadlock Decision 6 avoids.

Round 2 (2026-12-22): task 11.1 now carries the name rule, so the rewritten skill's Step 1 states it as `pkg new`
checks it rather than leaving it to a scratch note.

Tier 2, round 3 (2026-12-22), on the skill rewrite and broadcast's recipe:

- **Step 4, one shell per step:** the report's commands rely on shell state (the fetch's `export GOTOOLCHAIN=local`,
  the smoke test's `bin`), which an agent tool starting a fresh shell per call loses. Step 4 now runs all of a step's
  commands in one shell session, as one script, in the step's `dir`.
- **broadcast's local backend:** the topic said every broadcast reaches the process's own subscribers, but a command
  without `broadcast.ProvideRunner()` calls none; it now says so and shows the runner. broadcast stays at the patch
  this tier bumps it to.
- **Step 2, `--dir`:** `pkg new` resolves `--dir` against the current directory, so a unit's given from a subdirectory
  lands under it. Step 2 and Step 1's table now say to give it from the repository root, or to leave it out for
  `services/<name>` from anywhere.
- **Step 3, root additions:** an addition's `lines` isn't always a line to append; `.golangci.yml`'s is a
  local-prefixes entry. Step 3 now applies each addition as its `note` says, naming that case.

Tier 2, round 4 (2026-12-22), on the skill rewrite:

- **The http-service smoke:** the report lists `serve` in the foreground, so run as one script, round 3's rule, it
  blocks before the curls, and backgrounding it races them and checks no drain. Step 4 now gives the smoke as one
  script in place of the step's commands: build, start `serve` in the background, poll `/healthz` until it answers,
  check the answers, send SIGINT, check `/readyz` answers 503 while draining, and wait for exit 0. It lives in the
  skill's text: changing the report would need a cmd/pkg release.
- **A unit's root files:** the rewrite dropped the old skill's statement that a unit relies on the monorepo root's
  `.go-version`, `mise.toml`, `.golangci.yml` and `make/` files, which the unit's Makefile includes and its tools step
  installs from, and which `pkg new` doesn't write for a unit. Step 2 now names them, and has the agent check for them
  and ask the user when any is missing.

Tier 2, round 5 (2026-12-22), on the skill rewrite:

- **The smoke script's wait:** it polled `/healthz`, which answers once the health server serves, then required
  `/readyz`, which httphealth fails until the public and private servers serve, and those runners start concurrently.
  No lag showed in trials, but the probes are specified that way, so the script now polls `/readyz`.
- **A step's status:** run as one script, a step's status was its last command's, so `make test-short` passing hid
  `make build test` failing. Step 4 now starts each step's script with `set -e`.
- **A unit's skipped file:** `--dir "$(mktemp -d)"` fails for a unit, whose directory must be below a repository root.
  Step 3.1 now keeps it for a standalone scaffold and, for a unit, runs the same command in a new `git init`ed
  temporary directory without `--dir`.

Tier 2 found no recipe gap besides broadcast's `ProvideLocal`: every other module bullet of the old Step 7 prints from
`pkg docs`. The skill's runs with the released pkg needed no pkg fix, so no cmd/pkg patch pull request.

## What happened

Recorded at archive (2026-12-22).

- **Shipped:** tier 1 merged as #164 (13e28a4) and published `cmd/pkg/v0.1.0`, which runs from the proxy as
  `mise exec go@latest -- go run go.saifmahmud.name/pkg/cmd/pkg@latest`. A plain `go run` failed in a shell exporting a
  stale `GOROOT`; `mise exec` sets its own, which bears out Decision 10. Tier 2 (the skill, broadcast 0.5.1's recipe and
  the docs) ships with this archive.
- **Deviations from this design, each in the implementation:**
  - The cli-tool's `AGENTS.md`, `.envrc.example` and `Dockerfile` had no SKILL.md block of their own, so they're
    separate templates carrying the edits the old skill's prose described.
  - `make check-scaffold` takes Go and the linters from `eval "$(mise env -s bash)"` at the repository root rather than
    mise's shims (Decision 6 records why), and requires every released module of the repository, not only those the
    scaffold imports; the fetch downloads about 1.3 GB on a cold cache.
  - The constitution's skill rules about Go templates became rules about a scaffold's templates, inlined or embedded.
  - `pkg new` defaults `--layout` to standalone and `--dir` to the current directory for a standalone scaffold; the
    JSON report always carries its `root` and `command` fields, for the 0.1.0 contract.
  - Task 9.3's release check ran on one commit in a throwaway worktree, per Saif, then removed.
  - The smoke script's readiness poll uses `curl -fs`, not `-fsS`, so failed polls don't print as errors.
- **Review findings not acted on:** `pkg docs` reading the original module when a project replaces it with a fork at a
  version not yet downloaded; pinning one pkg version for a whole scaffolding session; checking that a monorepo's root
  `mise.toml` and make files work with a unit, beyond their presence. Each is a rare case the scaffold's gates or the
  report already surface.
- **Follow-ups left open:**
  - A weekly run of the scaffold against published releases, covering its vulnerability scan and tidiness (Non-Goals).
  - Install the skill from main (`npx skills add sikhlana/pkg --skill create-go-project`) and scaffold once through a
    real agent.
  - Parked: generators for an existing scaffold (`pkg add`) and upgrading a scaffold's pins.

## Risks / Trade-offs

- [The workspace fetch may not resolve as Decision 6 expects] → task 1.1's spike, on an empty `GOMODCACHE`, settles it
  before anything depends on it.
- [The first tier of a breaking change skips the scaffold check] → per Saif, the skip names the sibling and the next
  tier carries any template fix. Between the two releases, a fresh scaffold fetching `@latest` can be broken too, as it
  can today; ship the tiers back to back.
- [gorelease or the licence pass may reject a `package main` module] → tier 1 runs the release tool's `check` locally
  against `origin/main` before the pull request.
- [Every module's `make lint` now compiles cmd/pkg] → seconds on the first run, cached after; a broken cmd/pkg fails
  every lint job, as its own jobs would first.
- [The scaffold's vulnerabilities and tidiness aren't checked in CI] → the skill's gates check both at scaffold time;
  a weekly run is a follow-up.
- [The README check flags a valid README] → the rules are written to the 60 READMEs as they are, and
  `make check-readmes` runs over all of them before the first pull request.
- [A pull request changes what the generator reads without regenerating] → `make check-generated` fails, naming the
  file.
- [cmd/pkg bumps in pull requests about something else, and two in flight conflict on its VERSION] → accepted
  (Decision 7); release check catches a reused tag.
- [A release breaks the flags or report old skill copies use] → the compatibility test in Decision 4.
- [Old installed copies of the skill] → they don't call pkg and keep using their inlined templates until reinstalled.
- [Someone runs an old `go install`ed pkg] → the skill always runs `@latest`, and pkg's README says to.

## Migration Plan

1. **Tier 1 pull request:** the constitution, `AGENTS.md`, the root README (a Commands section, and `pkg readme new` in
   Adding a module), cmd/pkg complete (`new`, `docs`, `readme lint`, `readme new`, the generator), `make/module.mk`,
   the root Makefile (`gowork`, `check-scaffold`, `check-readmes`), `make/check-generated.sh`, `ci.yaml` and the
   README matcher. Merging it publishes `cmd/pkg/v0.1.0`.
2. **Tier 2 pull request,** once `cmd/pkg/v0.1.0` resolves from the proxy: broadcast's README recipe with its patch
   bump, the skill rewrite, `docs/skills.md` and `docs/release.md`; the change is archived on this branch.
3. **A pkg fix found while verifying the skill** ships as its own cmd/pkg patch pull request, released before tier 2
   merges, and the skill's verification runs again against it.
4. **Outside the branch:** Saif's `~/.claude/skills` link follows the checkout. Other installs reinstall once
   (`npx skills add sikhlana/pkg --skill create-go-project`); until then their copy keeps its inlined templates.
5. **Rollback:** reverting the tier 2 pull request restores the inlined skill, which doesn't need pkg; cmd/pkg stays
   released and unused.
