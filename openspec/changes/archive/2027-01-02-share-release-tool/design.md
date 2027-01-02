# Design

## Context

See proposal.md for why. Three things tie the tool to this repository today:

- `workspace.Load` takes the repository's module path from `tools/release/go.mod` by cutting `/tools/release` off it, and
  fails when that file is missing. `check` uses the path for the module path rule, and to leave the repository's own
  modules out of the licence pass.
- The licence pass always adds `tools/release` as a target.
- `publish` requests every version it creates from proxy.golang.org.

In CI, the `mise-tools` composite action calls two targets in the root `Makefile`, and `release-tool` builds the tool from
`tools/release` and calls `mise-tools` by a `./` path. GitHub resolves `./` against the calling workflow's checkout, not
the action's repository, so neither works when another repository calls it.

Everything else the tool assumes is the layout: `go.work`, `.go-version`, `mise.toml`, a `VERSION`, README and Makefile per
module, `make/module.mk`, and `tools/` for tooling. A repository of library modules set up like this one shares it. A
service `pkg new` writes doesn't: it has no `VERSION`, and its Makefile includes other files than `make/module.mk`.

## Goals / Non-Goals

**Goals:**

- One copy of the tool, which another repository pins and upgrades like any other tool, in CI and locally.
- A private repository can publish without naming its modules to a public service.

**Non-Goals:**

- Repositories with another layout: a module at the root, no `go.work`, or modules without `VERSION` files. None needs it
  yet, and each would add a setting to every rule it touches. That rules out a monorepo whose `go.work` also lists
  services, since `check` would fail each of them.
- Announcing a private repository's versions to a private module proxy. `RELEASE_PROXY_BASE_URL` has no effect there.
- `private-modules` on a self-hosted runner that outlives its job (Decision 6).
- Releasing binaries, images or charts. The tool releases Go modules; a program's artefacts stay with goreleaser.
- A configurable licence list, and a licence exemption for private dependencies from a second private repository. The
  first repository that needs one adds it.
- GitHub Enterprise Server. The GitHub client talks to github.com only.
- Sharing whole workflows. A reusable workflow would need GitHub's `$/` references to reach these actions, and the
  actionlint this repository pins (v1.7.12, the latest) rejects them in a workflow.

## Decisions

### 1. The tool is a released command, `cmd/release`

It moves to `cmd/release` with a `VERSION` of 0.1.0 and joins `go.work`. Another repository adds one line to `mise.toml`,
`"go:go.saifmahmud.name/pkg/cmd/release" = "v<version>"`, and its CI jobs and its make targets run that version. The
go command verifies the download against the public checksum database, and `plan` already scans a `go:` tool whose pin
changes.

This reverses the rule that the tool is never released. That rule held while this repository was its only user.

Alternatives:

- *An action that builds the tool from the source it ships with.* A composite action's checkout holds the whole
  repository, so one commit SHA could pin both, with nothing released. But local targets (`go.work` generation, listing
  the tools to scan, a local `check`) would need a second pin that could drift from the first, and there'd be no version
  or release notes to read before an upgrade.
- *A subcommand of `cmd/pkg`.* It would bring fx, go-github and resty into a command people run with `go run …@latest`.
- *A pseudo-version of an unreleased module.* It works today, but an upgrade says nothing about what it changes.

### 2. The command tree moves to `internal/cmd`

A released command exports nothing (`openspec/config.yaml`). `tools/release/cmd` is importable, so gorelease would treat
its `Root` and sentinel errors as API and set a version floor from them. Under `internal/` there's no API to compare, as
in `cmd/pkg`. gorelease then sets a floor only from go.mod: raising a requirement's minor, or the go directive, takes a
minor. Above that `VERSION` is the author's call: a stricter rule, or a changed flag or setting, takes a minor too.

### 3. The module path is a one-line `.module-path` file

`.module-path` holds the path and nothing else, as `.go-version` holds the Go version:

```
go.saifmahmud.name/pkg
```

`workspace.Load` reads it from the repository's root, as it reads `.go-version`, so it works from any directory and in
every command that loads the workspace: `plan`, `check`, `publish` and `vulncheck`. The line is trimmed and checked with
`module.CheckPath`. A missing or invalid file fails with a sentinel that replaces `ErrToolModule`. `gowork` doesn't load
the workspace, so it still works in a repository that has no `.module-path` yet.

It's a fact about the repository, not an operator's setting, so it stays out of the `RELEASE_*` settings, which don't
change: `check` and `plan` still load none.

Alternatives:

- *A `module_path` key in `.release.yaml`, the tool's settings file.* `configloader` finds that file only in the working
  directory, so the tool would have to point it at the root. A committed one would then hide a settings file in the home
  directory, and every command that loads settings would have to accept the others' keys.
