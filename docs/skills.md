# Skills

`skills/` holds agent skills that build on the modules, such as [create-go-project](../skills/create-go-project/SKILL.md), which scaffolds a Go service or CLI. The [README](../README.md#skills) lists them with the install command. This page says why they're shaped the way they are. The full discussion is in the archived [publish-create-go-project](../openspec/changes/archive/2026-12-05-publish-create-go-project/design.md) change.

## Why skills/

The [skills CLI](https://github.com/vercel-labs/skills) searches `skills/` first, so `npx skills add sikhlana/pkg --skill create-go-project` finds a skill there with no manifest, for Claude Code and every other agent the CLI installs into. It sits beside `tools/`, `docs/` and `openspec/`, outside `go.work`; release CI reads only directories with a `go.mod`, so it never sees a skill.

Two places were rejected. `.claude/skills/` is searched too, but would load the skill into every Claude Code session opened in this repository and reads as Claude-only. A Claude Code plugin manifest adds a file for no install path the CLI doesn't already cover. The repository root is for a repository holding a single skill.

## Why every template is inlined

Every file a skill has an agent write is a fenced block in its `SKILL.md`, the Go files and the make includes, CI workflows, Dockerfile and dotfiles alike. Agents follow inline text and skip or improvise referenced files, and an installed skill's directory differs per agent, so "copy `templates/x` from beside this file" isn't something every agent can do. The cost is a long `SKILL.md`, loaded only when scaffolding and ordered the way the agent writes the files, so it reads top to bottom once.

The inlined copies were taken from the author's own templates when the skill was published and are now the reference for scaffolds; they aren't kept in step with those templates. A module release that breaks a template between skill updates is caught at scaffold time: the skill resolves current versions, and tells the agent to fix the template and say which one drifted.

## Why each server lives in its own package

The scaffold gives each server a package of its own, `internal/public` and `internal/private`, holding the server's name, its config section, its default port, its middleware and its `httprouter.ProvideServer` call, which lists every handler the server serves. That's how the modules' READMEs shape a module that serves HTTP: it owns its server. A handler package exports a constructor returning an `httprouter.Handler` and keeps only its own bindings in its `Module`; the server package that serves it lists the constructor. That's the decision add-httprouter made for the module: routes declared with their server rather than injected into it from any package through a group, where a route on the wrong server, the public one for an internal endpoint, is one misplaced line away and invisible from the server's side. Because a server package imports the handler packages it serves, it sits in the service tier.

An umbrella package declaring every server, so one file lists every route, was dropped: the modules don't shape a server that way, and it makes one package depend on every handler package of every server.
