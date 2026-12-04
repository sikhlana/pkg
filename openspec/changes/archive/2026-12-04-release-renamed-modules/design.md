# Design

## Context

See proposal.md for why. In `tools/release` today:
- `workspace.Check` (pure, no git) reports every repo invariant, including `checkPath`: a module's path must be `RepoPath + "/" + Dir`, where `RepoPath` comes from `tools/release/go.mod`.
- `check.Run` adds those problems to the per-module checks, which it runs only for changed modules (`plan.Changed`).
- `checker.lastRelease` lists the tags under a module's directory prefix and keeps the versions whose major its current path takes.
- `checker.apiMinimum` runs gorelease with `-base=<last release>`, or `none` when there isn't one, and fails the module when gorelease suggests no version.

A spike (`.scratch/2026-12-04-rename-release-tool/findings/01`) renamed `url/urlmask` in a local clone and ran the pinned gorelease. Both `-base=github.com/sikhlana/pkg/url/urlmask@v0.1.1` and `-base=v0.1.1` printed package diffs only, with no summary or suggestion, and exited 0. gorelease's `canVerifyReleaseVersion` returns false when the base and release paths differ by more than a major suffix. In the same clone, `-base=none` printed `# summary` and `Suggested version: v0.1.0 (with tag url/urlmask/v0.1.0)` and exited 0, without complaining about the old-path tags the new path resolves to (`findings/02`).

The rename that follows this change lands in four tiers, leaf modules first, because lint, test and gorelease run with `GOWORK=off` and a go.mod can only require siblings already published at the new path.

## Goals / Non-Goals

**Goals:**
- Every rename tier's pull request passes `release check` with renamed and not-yet-renamed modules side by side.
- A renamed module gets a meaningful check instead of "suggested no version".

**Non-Goals:**
- Renaming any module, or `tools/release`'s own module path: that's the first rename tier.
- Changing `plan`, `publish`, `vulncheck` or the proxy announcement.
- Paths past v1 or with `/vN` suffixes: every module is v0, and the rules here don't change how majors are handled.

## Decisions

### 1. A rename is detected from go.mod at the last release tag

For each module with a release, read `<dir>/go.mod` at its last release tag (`Repo.FileAt(ctx, tag, m.File(GoModFile))`, then `modfile.ModulePath`). The module is renamed when that path differs from the current `m.Path`.

- *Rejected: comparing with go.mod on the base branch.* Between tiers, main already holds renamed-but-unreleased paths for a moment. The last release is what consumers import, so it's what "renamed" has to mean.
- *Rejected: a list of renamed modules in config.* It would be one more thing to keep in step with go.mod files that already say it.

### 2. The path rule accepts the released path

A module's path is valid when it's `RepoPath/Dir`, or the path from Decision 1 (its last release). A module with no release still needs `RepoPath/Dir`. `check.Run` looks up the released path of every workspace module, not only the changed ones, because the invariant covers every module on every pull request. It passes a map from directory to released path into `workspace.Check`, which stays free of git. `checkPath` (`workspace/check.go`) is the only rule that widens, and `Workspace.Check` has a single non-test caller, `check.Run` (`check/check.go`), so the new signature touches only it and the workspace tests that call `Check()`. No file under `.github/` names `github.com/sikhlana/pkg` (the repo has no Makefile or `mise.toml`), so moving `RepoPath` in tier 1 needs no CI edits. That's 18 tag lists and 18 file reads per pull request, each a local git call.

- *Rejected: a temporary second accepted prefix* (a constant naming `github.com/sikhlana/pkg`, deleted after the last tier). It's less code now, but it's a migration switch someone has to remember to remove, and it would also let a new module take the old prefix. Saif chose the released-path rule.
- *Rejected: moving the path check into `check` outright.* Passing the released paths in keeps every invariant in one place and keeps `workspace` testable without git.

### 3. A renamed module is validated against no base

