# Tasks

One pull request (design, Migration Plan). Only `tools/release` changes among the Go modules, and it has no VERSION, no
module README outline and no exported API, so the change owes no VERSION bump, module README or root README task. Each
new requirement on this repository's modules is added at its newest published version
(`GOWORK=off go get <module>@latest` in `tools/release`) by the group that first imports it. Group 6 waits for a
separate kernelrun change's release (design Decision 5); that change isn't captured yet.

## 1. Constitution and Dependabot

- [x] 1.1 Amend the `tools/` rule in `openspec/config.yaml` with `cmd/`'s carve-out (design Decision 1): the
  library-only rules don't bind a tool, so it may use `internal/`; the code and test standards still apply. Done when
  the rule says so in one sentence and `openspec validate rebuild-release-tool-on-modules --strict` passes.
- [x] 1.2 In `.github/dependabot.yaml`'s `tools/release` entry, exclude `go.saifmahmud.name/pkg/*` from the cooldown
  and add a `pkg` group matching it, each with a comment saying why (design Decision 7), checked against Dependabot's
  documented `cooldown` and `groups` keys. Done when `make lint-ci` passes.

## 2. Layout

- [x] 2.1 Move every package of `tools/release` under `internal/` with `git mv` (check, plan, publish, vulncheck,
  licence, gorelease, workspace, git, version, report, parallel, repository, mise, fixture), update the imports, and
  run `make -C tools/release generate` so the committed mocks import the moved packages. No logic changes. Done when
  `make -C tools/release test-short` passes and `git diff -M --stat origin/main` shows each moved file as a rename.

## 3. Kernel and the commands that load no config

- [x] 3.1 Add `internal/app` (design Decision 1): `app.New` calling `kernel.New` with the text format, `log/charm` as
  the text handler and no `Options.Config`, and `Modules()` with the Infrastructure and Domain tiers. Replace `main.go`
  with `cli.Main(cmd.Root)`. Move the command files (`check.go`, `plan.go`, `publish.go`, `vulncheck.go`, `tools.go`,
  `gowork.go`, `flags.go`, `errors.go`) and `main.go`'s `printPanicStack` and `panics` into `cmd/`, with
  `cmd/root.go` building the root with `App.RootCommand`, cli's version command and cobra's completion command still
  disabled, and the not-yet-converted commands attached as they are. Export the flag sentinels in `cmd/errors.go`.
  Move the root-level command tests (`main_test.go`, `check_test.go`, `flags_test.go`, `gowork_test.go`,
  `tools_test.go`) to `cmd/`. Update `tools/release/README.md` for the global `--debug`, `--quiet` and `--format` flags
  and the `version` command. Done when `go run . version` prints a version, `go run . --help` lists the three flags
  and neither `--config` nor `completion`, and `make -C tools/release test-short` passes.
- [x] 3.2 Convert `plan` and `check` to runners registered through `ProvideRunner` in each package's `runner.go`, each
  taking its package's `Request` (flag values, output writer, environment lookup) that the command fills from its
  flags, `cmd.OutOrStdout()` and `os.Getenv`, and opening the repository and workspace with its own context (design
  Decision 1). Move the failed-check sentinel, exported, into `check`. A runner logs each `parallel.PanicError` stack in
  its error through the injected logger at Error before returning (design Decision 5), with a test feeding it a joined
  error holding two panics. Add an `fx.ValidateApp` graph test for each runner set, as the scaffold's
  `TestHelloGraph`, supplying a buffer and an environment lookup returning nothing, and add the graph tests to the
  README's Testing section. Done when those tests pass and `make -C tools/release test-short` passes.
- [x] 3.3 Convert `gowork` and `tools` to runners that open only the repository. Done when their graph tests pass, the
  moved `gowork` test that repairs a `go.work` that doesn't parse passes through the kernel app, the moved `tools` test
  reads its output from the buffer the command supplies, and `make gowork` on a clean tree writes nothing.

## 4. GitHub, the proxy and publish

- [x] 4.1 Add the package providing `*github.Client` (design Decision 4): `httpclient.ProvideClient("github", ...)`
  with Settings in code, and go-github over that client with `github.WithHTTPClient` and `github.WithAuthToken` from
  the `github` section, `token` and `repository` both `validate:"required"`. Done when its test, under fxtest with
  httpclienttest's `Fake.Option()`, shows a request carrying the configured token in its `Authorization` header.
- [x] 4.2 Add `publish.Announcer` (design Decision 4) with a `//go:generate` mockgen directive, run
  `make -C tools/release generate`, and replace `publish_test.go`'s httptest proxy with the committed double. Send
  `Proxy.Announce` through `httprestclient.ProvideClient("proxy", ...)` with `RetryCount` above zero, keeping its 30s
  bound over the whole request, and provide it as the `Announcer` from `publish.Module`. Move `proxy_test.go` to
  httpclienttest: the path escaping, a non-200 status as an error, `Delay` past the bound, `Sequence` answering 503
  then 200 and succeeding, `FailedConnection`, and a 404 not retried, with a short `RetryWaitTime`. Add httpclienttest
  to the README's Testing section. Done when `publish`'s tests pass and `git status` shows only the new mock as
  generated output.
- [x] 4.3 Move `publish/github_test.go` from its httptest server to httpclienttest's `Fake` through `Fake.Transport`
  (design Decision 6). Done when the tests pass, and a run with the adapter pointed at another repository fails as a
  stray request, confirmed once and reverted.
