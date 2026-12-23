# Design

## Context

See proposal.md for why. Today `tools/release` is package main with six cobra commands at its root. Each `RunE` opens git and the workspace, builds what it needs by hand (go-github from `os.Getenv("GITHUB_TOKEN")`, the proxy announcer on `http.DefaultClient`), runs the domain code and prints a report. `main.go` wraps `signal.NotifyContext`, prints `release: <error>` and any panic stacks to stderr, and exits 1.

The domain packages already take their inputs as arguments (`publish.Options`, `vulncheck.Options`, `check`'s and `plan`'s options), so their logic needs no rewrite.

Constraints:

- The tool builds with `GOWORK=off` and sits outside `go.work`, so it resolves the modules at the versions its go.mod requires, as a consumer does, and `make sweep` skips it.
- The release-tool action runs `go build .` in `tools/release`, and `make gowork` runs `go run -C tools/release . gowork`, so `main.go` stays at the module root.
- `workspace` reads the repository path from `tools/release/go.mod`; the module path doesn't change, so neither does that.
- `gowork` and `tools` open git but never the workspace: `gowork` repairs a `go.work` that doesn't parse, which `workspace.Load` would fail on.
- `make tools-to-scan` parses `tools`' stdout, and `plan`'s stdout carries its lists, so logs must stay off stdout. log writes to standard error unless told otherwise, so they do.

## Goals / Non-Goals

**Goals:**

- Every command builds and runs as a kernel app, wired the way `pkg new`'s cli-tool scaffold wires one, so a reader of either recognises the other.
- What the commands decide and report doesn't change: `release-ci` holds as written, an interrupted `publish`, `check` or `vulncheck` still fails, and the domain tests pass with only their import paths changed, apart from `publish`'s proxy double (Decision 4) and `TestRunURL`, whose inputs move from the environment to config (Decision 2). `plan`, `gowork` and `tools` finish in seconds, so they don't take the interruption fix.

**Non-Goals:**

- Telemetry: no collector runs for a CI job.
- Annotations through a log handler. go-githubactions keeps writing them; a slog handler turning Warn and Error records into workflow commands is parked.
- Releasing the tool or moving it to `cmd/`.
- Retrying GitHub writes. Creating a release, an issue or a comment isn't idempotent, and a failed publish is already repaired by the next push.
- Changing a library module in this change. A gap the rebuild finds is its own change, released before the tool relies on it; the interruption gap (Decision 5) is the first.

## Decisions

### 1. The layout follows the cli-tool scaffold

```
tools/release/
  main.go              cli.Main(cmd.Root)
  cmd/                 root.go, then one file per command: flags in, runner out;
                       flags.go and the flag sentinels
  internal/app/        kernel.New and Modules(): the Infrastructure and Domain tiers
  internal/<package>/  check, plan, publish, vulncheck, licence, gorelease, workspace,
                       git, version, report, parallel, repository, mise, fixture,
                       and the GitHub client package
```