- *Derive it from the modules' go.mod files.* Modules move to a new repository path one pull request at a time, so two
  prefixes coexist and neither is known to be right.
- *Derive it from the GitHub repository's name.* Wrong for any repository with a vanity path, this one included.
- *A flag on `check`.* CI and every local run would each have to repeat it.

### 4. GitHub says whether to announce

After creating at least one release, `publish` asks GitHub for the repository and announces only when its `visibility` is
`public`. Private, internal, missing and unknown values all stay silent. The `private` field would fail open: go-github
reads a missing one as false.
The lookup is one more method on the `Releases` interface, sent after the creates, one request at a time like the rest.
GitHub grants every workflow token the metadata access it needs, so no permission changes.

If the lookup fails, nothing is announced, the run reports the error once as a warning, and the publish succeeds: a
missed announcement costs the first `go get` a fetch, while a wrong one can't be taken back. For a repository that isn't
public, the report says once that its versions weren't announced, and why, with no warning.

Alternatives:

- *Read `GOPRIVATE`.* It fails open: the publish job resolves no modules, so it's the job most likely not to set it.
- *A setting.* Forgetting it leaks the paths, and the tool can already find out.

### 5. Licence targets come from `tools/`

`check` adds a target for each directory `workspace.ToolDirs` returns, as `vulncheck` already does. This repository has no
`tools/` after the move, so it adds none here. The convention stays, because other repositories use it, and `go.work`
generation and `pkg readme lint` both honour it. The test fixture writes a `.module-path` in place of
`tools/release/go.mod`, so every existing test then runs in a repository with no copy of the tool.

### 6. `mise-tools` carries its own script

The two Makefile targets move to `.github/actions/mise-tools/versions.sh`, run through `GITHUB_ACTION_PATH`, which points at
the action's own directory for any caller. Nothing else calls them, so they leave the Makefile. A file rather than inline
steps means `make lint-ci`'s shellcheck reads it.

mise reads `.go-version` only when `mise.toml` sets `idiomatic_version_file_enable_tools = ["go"]`, which is off by
default; without it, later steps would run the runner's own Go. After installing, the action asks mise which Go is active
(`mise which go`) and fails, naming the setting, unless it's the one it installed (under `mise where go@<patch>`).
Comparing `go env GOVERSION` with the patch isn't enough: with the setting off, the shim falls through to the next Go on
`PATH`, which passes whenever the runner's own happens to be at that patch. The action doesn't set the value itself: the
same file drives developers' machines, where the job's fix wouldn't reach and a local run would use another Go.

`private-modules` takes `GOPRIVATE`'s patterns. When it's set, and the job installs Go (one that doesn't resolves no
modules), the action then:

1. runs `go env -w GOPRIVATE=…`, which also covers `GONOPROXY` and `GONOSUMDB`;
2. adds a git `insteadOf` rule that authenticates the calling repository's URL with `github.token`;
3. runs `git ls-remote` on that URL, so a token that can't read it fails here rather than as a confusing build error.

`go env -w` rather than `GITHUB_ENV`, because zizmor's github-env audit rejects a write there from an input (high
severity) and accepts this. Both settings are global, which lasts for the rest of the job on a GitHub-hosted runner. On a
runner that's reused they'd outlive the token: a composite action has no clean-up step, and git uses the oldest of two
rules for one URL, so the next job would fail on an expired token. The input is for runners thrown away after each job,
and its description says so. git also matches the rule as a prefix, so
`https://github.com/acme/libs` also covers `https://github.com/acme/libs-old`; the description says that too. Only the
calling repository is authenticated, since that's all a job's token can read.

`release-tool` stays as it is, apart from the path it builds: it exists to build this repository's unreleased source, and
its description says another repository installs the released command with `mise-tools` instead.

### 7. CI treats it as a module

- `ci.yaml` loses the `tools-release` job. The plan selects `cmd/release` when it changes, for lint, test and scan.
- Its tests need gorelease and fail without it, so the test job names gorelease in `mise-tools`' `tools` input when the
  matrix module is `cmd/release`, and nothing otherwise, rather than installing it for every module.
- Dependabot's gomod entry goes. A bump there would now need a `VERSION` bump, which Dependabot can't make, as the file
  already says of library modules. The weekly scan still reports the command's vulnerable dependencies.

The tool's `-short` tests pass in workspace mode with a `go.work` listing it beside every module, so `make sweep` can take
it in.

### 8. The README fits the command outline