- [x] 4.4 Convert `publish` to a runner taking its `Request`, refusing a dirty tree with the dirty-tree sentinel moved,
  exported, into `publish`. Its command lists `configloader.Provide(configloader.Options[T]{Name: "release", ...})`
  for a config type embedding `fx.Out`, with `proxy.base_url` defaulting to `publish.DefaultProxyURL` through
  `Options.Defaults`, and a proxy warning carrying a panic logs its stack at Warn. Add its graph test, and a wiring
  test under fxtest with `Fake.Option()` and a `Request` whose environment lookup returns nothing, running the runner
  against a throwaway repository and checking the create-release request's token and decoded body (tag, name, target
  commit, not made latest) and the proxy request. Update `tools/release/README.md`'s publish section for
  `RELEASE_GITHUB_TOKEN`, `RELEASE_GITHUB_REPOSITORY` and `RELEASE_PROXY_BASE_URL`, and its Testing section for the
  wiring tests. Done when the tests pass and `go run . publish` with no `RELEASE_GITHUB_TOKEN` set fails at startup
  naming `github.token`, before any GitHub request.
- [x] 4.5 In `.github/workflows/release.yaml`, replace the publish step's `GITHUB_TOKEN` with `RELEASE_GITHUB_TOKEN`
  and add `RELEASE_GITHUB_REPOSITORY` from `github.repository` (design Decision 2). Done when `make lint-ci` passes.

## 5. vulncheck

- [x] 5.1 Move `vulncheck/github_test.go` from its httptest server to httpclienttest's `Fake` through
  `Fake.Transport`. Done when the tests pass, the label lookup's 404 included.
- [x] 5.2 Convert `vulncheck` to one run function registered by `ProvideRunner`, taking a required `Tracker`, and by
  `ProvideDryRunRunner`, taking none (design Decision 3). Without `--dry-run` the command adds `ProvideRunner` and a
  config load with `github.token`, `github.repository`, and the optional `github.server_url` and `github.run_id` that
  replace `RunURL`'s environment reads; with it, only `ProvideDryRunRunner`. Remove the empty-token sentinel. Add graph
  tests for both sets, confirming once that dropping the tracker's provide fails the full set's test, and a wiring
  test under fxtest with `Fake.Option()` that opens an issue from a scan with findings. Update
  `tools/release/README.md`'s vulncheck section for the `RELEASE_GITHUB_*` names and the dry run needing none. Done
  when the tests pass, `go run . vulncheck --dry-run` runs with no `RELEASE_*` variable set, and `go run . vulncheck`
  without the token fails at startup, before scanning.
- [x] 5.3 In `.github/workflows/vulncheck.yaml`, map `github.token`, `github.repository`, `github.server_url` and
  `github.run_id` onto `RELEASE_GITHUB_TOKEN`, `RELEASE_GITHUB_REPOSITORY`, `RELEASE_GITHUB_SERVER_URL` and
  `RELEASE_GITHUB_RUN_ID`, dropping `GITHUB_TOKEN`. Done when `make lint-ci` passes.

- [x] 5.4 (Review round 1, finding 1.) Have `publish` and `vulncheck` load one shared settings type, the `github` and
  `proxy` sections with `proxy.base_url` defaulting to `publish.DefaultProxyURL`, so one config file or one set of
  `RELEASE_*` variables serves both. Add wiring tests running each command with a `.release.yaml` holding both
  sections, say in `tools/release/README.md` that both commands read the same settings, and record the change to
  Decision 2's table in design.md. Done when the tests pass and a file holding `proxy.base_url` no longer fails
  `vulncheck` at startup.

## 6. Interrupted runs

- [ ] 6.1 Waits for the separate kernelrun change that lets a runner interrupted mid-work fail to release and resolve
  from the module proxy (design Decision 5). Require that kernelrun version, and have the `publish`, `check` and
  `vulncheck` runners use it, so an interrupted run exits non-zero with the interruption logged, as
  `tools/release/README.md`'s publish section already says. Done when a test that cancels each runner's context
  mid-run sees the app fail, and an interrupted `go run . check` exits non-zero.

## 7. Verification

- [ ] 7.1 Run the constitution's chain on `tools/release`: `make -C tools/release generate`, `fix`, `lint` (rerun
  without fixes if files changed), `test` (the full suite under `-race`, with mise's gorelease) and `vulncheck`. Done
  when each passes; failures are fixed and the chain rerun from `fix`.
- [ ] 7.2 Run `make sweep` from the repository root, then `make lint-ci`. If either fails, fix it and repeat 7.1 and
  7.2 until both pass.
- [ ] 7.3 Check the decisions and reports didn't change (design Goals). In `.scratch/`, add a worktree at
  `origin/main`, build the tool there and on this branch, and run both binaries' `plan --base HEAD~1`,
  `check --base HEAD~1` and `vulncheck --dry-run` in that worktree with `GITHUB_ACTIONS` unset. Done when each pair's
  stdout is identical; record the commands and the diff under the scratch directory's `runs/`.

## Workflow follow-up

- Before opening the pull request, archive the change on the branch with `--skip-specs`, recording in design.md what
  actually happened, and roll the rationale design.md flags into `docs/release.md`.
- After merge: the first publish on main checks the config, client and release lookups; the next merge bumping a
  module's VERSION checks a release's creation and its announcement; a manual dispatch of the weekly vulncheck
  workflow checks `vulncheck` (design, Migration Plan).
