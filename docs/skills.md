# Skills

`skills/` holds agent skills that build on the modules, such as [create-go-project](../skills/create-go-project/SKILL.md), which scaffolds a Go service or CLI through the [pkg](../cmd/pkg/README.md) command. The [README](../README.md#skills) lists them with the install command. This page says why they're shaped the way they are. The full discussion is in the archived [publish-create-go-project](../openspec/changes/archive/2026-12-05-publish-create-go-project/design.md) and [add-pkg-command](../openspec/changes/archive/2026-12-22-add-pkg-command/design.md) changes.

## Why skills/

The [skills CLI](https://github.com/vercel-labs/skills) searches `skills/` first, so `npx skills add sikhlana/pkg --skill create-go-project` finds a skill there with no manifest, for Claude Code and every other agent the CLI installs into. It sits beside `tools/`, `docs/` and `openspec/`, outside `go.work`; release CI reads only directories with a `go.mod`, so it never sees a skill.

Two places were rejected. `.claude/skills/` is searched too, but would load the skill into every Claude Code session opened in this repository and reads as Claude-only. A Claude Code plugin manifest adds a file for no install path the CLI doesn't already cover. The repository root is for a repository holding a single skill.

## Why a released command writes the scaffold

The skill doesn't carry the scaffold's files: [pkg](../cmd/pkg/README.md), a command released from this repository, writes them with `pkg new`, from templates embedded in its newest release, and the skill gathers the inputs, runs it, merges what it skipped and runs the steps it reports. A skill's text is what an agent reads, and inlined templates put every file into the agent's context, to be typed back out, copying errors included. Their pinned module versions went stale between skill updates, an installed copy kept the templates it was installed with, and the only check on them was someone scaffolding by hand. A release holds templates that CI builds and tests against the modules' sources on every pull request (see [release.md](./release.md#the-scaffold-is-built-against-the-modules-sources-on-every-pull-request)), and the skill always runs `@latest`, so an old install scaffolds with current templates. The modules a scaffold uses resolve at their newest release when it's fetched; the Go and tool versions are the ones this repository pinned when the command was released. `pkg docs` serves each module's recipes at the version the project pins, read from the Go module cache, so extending a scaffold needs no copy of them either.

The alternatives each kept a problem:

- **Inlined templates,** as the skill had them: the context cost, the stale pins and copies, and checking by hand.
- **Template files beside `SKILL.md`:** agents follow inline text and skip or improvise referenced files, an installed skill's directory differs per agent, and the agent still types every file.
- **A command that prints the templates for the agent to write,** as `openspec instructions` prints instructions: it keeps the typing and its errors.
- **A shallow clone of main,** read in memory or cached: it downloads the whole repository to read a few templates, its VERSION files can lead their tags, its template format can drift from the binary reading it, it trusts TLS rather than module checksums, and the cache needs locking and pruning written by hand. The Go module cache is already checksummed, locked and offline.
- **Templates assembled from fragments in each module's README:** the files that matter most are where modules meet, which fragments can't build without a skeleton and an engine to fill it, and the library READMEs would have to teach one scaffold's layout.
- **Prebuilt binaries on GitHub releases:** the repository's latest release is whichever module published last, so asking for the latest binary gets the wrong release.

The command's contract with the skill, its flags, `docs` arguments and JSON report fields, only grows, since every installed copy of the skill runs the newest release; a test runs the first release's invocations against every later one. The full discussion is in the archived [add-pkg-command](../openspec/changes/archive/2026-12-22-add-pkg-command/design.md) change.

## Why each server lives in its own package

The scaffold gives each server a package of its own, `internal/public` and `internal/private`, holding the server's name, its config section, its default port, its middleware and its `httprouter.ProvideServer` call, which lists every handler the server serves. That's how the modules' READMEs shape a module that serves HTTP: it owns its server. A handler package exports a constructor returning an `httprouter.Handler` and keeps only its own bindings in its `Module`; the server package that serves it lists the constructor. That's the decision add-httprouter made for the module: routes declared with their server rather than injected into it from any package through a group, where a route on the wrong server, the public one for an internal endpoint, is one misplaced line away and invisible from the server's side. Because a server package imports the handler packages it serves, it sits in the service tier.

An umbrella package declaring every server, so one file lists every route, was dropped: the modules don't shape a server that way, and it makes one package depend on every handler package of every server.
