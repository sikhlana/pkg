# Proposal

## Why

The modules are moving from `github.com/sikhlana/pkg/...` to `go.saifmahmud.name/pkg/...`, whose vanity host is live (`vanity-imports`). The release tool blocks that move in two places. Its repo invariant requires every module's path to be `<repository path>/<dir>` on every pull request, but the rename has to land in four dependency tiers, so old and new paths coexist for a while. And gorelease suggests no version when the base it compares against has a different module path, so `release check` would fail every renamed module. This change teaches the tool about renamed modules; the rename itself comes after it, one pull request per tier.

## What Changes

- **A module may keep its released path.** A library module's path SHALL be `<repository path>/<dir>`, or the path its go.mod declared at its last release. A module that hasn't been renamed yet keeps passing, a renamed one must take `<repository path>/<dir>`, and a module can't move to any third path. A never-released module still needs `<repository path>/<dir>`.
- **Renamed modules are detected from their last release.** A module is renamed when its go.mod at its last release tag declares a different path from its current go.mod.
- **A renamed module's API check runs against no base.** gorelease can't compare across paths (it prints no suggestion), so it validates a renamed module as it would a new one. VERSION still has to be greater than the base branch's VERSION, so a patch bump is enough: semver can't carry meaning across two paths.
- **The summary shows the rename.** A renamed module's row names its last release and the path it was renamed from.
- Left out: renaming the modules (the next change, in tiers), restarting versions at 0.1.0 (tags are per directory, so `<dir>/v0.1.0` already exists), and a temporary second accepted path prefix (rejected for the released-path rule, design.md Decision 2).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `release-ci`: "Repo invariants hold on every pull request" accepts the path a module was last released under as well as `<repository path>/<dir>`; "VERSION meets the minimum set by the exported-API change" no longer applies to a renamed module; a new requirement, "Renamed modules are validated without a base", covers renamed modules and how the summary reports them.

## Impact

- **Library modules:** none touched; no exported API changes.
- **`tools/release`:** internals only (package main and its internal packages, never released). `check` reads each module's go.mod at its last release tag for every module on every pull request, `workspace.Check` takes the released paths it's given instead of requiring `RepoPath/Dir` alone, and `check.Module` gains the rename. `plan`, `publish`, `vulncheck` and the proxy announcement are unchanged: they work from directories and the current path.
- **Docs:** `tools/release/README.md` (the check rules).
- **New dependencies:** none.
- **Release:** nothing is published; the change must merge before the rename's first tier.
