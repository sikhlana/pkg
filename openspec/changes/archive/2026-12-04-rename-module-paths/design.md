# Design

## Context

See proposal.md for why. The release tool (`docs/release.md`, "Renamed modules keep their old path until their tier") lets a module keep the path it was last released under, takes the repository path from `tools/release/go.mod`, and validates a renamed module with gorelease against `none`, so its floor is "VERSION above the base branch's". Lint, test and gorelease build each module with `GOWORK=off`, so every go.mod must require published versions of its siblings. The modules fall into four dependency tiers, computed from their go.mod requirements (test dependencies included); no module depends on another in its own tier.

## Goals / Non-Goals

**Goals:**
- Every tier's pull request passes CI on its own, with renamed and unrenamed modules side by side.
- After tier 4, nothing in the repo outside history (archives, git log) names `github.com/sikhlana/pkg` as a module path.

**Non-Goals:**
- Retracting or deprecating old-path versions.
- Updating consumers outside the repo (Saif's services, the `create-go-project` skill, the agent hub).

## Decisions

### 1. Build the whole rename once, then replay it per tier

On a working branch, rename everything with `go.work` active, which resolves the new paths to the local directories whatever their required versions, and run every module's tests there. Commit it as one commit per tier, so each tier replays cleanly; the repo-wide files of Decision 4 are edited on the tier 1 and tier 4 branches themselves. Each tier's pull request then branches from `origin/main` and cherry-picks its tier's commit. Once the previous tier is published, it runs `go mod tidy` with `GOWORK=off` to write the real `go.sum` entries for the new-path siblings.

- *Rejected: renaming each tier from scratch when its turn comes.* It repeats the mechanical work four times, and a mistake in tier 3 would show up only after tiers 1 and 2 have shipped.
- *Rejected: one pull request.* Tier 2's go.mod would require tier 1's new-path versions before they exist, so `GOWORK=off` lint, test and gorelease fail.

### 2. go.mod through the go toolchain, imports by their quoted prefix

Per module: `go mod edit -module go.saifmahmud.name/pkg/<dir>`, then rewrite the quoted import prefix `"github.com/sikhlana/pkg/` to `"go.saifmahmud.name/pkg/` in `.go` files only (no Go tool rewrites import paths across a module), then `golangci-lint run --fix` for import grouping. The quote anchors the match to import strings and string literals naming a package, and those literals are meant to move too: httphealth's `instrumentation` constant, its OpenTelemetry scope name, takes the new path. Repository URLs don't match the quoted prefix (`"https://github.com/sikhlana/pkg/actions/..."`) and stay. Places the rewrite can't reach are edited by hand: cli's ldflags examples (`buildinfo.go`'s comment, the README block), `workspace.go`'s `RepoPath` doc example, and the `go_package` option in httpvalidation's test `.proto`.

The protobuf fixture `http/httpvalidation/protobuf/messages_test.go` is regenerated, never edited: its raw descriptor stores `go_package` behind a length byte (0x42, 66 characters for the old path), and the new prefix is one character shorter, so a text edit corrupts it. `go generate ./...` in that package runs `buf generate` with the local `protoc-gen-go`. Neither tool is pinned in the repo, so it uses the protoc-gen-go version the file's header names (v1.36.12), keeping the diff to the path. Requirements change with `go mod edit -droprequire` and `-require`, never by hand. `go generate ./...` regenerates `tools/release`'s mocks, whose headers name the source package. Prose (READMEs, docs, the constitution) is edited by hand, because some of it names the old path on purpose (the vanity docs, `docs/release.md`, release-ci's scenarios and archived changes).

### 3. Versions: next minor above VERSION when the tier lands

Each module bumps to the next minor above its VERSION on `origin/main` when its tier's pull request opens, not a number fixed now, since other pull requests can bump a module between tiers. At planning time that's: cli 0.5.0, configvalidator 0.3.0, configvalue 0.2.0, httpproblem 0.2.0, kernelrun 0.5.0, log 0.4.0, urlmask 0.2.0; configloader 0.4.0, httpnegotiation 0.3.0, httpvalidation 0.3.0, kernel 0.5.0, tlsconfig 0.3.0; httpclient 0.2.0, httpserver 0.7.0, telemetry 0.5.0; httphealth 0.2.0, httprestclient 0.4.0, httprouter 0.9.0.

### 4. Repo-wide files move with tier 1, the vanity doc with tier 4

Tier 1 moves `tools/release/go.mod`, and with it the repository path, so the constitution's repo line, the root README and `.golangci.yml` move with it too. `goimports.local-prefixes` lists both prefixes from tier 1 until tier 4, so unrenamed modules' sibling imports keep their grouping. `docs/vanity-imports.md` changes in tier 4: "is to be" becomes "is", and its `go mod download` check names a renamed version that resolves (`kernel@v0.5.0`).

### 5. One change, archived with tier 4

Tiers 1 to 3 open with their own tasks ticked and later tiers' tasks open, so they don't archive. Tier 4 ticks the rest, records what happened in this design and archives on its branch.

## Risks / Trade-offs

- [A consumer mixes old- and new-path modules] → They're distinct modules to the go command, so types from `github.com/sikhlana/pkg/log` and `go.saifmahmud.name/pkg/log` don't match. Consumers switch in one go after tier 4, not tier by tier.
- [Between tiers, old-path versions of higher tiers still require old-path siblings] → That's consistent: every published old-path version keeps working as it did.
- [The proxy hasn't seen a new-path version when the next tier runs `go mod tidy`] → `publish` announces each new version to proxy.golang.org; if it lags, wait or retry the tidy.
- [Cloudflare caches the vanity host's answers] → They're the same for every path and don't change in this change.

## Migration Plan

1. Merge tier 1; confirm its releases at the new path (`go list -m go.saifmahmud.name/pkg/log@latest` with `GOWORK=off` from outside the repo).
2. Tiers 2, 3 and 4 the same way, each after the previous tier's releases resolve.
3. After tier 4, outside this change: run the vanity doc's `go mod download` check, check pkg.go.dev's source links, move Saif's services to the new paths, including the `-ldflags -X` cli flags in their Makefiles and Dockerfiles, and update the `create-go-project` skill (its build flags too) and the hub's Go notes.
4. Rollback: a tier can't be unpublished. A broken tier is fixed forward with a patch at the new path; old-path versions are untouched.

## Review fixes

Planning review, 2026-12-04:
1. The httpvalidation protobuf fixture is regenerated, not rewritten (Decision 2; tasks 1.1, 1.3 and 3.2; the tasks preamble now lists both generated files).
2. cli's `-ldflags -X` symbol paths change silently for consumers: a BREAKING bullet in proposal.md, the README block and `buildinfo.go` comment edited by hand in tier 1 (tasks 1.1 and 1.3), and services' and the skill's build flags named in the follow-ups (Migration Plan step 3, tasks' Workflow follow-up).
3. httphealth's instrumentation scope name moves with the path: a line in proposal.md's Impact, and Decision 2 says package-naming literals move on purpose. No spec states it, so `skip_specs` stands.
4. The final grep (task 5.5), like task 1.1's, is a plain fixed-string match on `github.com/sikhlana/pkg`, so it also catches placeholders such as `github.com/sikhlana/pkg/<dir>`. Excluding `tools/release/vulncheck/helpers_test.go` is what keeps the one repository URL (`…/actions/runs/42`) out; a regex tried in the first round of fixes matched that URL anyway and missed the placeholders. `workspace.go`'s `RepoPath` doc example moves with tier 1 (task 1.1).

## What happened

Applied 2026-12-04: tier 1 as #68, tier 2 as #69, tier 3 as #70, tier 4 on this branch. Every version matched Decision 3's planning-time numbers.
1. Decision 1's premise was wrong: go.work does not cover a workspace module required at an unpublished version. Once a build loads a package from a module outside the workspace, the go command reads the go.mod of every required version, workspace modules included, so the working branch failed with `unknown revision` on the new-path versions. An unversioned `replace` of a workspace module is rejected; the working branch's go.work carried one versioned `replace <path> v<version> => ./<dir>` per module, never committed. Tier branches tidy against published versions and needed nothing.
2. Module READMEs have no Install line. Their old-path references were the Usage examples' import blocks (cli, kernel, kernelrun, log), moved by the same quoted-prefix rewrite.
3. httprouter required httpserver v0.5.0 at the old path; v0.7.0 is the only version at the new one, so tier 4 also takes httpserver v0.6.0's changes (drain delay, readiness, the running group). The workspace already tested httprouter against them, and tidy changed no other requirement.
4. The proxy served tier 1's new-path tags only after more than an hour (`publish`'s announcement got `unknown revision`); tiers 2 and 3 resolved immediately.
5. `docs/vanity-imports.md`'s `go mod download` check against `kernel@v0.5.0` succeeds with `Origin.URL` `https://github.com/sikhlana/pkg`. The go.work lesson in item 1 is kept in `docs/release.md`, under "Renamed modules keep their old path until their tier".

Open follow-ups, outside this repo (Migration Plan step 3): check pkg.go.dev's source links for the new paths; move Saif's services, including their `-ldflags -X` cli flags; update the `create-go-project` skill and the hub's Go notes; unblock `publish-create-go-project`.

Noted, not acted on: between tiers 1 and 4, unrenamed modules resolve tier 1 at the old path from the proxy even with `go.work` active, so local tier 1 edits don't reach their tests until they're renamed. It matters only if tier 1 code changes mid-rename.