- `app.New` calls `kernel.New` with the text format and the scaffold's text handler (`log/charm`), and leaves `Options.Config` nil, so there's no `--config` flag. `cmd/root.go` keeps cobra's completion command disabled, as today's root does.
- The tiers. Infrastructure: httpclient's, httprestclient's and httpnegotiation's `Module`s, the GitHub client package's `Module` (Decision 4) and the proxy's httprestclient declaration. Domain: `publish.Module` and `vulncheck.Module`, which provide the `Releases`, `Announcer` and `Tracker` implementations over those clients. There's no Service tier: the scaffold's holds bindings its runners need, and these runners take the domain interfaces directly, so it would be an empty option.
- A command adds three things of its own: its runner, through its package's `ProvideRunner` in `runner.go`; its `Request` (below), through `fx.Supply`; and, for `publish` and `vulncheck`, its config load (Decision 2). Everything else is app-wide and built only when a runner asks for it, so `plan` never builds a GitHub client.
- Each runner takes one typed `Request` from its package, as the scaffold's `hello.Request` does, holding the command's flag values, its output writer and its environment lookup. The command fills it from its flags, `cmd.OutOrStdout()` and `os.Getenv`, so a test supplies a buffer and a lookup returning nothing.
- A runner opens the repository, and the workspace where it needs it, at the start of its run with its own context, as the commands do today: an fx constructor has no context for `git.Open`. `gowork` and `tools` open only the repository, so a `go.work` that doesn't parse never stops them.
- A package that provides into the graph exports `Module`, named with its path in the repository (`tools/release/internal/publish`), and its runner has a `DefaultRunnerName`. Every constructor takes one `Params` struct. The plain functions (`publish.Run`, `vulncheck.Run`, `workspace.WriteGoWork`) stay callable without fx.
- package main's sentinels lose main's exemption from the exported `Err*` rule once they leave it. The flag sentinels (`--binary`, `--jobs`, `--gorelease-memory-mib`) become exported in `cmd`; the failed check and the dirty tree move, exported, into `check` and `publish`, whose runners return them; the empty token sentinel goes, since configloader reports a missing token.
- The constitution's `tools/` rule gains `cmd/`'s carve-out: the library-only rules don't bind a tool, so it may use `internal/`. The "No internal/ directories" rule's reason, that these are libraries, doesn't hold for a tool nobody imports. Saif chose this over keeping the domain packages at the top level, so the tool reads as the scaffold does.

### 2. Each command loads its own config

| Command | Runner | Config (env `RELEASE_*`) | Keys it uses |
|---|---|---|---|
| `plan`, `check`, `gowork`, `tools` | the command's own | none | none |
| `publish` | publish | the shared settings | `github.token`, `github.repository`, `proxy.base_url` |
| `vulncheck` | vulncheck, with the tracker | the shared settings | `github.token`, `github.repository`, `github.server_url`, `github.run_id` |
| `vulncheck --dry-run` | vulncheck, scan only | none | none |

The shared settings are the `github` section (`token`, `repository`, `server_url`, `run_id`) and the `proxy` section (`base_url`). Each command loads all of it and ignores the keys it doesn't use (changed in review round 1, below).

- A command that needs settings lists `configloader.Provide(configloader.Options[T]{Name: "release", ...})` among its own options, with a config type embedding `fx.Out` so each section reaches the package that uses it. `publish` and `vulncheck` list the same one, `cmd`'s `settings`, so one config file or one set of `RELEASE_*` variables serves both: configloader rejects a file key no field matches, so a type per command would fail `vulncheck` on a file holding `proxy.base_url`. kernel's `Options.Config` stays unused, since it would load one config for every command.
- `github.token` and `github.repository` are `validate:"required"`. `github.server_url` and `github.run_id` are optional, since outside GitHub Actions they're unset and the run link is left out, as `vulncheck.RunURL` does today.
- `proxy.base_url` defaults to `publish.DefaultProxyURL` through `Options.Defaults`.
- The token is a plain string, not a configvalue: Actions hands it inline, a run lasts minutes, and go-github takes it once.
- `GITHUB_ACTIONS`, `GITHUB_OUTPUT` and `GITHUB_STEP_SUMMARY` stay read by go-githubactions, through the `Request`'s environment lookup. They're the Actions runtime's protocol for where output goes, not settings the tool acts on. The repository, token and run link are things the tool acts on or links to, so they're config.

Alternative: one program-wide config through `Options.Config`. Rejected: a required token would fail `plan` and `check`, which never touch GitHub, and an optional one moves the check back into the code.

### 3. `--dry-run` picks the runner

`vulncheck` keeps one run function and registers it in two ways. `ProvideRunner` takes a required `Tracker`, so a graph that lost the tracker's provide fails its graph test rather than quietly scanning without updating the issue, the only alert the scan raises. `ProvideDryRunRunner` takes no tracker. The command picks one by `--dry-run`, and adds its config load only without it, so a dry run reads no token. Config loads and the tracker builds while the app starts, before the scan, which keeps today's guarantee that a missing token stops the run before minutes of scanning.

