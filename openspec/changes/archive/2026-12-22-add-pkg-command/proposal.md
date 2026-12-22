# Proposal

## Why

The create-go-project skill inlines every file a scaffold has: its SKILL.md is about 2,700 lines, 80% of them templates
the agent reads and then types back out as some 57 file writes. Its pinned module versions go stale between releases
(three of its seven commits refreshed them), an installed copy keeps the templates it was installed with, and the
templates are verified only when someone scaffolds by hand. A released command that writes the scaffold itself, checked
in CI against the modules' sources, takes the templates out of the agent's context and out of reach of drift, and gives
agents version-exact module recipes long after the scaffold is written.

## What Changes

- New command module `cmd/pkg` at 0.1.0, module path `go.saifmahmud.name/pkg/cmd/pkg`, run as
  `go run go.saifmahmud.name/pkg/cmd/pkg@latest <command>`:
  - **`pkg new`** writes a scaffold, an HTTP service or a command-line tool, as its own repository or as a unit in a
    monorepo, from templates embedded in the binary. It refuses invalid inputs before writing anything, never
    overwrites a file, and reports what it wrote, what it skipped for the agent to merge, the lines a monorepo unit
    adds to the repository's root files, and the fetch, gate and smoke steps for that scaffold.
  - **Versions:** a scaffold resolves this repository's modules at their newest release when it's fetched. The Go
    version and the golangci-lint, modernize, mockgen and govulncheck versions it pins are this repository's own
    `.go-version` and `mise.toml` pins, baked in when the command is released.
  - **`pkg docs <module> [topic]`** prints a module's README Usage section, or one topic subsection of it, read from
    the Go module cache at the version the current project requires, or at the newest release outside one, with a note
    on where that wiring goes in a scaffolded project; `pkg docs layout` prints the scaffold's layout and how to extend
    it. Without a module, it lists the modules from an index `make gowork` regenerates and the release embeds.
  - **`pkg readme lint`** checks module READMEs against the README outline and reports each departure against its
    line. Every module's `make lint` runs it from source, so the checker and `pkg docs` always read a README the same
    way. **`pkg readme new`** writes a README skeleton from the same outline.
- **README outline:** the outline the constitution already describes, which all 60 READMEs follow, becomes a checked
  rule with `pkg readme new` as its template. Topic subsections may sit anywhere under Usage, so no README moves.
  Command modules get an outline of their own.
- **create-go-project:** the skill drops its inlined templates, versions table and extend recipes. It gathers inputs,
  runs `pkg new`, merges what the command skipped, runs the steps it printed and reports; for extending, it points at
  `pkg docs`.
- **CI:** every pull request renders each variant and layout `pkg new` offers and runs the scaffold's generate, lint,
  build and test targets against the modules' sources, so a module change that breaks a template fails its own pull
  request. While the first tier of a breaking change leaves a sibling unbuildable from source, the check skips, naming
  it. The values `cmd/pkg` bakes in must match `.go-version`, `mise.toml`, `go.work` and the READMEs.
- **Constitution:** a `cmd/` rule for released commands; the skills rule stops requiring a scaffold's files inlined in
  SKILL.md when a released command writes them; the documentation rules point at the README template and its checker.

## Capabilities

### New Capabilities

- `pkg`: what the command guarantees: writing a scaffold without overwriting anything, reporting what's left to do,
  serving module recipes at the project's version, and checking READMEs against the outline.

### Modified Capabilities

- `go-project-scaffolding`: a scaffold's files come from the released command rather than the skill's text; a scaffold
  pins modules resolved when it's fetched and the tool versions of the command's release; a skill installed before a
  template change still scaffolds with the current templates.
- `release-ci`: commands under `cmd/` count as library modules; pull requests verify the scaffold against the modules'
  sources, check `cmd/pkg`'s baked values against their sources, and fail when a README breaks its outline.

## Impact

- `cmd/pkg` (new, 0.1.0): a command, `package main`, with no exported API, no fx Module, no Config and no runner.
  Release CI treats it as it treats a library module: VERSION, tag, API floor, licence and vulnerability checks.
- `broadcast`: its README's Usage gains the `ProvideLocal` recipe the skill's Step 7 relies on; a README-only patch
  bump, with no exported API or behaviour change. Every other module bullet in Step 7 already has its recipe in a Usage
  section, and all 60 READMEs already pass the outline as design Decision 8 writes it.
- No library module's exported API or behaviour changes. Later pull requests that add or remove a module, edit a
  README's overview, or change `.go-version` or the four tool pins also regenerate and bump `cmd/pkg` (design,
  Decision 7).
- `skills/create-go-project`: rewritten around `pkg new` and `pkg docs`.
- Repository: `openspec/config.yaml`, `make/module.mk` (lint runs the README check), the root `Makefile` and
  `make/check-generated.sh` (the scaffold check and the baked pins), `.github/workflows/ci.yaml` (a scaffold job under
  the CI OK aggregator), `go.work` (`make gowork`), `README.md` (a Commands section, and the README template in Adding a
  module), `AGENTS.md`, `docs/skills.md` and `docs/release.md`.
- New dependencies, in `cmd/pkg` only: goldmark for parsing READMEs, golang.org/x/mod for module paths and `go.work`,
  and go-toml for reading `mise.toml` at generate time. Its commands are built on this repository's `cli` module.
  Module downloads go through the host's `go` command.
- Repository, also: the root `Makefile`'s `gowork` target regenerates `cmd/pkg`'s module index, and
  `.github/matchers` gains a matcher for README problems.