`pkg readme lint` allows a command only Running and Commands at level 2. Settings and a new "In another repository" section
become subsections of Running; "Running check locally" moves under `check`; "In CI" and "Testing" move to
`docs/release.md`, which already has sections for both. The `version` text is corrected: `go run …@<version>` prints that
version, and only a build from a checkout can print `dev`. The settings table says `RELEASE_PROXY_BASE_URL` is used only
in a public repository.

"In another repository" holds what an adopter needs to copy:

- the root files, each module's files, and the exact line its Makefile must have;
- the `mise.toml` lines: `min_version`, the two `idiomatic_version_file` settings, and the pins for this command, gorelease
  and govulncheck;
- `GOTOOLCHAIN: local` in both workflows' `env`, as ours have, so a go.mod needing a newer patch fails rather than
  fetching another toolchain the action never saw;
- a check job, with `fetch-depth: 0` and, in a private repository, `private-modules`;
- a publish workflow like ours: `concurrency` with `queue: max`, `fetch-depth: 0`, `contents: write`, `cache-mode: none`
  with `cache: "false"` on `mise-tools`, the two required `RELEASE_GITHUB_*` variables, and no `private-modules`, since it
  resolves no modules;
- the `.github/actionlint.yaml` entry that workflow needs, since actionlint v1.7.12 knows neither `queue` nor
  `cache-mode`.

### 9. Constitution

`openspec/config.yaml` changes where it names `tools/release` or assumes it:

- the module path rule says the repository's path is the one in `.module-path`;
- the `tools/` rule describes tooling a repository may have, rather than one it has;
- the `ci` commit type covers workflows and the actions under `.github/`, not the tool;
- the scope examples list `release` as a command, and a tool's directory as `tools/<name>`.

`cmd/pkg`'s tests and spec use `tools/release` as an example of a directory under `tools/`. They stay true, so they stay as
they are, and `cmd/pkg` needs no release.

### Rollup

Decisions 1, 3, 4 and 6 are durable and go to `docs/release.md` at archive, whose pages on the tool's place, its
dependencies and the CI layout this change also corrects.

## Risks / Trade-offs