One runner, not a scan runner beside a reconcile runner: kernelrun stops the app as soon as the first runner returns.

### 4. HTTP goes through httpclient and httprestclient

- A small package provides `*github.Client` from the httpclient client named `github` and the `github` config section, through `github.WithHTTPClient` and go-github's own `WithAuthToken`. An httpclient middleware setting the header would do the same, but the SDK's own option needs no code of ours.
- GitHub calls aren't retried, as today: see Non-Goals.
- `publish.Options.Proxy` becomes an `Announcer`, a one-method interface (`Announce(ctx, path, version) error`) with a committed gomock double. `publish.Run`'s tests use the double, so they stay free of HTTP as Decision 6 argues; today they build a `Proxy` around an httptest server, which stops compiling once `Proxy` holds a resty client.
- The `Announcer` `publish.Module` provides sends through the httprestclient client named `proxy`, with `RetryCount` above zero, so it retries 5xx and 429 with backoff. `Announce` keeps its 30s context bound over the whole request, retries included, which httprestclient's README asks for since Retry-After isn't capped. A 404 "unknown revision", which the module rename hit, isn't retried and stays a warning.
- httpnegotiation's `Module` is listed because httprestclient's Provider takes its codec group.
- Timeouts and retry counts are Settings in each client's Spec, in code, per the constitution's config rules.

### 5. Output and failures

