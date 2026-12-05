# Proposal

## Why

The create-go-project skill scaffolds services and CLIs on these modules, but it lives in one person's private agent hub: it reads rule files from `~/.ai`, copies its make includes, CI workflows, Dockerfile and dotfiles from there, and names a private organisation's modules. Nobody else can install it, and it has drifted: its templates were verified against httpserver v0.2.0, its health probes are hand-written 204s that know nothing of the app's servers, and its `internal/api` injects routes into servers from other packages, the pattern add-httprouter rejected. With httphealth and httprouter published, the scaffold can be rebuilt on them and shipped from the repo it scaffolds against.

## What Changes

- **Publish the skill from this repo:** `skills/create-go-project/SKILL.md`, installable with `npx skills add sikhlana/pkg --skill create-go-project`, which discovers skills under `skills/` and copies the skill's directory.
- **Self-contained:** every template the scaffold writes is inlined in `SKILL.md`: the make includes (`make/common.mk`, `make/service.mk`, the monorepo unit `Makefile`), the CI workflows (`ci.yaml`, `pr-title.yaml`, `vulncheck.yaml`), `dependabot.yaml`, `actionlint.yaml`, the Dockerfile, and the baseline dotfiles (`.editorconfig`, `.gitattributes`, `.gitignore`, `.dockerignore`) plus `AGENTS.md` with `CLAUDE.md` linked to it. No reference to `~/.ai` or any other machine-local path remains, and no step depends on a script outside the skill.
- **Private references removed:** the private organisation's module path, its integrations and the steps that reach it are dropped, and so is private-module support: the modules and the scaffold's dependencies are public, so no Git token, `GOPRIVATE` or credential rewrite remains in the Dockerfile, make includes or `.envrc.example`.
- **Servers on httprouter:** each server lives in a package of its own, `internal/public` and `internal/private`, whose `httprouter.ProvideServer` declaration lists the handlers it serves; `internal/app` builds the graph from one function per tier. The hand-built routers and the per-surface route injection (`api.ProvideHandler`, `api.Handler`, `Surface`) go, replaced by the modules' behaviour (problem details, negotiation, validation). The otelhttp middleware on each server stays, as httprouter's README shows, and httprouter names the span after the route.
- **Health on httphealth:** `internal/health` and the health surface are removed. The shared graph lists `httphealth.Module`, `serve` lists `httphealth.ProvideRunner()`, the operator config gains a `health` section, the app's servers get a drain delay through a Provider decoration, and the domain example contributes a readiness check through `httphealth.ProvideCheck`.
- **Current versions and path:** the "verified" table, the module list and every template move to the current module releases under the modules' `go.saifmahmud.name/pkg` path, and the skill is verified by scaffolding both variants into a scratch directory and running the scaffold's own gates and smoke test.
- **Repo rules for `skills/`:** the constitution gains rules for skill directories (not modules: no `go.mod`, no `VERSION`, never released; commit scope; templates inlined), `README.md` lists the skill with its install command, and `CLAUDE.md` points at the directory.
- **Outside the repo, after merge:** the author's local skill link points at this checkout and the hub copy is deleted.

## Capabilities

### New Capabilities

- `go-project-scaffolding`: what the published skill guarantees to whoever installs it: which project variants it scaffolds, that it needs nothing outside itself, that the scaffold pins the modules' current releases, builds, passes its own lint, test and smoke gates, and wires its servers through httprouter and its probes through httphealth.

### Modified Capabilities

None. No module's behaviour changes.

## Impact

- **Modules:** none touched. No `go.mod`, exported API or internals change in any module; no `VERSION` bumps.
- **New directory `skills/create-go-project/`:** `SKILL.md` only. Not a Go module: no `go.mod`, no `VERSION`, outside `go.work`, ignored by release CI, which reads only `go.mod` directories.
- **Repo files:** `openspec/config.yaml` (rules for `skills/`, the commit scope), `README.md` (a Skills section with the install command), `CLAUDE.md` (a row pointing at `skills/`), `docs/skills.md` (why skills are shaped as they are), `openspec/specs/go-project-scaffolding/spec.md` at archive.
- **Consumers of the skill:** scaffolds generated after this change use httprouter and httphealth, and listen on public :8080, internal :8090 and health :9090 as before. Existing projects scaffolded from the old skill are unaffected.
- **Outside the repo:** `~/.claude/skills/create-go-project` is re-pointed at the checkout and `~/.ai/skills/create-go-project` deleted, after merge.