For a renamed module, `apiMinimum` sets the base to `gorelease.BaseNone` and leaves `since` empty, so no message says "since v0.3.0". gorelease then validates it as a module with no release (`findings/02`), which still catches an unpublished sibling version or an invalid go.mod. Nothing else in `apiMinimum` changes or needs a special case:
- the suggestion against `none` is always `v0.1.0`, and VERSION must already be greater than the base branch's VERSION, which is at least the last release, so the "below the suggestion" case can't fire;
- the incompatible-change case can't fire either, because gorelease reports nothing incompatible against `none`.

So the floor is the existing rule: VERSION greater than on the base branch, and a patch bump is enough.

- *Rejected: `-base=<old path>@<tag>`.* gorelease compares the packages but suggests no version (Context), so the floor would have nothing to stand on, and the diff alone doesn't decide anything for a v0 module.
- *Rejected: requiring a minor bump on rename.* At a new path there's no earlier version for semver to compare against, so the bump size would carry no meaning, only ceremony.
- *Rejected: restarting at 0.1.0.* Tags are per directory: `url/urlmask/v0.1.0` exists, the go command would resolve `go.saifmahmud.name/pkg/url/urlmask@v0.1.0` to that old commit, and `release check` already refuses a used tag.

### 4. The summary shows the rename

`check.Module` gains `RenamedFrom` (the released path, empty when not renamed). The Base column reads `0.3.0 (renamed from github.com/sikhlana/pkg/log)`, and `APIBase` is `none`.

## Risks / Trade-offs

- [A module can keep its old path forever] → It's allowed by design. It can't move to a third path, and the rename's tier PRs finish the job. After the last tier, the allowance never triggers.
- [A renamed module's API diff isn't shown] → For v0 modules nothing in that diff could fail the check anyway. The rename PRs change only paths and imports, which review covers.
- [Old tags show up under the new path in direct listings] → With `GOPROXY=direct`, `go.saifmahmud.name/pkg/url/urlmask` lists `v0.1.0` and `v0.1.1`, and fetching them fails because their go.mod declares the old path. `@latest` still picks the new release, and proxy.golang.org lists only versions it could fetch. Noted; no retractions or tooling.
- [Extra git calls on every pull request] → They're local and cheap. `parallel.Map` already bounds per-module work, and the lookup can share it.

## Migration Plan

1. Merge this change. Nothing behaves differently until a module's path changes.
2. The rename change follows, one pull request per tier. Tier 1 also changes `tools/release/go.mod`'s module path, which moves `RepoPath`.
3. Rollback: revert this change. No rename tier may have merged by then, or its modules would fail the path rule.

## Review fixes

- Finding 4, fixed: `Run`'s doc comment (`tools/release/check/check.go`) now says a failed release lookup stops the run before any module is checked. Doc only; no behaviour change.
- Finding 1, declined: a renamed module could pass below its last release only if the base branch's VERSION were missing or invalid, which needs CI bypassed, since every PR must carry a valid VERSION in every module before it can merge behind `CI OK`.
- Finding 2, declined: the Base column shows LastRelease while the bump is checked against BaseVersion, but they differ only while main holds an unpublished renamed module, and `publish` runs on every push to main; the spec asks for the last release.
- Finding 3, declined: against `none`, gorelease never reports a renamed v1+ module's breaking changes, but every module is v0 and the Non-Goals exclude majors, so a guard would defend an unreachable state.

## What actually happened

- Implemented as designed. One deviation: `check.Module` gained `LastRelease` beside `RenamedFrom`, so the summary row can show the last release without reusing `BaseVersion`. `check/export_test.go` exposes the lookup to the tests as `Released`.
- Task 5.2 re-ran the spike against the built tool: `url/urlmask` renamed in a local clone passed as `0.1.1 (renamed from github.com/sikhlana/pkg/url/urlmask)` at `0.1.2`, with the API comparison against `none` (`.scratch/2026-12-04-rename-release-tool/runs/20261204T203817-release-check-renamed.txt`).
- Review fixes are listed above. Durable rationale went to `docs/release.md`, "Renamed modules keep their old path until their tier".
- Follow-up: the rename itself, one pull request per dependency tier, starting with tier 1 and `tools/release/go.mod`.