- [Other repositories' CI now depends on a release made here] → They pin a version, so nothing reaches them until they
  move the pin. A broken release is fixed forward with a patch.
- [A stricter rule fails another repository's pull requests after an upgrade, and gorelease can't see it coming] → Such a
  change takes a minor bump, and the release notes list it. A minor can also mean only a raised dependency, so the notes,
  not the number, say whether a rule changed.
- [A repository without `private-modules` set sends its private module paths to the public proxy and checksum database
  through the go command, which `release` can't prevent] → The README's check job sets it.
- [The job's token sits in git's global configuration for the rest of a job that opts in] → It's the job's own
  short-lived token, with access the job already has, and the publish job doesn't opt in.
- [Comparing a private module with its last release hasn't run against a real private repository] → gorelease fetches it
  through the go command, and the gorelease tests already do that with the proxy off and git rewritten to a local
  repository. The first private repository to adopt the command confirms it. In review, the built command ran in a clone
  of a real private repository with no copy of the tool: `check` passed a bumped module, comparing its API with its last
  private release. The same through `mise-tools`, with a job's token, is the Migration Plan's second check.
- [The tool's dependencies no longer arrive by themselves] → The library modules already work this way.
- [A binary named `release` on `PATH` is generic] → mise runs it only where it's pinned. The `RELEASE_` settings
  prefix already uses the name.

## Migration Plan

One pull request. Its first commit is the move alone (paths and imports), so the second, with the changes, can be reviewed
against it.

Before branching, merge any open Dependabot pull request for `tools/release` or `mise-tools`. The move conflicts with the
first, and with the gomod entry gone Dependabot won't open it again for `cmd/release`.

After merge:

1. The publish run creates `cmd/release/v0.1.0`. Once `git ls-remote --tags origin` lists the tag, check that
   `go run go.saifmahmud.name/pkg/cmd/release@v0.1.0 version` prints it. Not `@latest`: the scaffold check asks the proxy
   for that on the pull request, before the release exists, and the proxy remembers the miss for a while.
2. From a workflow in another repository, call `mise-tools` at the merge commit, once without `private-modules` and once,
   in a private repository, with it.
3. Repositories holding a copy of the tool move to the pin, each in its own change.

Rollback is a revert: nothing here uses the released command, so 0.1.0 would stay published and unused.

A provenance change was planned earlier against `tools/release`. It needs planning again on this layout.

## Review fixes

Round 1 of the implementation review, 2027-01-02. The first three change what Decision 6 says about `private-modules`; the
spec's scenarios hold as written.

1. **The git rule matched one spelling of the repository's URL.** It used `github.repository`'s case. GitHub ignores case and
   git's `insteadOf` doesn't, so a repository named `Acme/libs` whose modules are `github.com/acme/libs/...` passed the
   step's own `ls-remote`, then fetched its modules without the token. The step now adds the rule for the lower-case URL
   too.
2. **The tools were installed before private access was set up.** A private repository that pins a command of its own as a
   `go:` tool sent that path to the public proxy, and the install failed. The action now installs Go, checks the active Go,
   sets up private modules, and only then installs the tools, which still build with that Go.
3. **The example pattern left out the repository's own path.** `GOPRIVATE` matches path prefixes, so `example.com/libs/*`
   covers every module but not `example.com/libs`, which the go command asks for when it looks for the module holding a
   package. The action's description and the README now give `example.com/libs`, which covers both.
4. **Tests that run a command through its root wrote into the real job summary** in GitHub Actions, since the command reads
   the process's environment. The package's `TestMain` unsets `GITHUB_ACTIONS` for all of them, the older ones included. Test:
   `TestTestsLeaveTheJobSummaryAlone`, which runs one such test as a job would.
5. **The README didn't say how new a Go the command needs.** mise builds it with the caller's `.go-version`, and
   `GOTOOLCHAIN: local` stops it fetching a newer one: Go 1.26 fails with "go.mod requires go >= 1.27". The `.go-version`
   bullet now gives the go.mod's version as the minimum.
6. **The README and `Run`'s godoc promised a warning for each version an interruption left unannounced.** That holds only once
   the visibility is known. Interrupted before then, the run has one warning, for the lookup. Both now say so, with no
   change in behaviour. Test: `TestInterruptionBeforeTheVisibilityLookupIsOneWarning`.

Fixes 1 to 3 have no committed test, because the repository has no harness for an action's steps. They were checked by running
the steps from `action.yaml`, in its order, against local stand-ins for GitHub and the module proxy.

Round 2, 2027-01-02:

1. **The tool cache's key left out the architecture.** `actions/cache` doesn't tell runners apart by it, so a job on an arm64
   runner could restore Go and tools built for x64, or the reverse, and the active-Go check would pass, since it compares
   paths. This repository runs only on x64, but other repositories now call the action. The key has `runner.arch` after
   `runner.os`, as `release-tool`'s does. It hasn't run on an arm64 runner.
2. **Two comments in `publish`'s tests sat above the wrong expectation.** Both are about announcements, and now sit directly
   over them.

Round 3, 2027-01-02:

1. **A space in `private-modules` switched privacy off for the pattern after it.** Go splits `GOPRIVATE` on commas and trims
   nothing, so with `example.com/a, example.com/b` the modules under `example.com/b` went to the public proxy, while the
   step's `ls-remote` still passed. The step now fails on any whitespace, before it sets anything. It doesn't strip it, which
   would join patterns given one per line. A newline never got through, since `go env -w` refuses one, but with a message
   that doesn't say what to do.
2. **The active-Go check blamed one setting for every mismatch.** A `go.work` at a patch release, or a `go` entry under
   `[tools]`, also makes mise run another Go. The message now names both settings Decision 8 lists and the entry. When it
   fails is unchanged.
3. **The README didn't say what `make/module.mk` needs.** `check` only looks for the line that includes it, and a copy of this
   repository's file has to drop the README check in `lint`, which runs `cmd/pkg` from source. It says both now.
4. **The README pinned govulncheck without saying that nothing there runs the weekly scan.** It now says so and points at this
   repository's `vulncheck.yaml`, rather than hold a third workflow.

Fixes 1 and 2 were checked as round 1's were, by running the step and the script, and have no committed test either.

## What happened

Implemented as designed, apart from the review fixes above, which change Decision 6's order and its git rule. Settled along
the way:

- The active-Go check is `versions.sh`'s third command, beside the two that came from the Makefile, so shellcheck reads it.
- `publish`'s `Run` returns a report rather than a list of outcomes, so that the one line about versions not being announced
  has somewhere to live.
- Beyond the tasks: the rule that adding a module bumps `cmd/pkg` now exempts commands, which its baked index leaves out,
  and `docs/skills.md` no longer names a `tools/` directory.

Left open:

- The Migration Plan's checks after merge. The pull request's own CI is `mise-tools`' first run on GitHub, and nothing
  there uses `private-modules`.
- An action's steps have no test harness, so a change to `mise-tools` is checked by hand and by this repository's CI.
- Sharing whole workflows, once actionlint accepts `$/` references.

## Open Questions

- Whether Dependabot can move a caller's SHA pin of `mise-tools`, since this repository's tags name modules, not the
  action. It affects only how callers stay current, and the first one to adopt the action will show it.
