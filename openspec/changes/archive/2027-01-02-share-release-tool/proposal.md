# Proposal

## Why

The release tool gives every module here a version floor from its API diff, a licence check, a tag and a release, but
only this repository can run it: it reads the repository's module path from its own go.mod, requires `tools/release` to
exist in the repository it checks, and names every new version to the public module proxy. A repository built on these
modules, public or private, therefore has to copy the tool and its CI actions and patch them. A copy goes stale: fixes
made here, security fixes to the publish job included, reach it only when someone replays them by hand.

## What Changes

- **The release tool becomes a released command.** `tools/release` moves to `cmd/release`, module path
  `go.saifmahmud.name/pkg/cmd/release`, starting at 0.1.0. Another repository pins it in `mise.toml` like any other Go
  tool, so its CI and its developers run the same version. This repository keeps building it from source, so a pull
  request that changes the tool is checked by its own change.
- **A repository declares its module path** in a committed, one-line `.module-path` file at its root, beside
  `.go-version`. The tool stops reading the path from its own go.mod, and no longer needs to live in the repository it
  checks.
- **Private repositories are never announced.** `publish` asks GitHub whether the repository is private, and requests
  new versions from the module proxy only when it's public. Releases and tags are created either way.
- **The licence pass covers the tools a repository has.** It classifies every module directly under `tools/`, if there
  are any, instead of always classifying `tools/release`.
- **The `mise-tools` action works from other repositories.** It stops calling this repository's Makefile, so
  `uses: sikhlana/pkg/.github/actions/mise-tools@<sha>` needs only the caller's `mise.toml` and `.go-version`, and it
  fails when the job wouldn't run the Go those pin. A new
  `private-modules` input, off by default, lets a job resolve the calling repository's private modules with its own
  token.
- **The tool follows the rules of a released command:** every change to it bumps its `VERSION`, and its dependencies are
  bumped by hand as the library modules' are, no longer by Dependabot. Its tests, lint and scans run when a pull request
  selects it, rather than on every pull request.
- **Constitution:** the commit types and scopes, the `tools/` rule and the module path rule stop naming
  `tools/release`.

## Capabilities

### New Capabilities

- `release`: what the released command guarantees to a repository that runs it: it runs from the module proxy, works in
  any repository with this layout from the module path that repository declares, and never announces a private
  repository's versions.
- `ci-tool-setup`: what the shared `mise-tools` action guarantees to a calling workflow: the tools the caller pins, with
  no other file of this repository's, and private module access only when it's asked for.

### Modified Capabilities

- `release-ci`: the release tool is checked, scanned and released as a library module rather than as tooling; the
  licence check covers every tool under `tools/`; only a public repository's versions are announced to the module proxy.

## Impact

- `cmd/release` (new, 0.1.0): a command, `package main`, moved from `tools/release`. It has no exported API, no fx
  Module, no Config and no runner for a consumer to import: its command tree moves from `cmd/` to `internal/cmd`, so
  nothing in it can be imported. Its commands, flags and `RELEASE_*` settings don't change.
- No library module changes: no exported API, no internals, no `VERSION` bump. `cmd/pkg` doesn't change either, since
  its baked module index leaves commands out.
- Repository: `.module-path` (new), `go.work`, the root `Makefile`, `mise.toml` (a comment), `openspec/config.yaml`,
  `README.md`, `AGENTS.md`, `docs/release.md`.
- CI: both composite actions, `ci.yaml` (the `tools-release` job goes; the test job installs gorelease for
  `cmd/release`) and `dependabot.yaml` (the gomod entry goes). `release.yaml` and `vulncheck.yaml` don't change.
- Dependencies: none added, removed or bumped.
- Other repositories: nothing changes until one pins the command. Moving a repository off a copy of the tool is a change
  in that repository.