- `report.Writer` keeps writing the markdown report, step outputs, job summary and annotations to stdout through go-githubactions.
- Failures are logged at Error, in the log's format, on standard error, and the `release:` line goes. A runner's error is logged once, by kernelrun ("runner crashed", with the runner's name and the error). A failure while the app starts, such as a missing token failing the config load, is logged twice by fx's event logger: "error returned" for the failing provide, then "invoke failed" with the whole dependency chain and a stack (corrected in review round 1; open follow-up below). The README promises only that such a run stops at startup with an error naming the key.
- **Interrupted runs.** kernelrun counts a runner returning its cancelled context's error as a clean stop, and cli's `SignalError` matches `context.Canceled`, so under kernel alone an interrupted `publish`, `check` or `vulncheck` would exit 0 with nothing logged. Today it fails, and the README says so. Saif chose to fix kernelrun first: a separate kernelrun change, released before this one merges, lets a runner interrupted mid-work fail. The runners here then use it, so an interrupted run exits non-zero with the interruption logged. That change settles the API and the exit code; this one only relies on the behaviour.
- kernelrun attaches a stack only to a panic in the runner's own goroutine. A panic in a pond worker comes back as a `parallel.PanicError`, which kernelrun logs by message alone. So the runner walks the error tree, as `panics` does today, and logs each stack through the injected logger at Error before returning; `publish`'s proxy warnings carrying a panic log theirs at Warn. Teaching kernelrun to log a stack an error carries was rejected for now: a cross-module contract for one program's need.
- configloader logs at Info on every `publish` and `vulncheck` run: "no config file found", with the places it searched, the working directory and the user's and system's config directories for a file named after `release`. That's the module's behaviour and one line a run; `--quiet` drops it. The tool adds no log lines of its own beyond the panics above: the reports already carry what someone acts on.

### 6. Tests

| Layer | Today | After |
|---|---|---|
| Domain: `publish.Run`, reconcile | gomock `Releases` and `Tracker`, an httptest proxy | gomock `Releases`, `Tracker` and `Announcer` |
| Adapters: `publish/github`, `vulncheck/github`, the proxy | httptest server and ServeMux | httpclienttest's `Fake`, standalone through `Fake.Transport` |
| Graph: one per runner set, seven with `--dry-run` | none | `fx.ValidateApp`, as the scaffold's `TestHelloGraph` |
| Wiring: `publish`, `vulncheck` | none | an fxtest app with `Fake.Option()`: config, then httpclient, then go-github, then the adapter |

- The domain tests check the tool's own decisions (release order, skipped versions, the reconcile table), not HTTP, so moving them to HTTP stubs would only tie them to go-github's request shapes and pagination.
- The fake fails a test on a request nobody stubbed. The ServeMux answers one with 404, which `Exists` and `EnsureLabel` read as "not there", so a request to the wrong repository passes today.
- The proxy tests use `Delay` for the timeout, `Sequence` for a 503 then a 200, and `FailedConnection` for a refused dial, with a short `RetryWaitTime` since waits are real.
- `publish` never runs on a pull request, only on main, so the graph and wiring tests are the only proof before merge that its graph builds and its token reaches GitHub. The wiring tests check the `Authorization` header and decode request bodies with `Record.Decode`, through httpnegotiation in the Infrastructure tier.
- Graph and wiring tests supply a `Request` with a buffer and an environment lookup returning nothing, so a test running in CI never writes into the job's summary or annotations.

### 7. Dependencies

New direct requirements: cli, kernel, kernelrun, log, configloader, httpclient, httprestclient and httpnegotiation from this repository, go.uber.org/fx, resty.dev/v3 (the proxy adapter takes httprestclient's `*resty.Client`), and testing/httpclienttest for tests. Each replaces code the tool hand-rolls: signal handling and exit codes (cli), per-command wiring (kernel, kernelrun, fx), environment reads (configloader), the proxy's client, timeout and now retries (httpclient, httprestclient, resty). Their own dependencies (viper, charmbracelet/log) are already built by library modules, so the licence pass already accepts them. cobra, go-github, go-githubactions, pond, licensecheck, gopsutil and x/mod stay.

Dependabot's `tools/release` entry already bumps direct requirements weekly, resty among them now. For `go.saifmahmud.name/pkg/*` it gains a cooldown exclude and a `pkg` group (both Saif's choices): the cooldown guards against a hijacked third-party release, and ours come through this repository's own review; the group keeps about nine sibling bumps from filling the open pull request limit, rebasing each other's go.sum and arriving out of step (kernel needs cli, kernelrun and log). A grouped title, `build(deps): bump the pkg group ...`, passes the title check.

### Deviations

Found while implementing; none changes what the commands decide or report.

- GitHub requests time out at 30s each, where they had no timeout: httpclient can't turn its timeout off, and a GitHub API call never needs longer.
- The proxy client tries each request for up to 10s and retries twice, after 500ms at first, inside `Announce`'s 30s bound: a slow first fetch then still leaves room for a retry before the bound.
- The panic helpers live in `internal/parallel` (`Panics`, `LogPanics`), not `cmd/`: the runners that log stacks sit in `internal/` and can't import `cmd`. `plan` logs no stacks, since it runs nothing in parallel and its errors can't carry a `parallel.PanicError`.
- The function that finds the gorelease binary moved from `cmd` into `internal/check`, with its tests: `check.Request` carries the raw flag values, as Decision 1 says a `Request` does, so the runner builds the gorelease runner itself.
- The moved `cmd/` tests are `package cmd_test`, reaching `cmd`'s unexported helpers through `export_test.go`: the testpackage linter exempts only package main, which they've left.
- Task 6.1's hand check of an interrupted `check` ran a built binary, not `go run . check`: `go run` reports a child's failure as its own exit 1, which would hide the 130 cli v0.6.0 returns for SIGINT. The run had a stand-in `go` first on `PATH`, hanging the licence pass's `go list`, since an unchanged tree's check finishes before a timed signal lands.

### Review fixes

Round 1:

1. `vulncheck` failed at startup on a config file that also held the `proxy` section, since it loaded a type with only `github` and configloader rejects unknown file keys. Both commands now load one shared settings type (Decision 2's table), and the wiring tests run each command once with its settings in the environment and once with a `.release.yaml` holding both sections. The README has one Settings section saying both commands read the same settings.
2. Decision 5 said kernel reports a failure once; a startup failure is logged twice by fx's event logger. Decision 5 now says what happens, and the README claims no more than that the run stops at startup naming the key.
3. The deviations above were recorded.

Round 2:

1. The README's Settings section offered `.release.yaml` in the working directory as a home for the settings, token included, though every command runs inside the checkout and `.gitignore` doesn't list the file. It now points a token at `~/.config/release/config.yaml`, outside the checkout, or `RELEASE_GITHUB_TOKEN`, and says why the working-directory file isn't for it.

### Interrupted runs as built

kernelrun v0.7.0 (add-one-shot-runners, #166) added `ProvideOneShot`, and the `publish`, `check` and both `vulncheck` runners register through it; `plan`, `gowork` and `tools` stay plain runners. An interrupted one-shot run crashes with an error matching `kernelrun.ErrInterrupted` and the signal's cause, logged at Error by kernelrun ("runner crashed"), and cli v0.6.0 turns the `*cli.SignalError` in that chain into exit 130 for SIGINT and 143 for SIGTERM. The tool requires kernelrun v0.7.0 and cli v0.6.0; kernel v0.6.1 changed only its README, so the tool stays on kernel v0.6.0.

### Open follow-ups

- A failure while the app starts is logged twice, "error returned" and "invoke failed", the second with the dependency chain and a stack (Decision 5). That's kernel's and log's event logging, so changing it is its own module change.

## Risks / Trade-offs

- [A module release breaks the tool] → The tool requires released versions, so a break shows up on Dependabot's grouped pull request, in `tools/release`'s lint and test job, and the tool stays on the last good version until it's fixed.
- [A tool change needs a module change] → The module change lands and releases first, as its own change; the tool bumps its requirement after, as the rename did tier by tier. The kernelrun interruption change is the first case, and its task here waits for that release.
- [add-release-provenance edits the same code] → It stays parked and is re-planned after this change merges (Saif's call): its tasks name `tools/release/git` and `tools/release/publish`, which move under `internal/`; the publish command becomes a runner; and its streamed zip hash through `Announce` would go through resty, which needs `SetDoNotParseResponse` and a timeout sized for zips rather than the announcement's 30s.
- [`publish` and `vulncheck` only run for real after merge] → The graph and wiring tests cover their wiring. The live checks are in the Migration Plan.
- [The env names change] → The workflows change in the same pull request, and the README lists the new names. A run without the token fails at startup, before any scan or release, with configvalidator naming `github.token`.
- [A larger dependency tree to build and scan] → The release-tool action caches the binary on its sources and go.sum, and the weekly scan covers the tool as it does today.

## Migration Plan

- The kernelrun interruption change merges and releases first. This change's interruption task waits for it, and its pull request waits for that task.
- One pull request, `ci(tools/release): rebuild on the library modules`. It releases nothing: `tools/release` has no VERSION, and no library module changes.
- The workflows' new variables land with the tool. The first push to main after merge runs `publish` on it, but bumps no VERSION, so it proves the config, the client and the authenticated release lookups, not a release's creation or its announcement. The next merge that bumps a module's VERSION is the live check for those. If either run fails, revert the pull request; the next push repairs any missing release, as `release-ci` already guarantees.
- A manual dispatch of the weekly vulncheck workflow after merge checks `vulncheck` without waiting for the schedule.

At archive, roll into `docs/release.md`: why the tool is built on the modules and loads config per command, why GitHub writes aren't retried while the proxy announcement is, and how an interrupted run fails.

## What happened

Implemented as designed, with the deviations and review fixes recorded above. The interruption gap became its own change, add-one-shot-runners (#166), released as kernelrun 0.7.0, cli 0.6.0 and kernel 0.6.1 before task 6.1 switched `publish`, `check` and `vulncheck` to `ProvideOneShot`. The implementation review's second round, after 6.1, found nothing.

The branch carries two merges of `origin/main`, made while implementing 6.1 and kept by Saif's call, since the pull request squash-merges.

The rationale this design flagged is in `docs/release.md`, "The tool is built on the repository's own modules".

Open follow-ups, beyond those listed above: check on Dependabot's next weekly run that the `pkg` group's `go.saifmahmud.name/pkg/*` pattern catches nested modules such as `http/httpclient`; re-plan the parked add-release-provenance change on this layout.
