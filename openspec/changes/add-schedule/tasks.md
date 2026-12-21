# Tasks

One pull request: the new module `schedule` at 0.1.0, with the archive. Every sibling it requires is already
published, so nothing waits on another release. No other module changes, so no VERSION bump, README or go generate
task is owed elsewhere. schedule declares no mocked interface (tests use a hand-written Source fake), so it has no
go generate task either.

## 1. Scaffolding

- [ ] 1.1 Create `schedule/` with:
  - a `go.mod` for `go.saifmahmud.name/pkg/schedule`, with the go directive from `.go-version`, requiring at their
    published versions:
    - lock 0.4.0, kernelrun 0.6.0, fx/fxwiring 0.1.0 and config/configvalidator 0.4.0;
    - go.uber.org/fx and OpenTelemetry's trace and metric APIs, at the versions lock uses;
    - `github.com/robfig/cron/v3` v3.0.1;
    - for tests: testify, testing/locktest 0.2.0, and OpenTelemetry's SDK (`go.opentelemetry.io/otel/sdk` for the
      span recorder, `go.opentelemetry.io/otel/sdk/metric` for the metric reader) at the version lock uses;
  - a `VERSION` of 0.1.0;
  - a `Makefile` including `make/module.mk`;
  - a `schedule.go` holding only the package doc;
  - a `README.md` with the title, an overview, a Configuration section saying there is no operator config, and empty
    Exported Members and Usage sections for later groups to fill.

  Run `make gowork`, and add the `schedule` row to the root README's Modules table between redis/redislock and
  telemetry. Done when `go build ./...` passes in `schedule/`, `go.work` lists the module, and the root table's rows
  have even columns.

## 2. Schedule and entry checks

- [ ] 2.1 `validate.go`, `source.go`, `errors.go` (design Decision 4): the schedule check, `Entry` with
  `Entry.Validate` (value receiver), `ErrInvalidSchedule` and `ErrInvalidEntryKey`.
  - Refuse a `TZ=` or `CRON_TZ=` prefix before parsing.
  - Parse with `cron.ParseStandard`, and refuse a `ConstantDelaySchedule`.
  - Resolve the timezone: empty means UTC (or a given default); refuse `Local`; anything else loads with
    `time.LoadLocation`. The check keeps no cache and no package-level state; group 5's readers bring their own.
  - Set the `*cron.SpecSchedule`'s `Location` to the resolved zone.
  - Refuse an expression whose `Next` from now is zero.
  - `Entry.Validate` adds the key rule (1 to 100 bytes of letters, digits, `-`, `_`, `.` and `:`) and passes an empty
    timezone.

  The check returns the resolved schedule and location for later groups. Write a table test, with `time/tzdata`
  imported in the test, covering:
  - accepted: the five fields, `@hourly` and `@daily`, with `UTC`, `Europe/London` and empty timezones;
  - refused with `ErrInvalidSchedule`: a malformed expression, `@every 1h`, `CRON_TZ=Europe/London` with no fields
    (which must not panic), `TZ=UTC 0 * * * *`, `0 0 30 2 *`, `Local`, and an unknown zone;
  - refused with `ErrInvalidEntryKey`: an empty key, a 101-byte key, and `user@example.com`.

  Also test that a schedule resolved for Europe/Paris still computes its next tick in Paris after the test reassigns
  `time.Local` to America/New_York (restored afterwards, not parallel). Add the README rows for `Entry`, its fields,
  `Entry.Validate`, `ErrInvalidSchedule` and `ErrInvalidEntryKey`. Done when the tests run and pass.

## 3. Jobs, sources, settings and the Scheduler

- [ ] 3.1 `job.go`, `source.go`, `settings.go`, `scheduler.go`, `module.go`, `errors.go` (design Decisions 1, 7, 8
  and 10):
  - `job.go`: `Job`, `NewJob`, `NewSourceJob`, `JobOption`, `AllowOverlap`, `WithTimezone`, `ProvideJob`,
    `ProvideSource` and `JobGroup`;
  - `source.go`: `Source`;
  - `settings.go`: `Settings`, `DefaultRefreshInterval`, `WithSettings` and `AsSettings`;
  - `scheduler.go`: `Scheduler`, `New`, `Params` and `Scheduler.Refresh`, a no-op until group 5's readers exist;
  - `module.go`: the package's `fxwiring.For("schedule")`, `Module`, and the duplicate-name check over the names
    group `ProvideJob` and `ProvideSource` supply with `fx.Supply` under an unexported tag (not `fx.Private`);
  - `errors.go`: `ErrInvalidName`, re-exported from fxwiring, `ErrDuplicateJob` and `ErrDuplicateEntryKey`.

  `ProvideJob` and `ProvideSource` check names, and a job's schedule, through `fx.Error`. `Module` checks duplicate
  names while the app is built, without building any constructor. `New` re-checks names, schedules and duplicates,
  and checks the Settings, joining every problem. Test under `fxtest`:
  - a malformed name, and a 65-byte one, failing with `ErrInvalidName`;
  - a job and a source sharing a name failing with `ErrDuplicateJob`, from a graph that never starts and builds
    neither constructor, and a `Job` supplied straight into `JobGroup` under a `ProvideJob` name failing in `New`;
  - a job with `@every 1h` failing startup with `ErrInvalidSchedule`, naming it;
  - a refresh interval of -1s failing, naming `Settings.RefreshInterval`;
  - a `ProvideJob` constructor not built in a command that never injects the Scheduler.

  Also test direct construction through `New` with a hand-filled `Params`. Add the README rows for every export here.
  Done when the tests run and pass.

## 4. The loop, claims, runs and the runner

- [ ] 4.1 `loop.go`, `run.go`, `instrument.go`, `runner.go` (design Decisions 3, 5, 6, 9 and 11):
  - the timer loop over jobs, giving each run the latest tick at or before the present;
  - the claim named for the tick's zone hash (UTC hashed too) and clock time, with its TTL of the gap, 5 minutes and
    the offset at the tick minus the offset one hour after it, when positive;
  - the Scheduler's unexported `now` and `beforeFire` test seams (design Decision 12), set from `export_test.go`;
  - the run lock through `lock.Run` with a one-minute TTL;
  - the `schedule.run` span started before the claim, ending as `claimed_elsewhere` when another replica has the tick;
  - panic recovery wrapping `ErrPanicked` (in `errors.go`) on both the run-lock and the overlap path;
  - `TickFrom`, with the tick on the run's context;
  - the outcomes, logs and metrics;
  - `ProvideRunner` with `DefaultRunnerName`, returning once the loop has, and its `OnStop` wait.

  Test under `testing/synctest`, over `lock.Local`, each test sleeping to its scenario's start before starting the
  runner:
  - "Jobs run at the ticks their cron expression matches", from 10:02 to 10:17, and a command without the runner;
  - "Each tick runs on one replica", with two Schedulers on one store; a late timer after the winner finished and a
    replica resuming after three hours, both held through `beforeFire`, neither re-running a tick the other ran; and
    a replica whose `now` runs two minutes behind;
  - "A run can read its tick", for a run started late and for a context no run gave;
  - "A clock time runs at most once", including the 15-minute job through the repeated hour, and "A clock time
    daylight saving skips doesn't run", on Europe/London's 2027 changes;
  - "Timezones are named, and UTC by default", including the job built before `time.Local` is set to
    America/New_York (restored afterwards, not parallel);
  - "A tick is skipped while the job still runs", with and without `AllowOverlap`;
  - "A dead replica doesn't block later ticks", with a run lock held by an owner that never refreshes;
  - "A run stops when the app stops or its lease is lost", the lost lease through locktest's Fake failing calls
    mid-run, and the cause matching `lock.ErrLeaseLost`;
  - "A failed run doesn't stop the job", for an error, a panic, and a panic in a job that allows overlap;
  - "A lock store failure skips the tick", through the Fake;
  - "Missed ticks aren't caught up", from a start at 10:07, and a pause across three ticks held through `beforeFire`,
    running the third;
  - "Runs are traced and counted by job, never by key", for jobs, with an in-memory span recorder and metric reader,
    including lock's claim span nesting under `schedule.run`, and with no providers.

  Add the README rows for `TickFrom`, `ProvideRunner`, `DefaultRunnerName` and `ErrPanicked`. Add the Usage parts on:
  - jobs;
  - timezones, including `time/tzdata` and the daylight saving behaviour, with UTC recommended for frequent jobs and
    times outside 01:00-03:00 local otherwise;
  - overlap;
  - `TickFrom` for idempotent IDs;
  - stopping;
  - the per-service store prefix;
  - instrumentation.

  Done when the tests run and pass.

## 5. Sources

- [ ] 5.1 `source.go`, `loop.go`, `scheduler.go` (design Decision 8):
  - one reader per source, reading at start, each refresh interval and on `Refresh`, through a one-slot channel;
  - the reader checks only new or changed entries, through a zone cache of its own, recovers a panic in `Entries` as a
    failed read wrapping `ErrPanicked`, and hands its read to the loop selecting on the stop;
  - the diff by key, applied by the loop;
  - entry checks for the key rule and the schedule (through `Entry.Validate`'s rules, with the source's zone as the
    default) and repeated keys (`ErrDuplicateEntryKey`);
  - warn logs, carrying the entry's error, only for new or changed bad entries;
  - entry overlaps logged at debug;
  - the skipped-entries gauge and the source-failures counter;
  - each tick calling `Source.Run` with its key;
  - the runner also waiting for every reader before returning.

  Test under `testing/synctest`:
  - "Sources are read at start, on an interval and on request", including requests during a read leading to one more
    read, and a request without the runner returning at once;
  - "Entry changes take effect from the next tick", including a removed entry's run in flight finishing, and an entry
    moved from Europe/London to America/New_York running at 09:00 New York the day it ran at 09:00 London;
  - "An entry's tick runs its source by key";
  - "Invalid entries are skipped", matching the logged errors with `errors.Is`, including every copy of a repeated
    key;
  - "A failing source keeps its last entries", including a failed first read not holding up startup or the jobs in
    code, and a panicking read;
  - "Apps can check an entry before storing it": 2.1's table run through both `Entry.Validate` and a source listing
    each entry alone, agreeing case by case;
  - a read finishing after the runner stopped not blocking (no synctest deadlock);
  - metrics for many entries carrying no key.

  Add the Usage part on sources:
  - a store-backed Source;
  - `Entry.Validate` before storing;
  - refreshing from a broadcast handler;
  - reading the row again in `Run`;
  - the short window after an edit;
  - heavy per-entry work sent as a queue message with an ID from `TickFrom`.

  Done when the tests run and pass.

## 6. Docs check

- [ ] 6.1 Read `schedule/README.md` against the constitution's README layout:
  - title, overview and Configuration;
  - Exported Members, with every exported symbol and method;
  - Usage, with Standalone (`New` with a hand-filled `Params`, a `lock.Local` Locker and an `fxtest.NewLifecycle`) and
    With fx (lock's Module and a store, `ProvideJob`, `ProvideSource` and `ProvideRunner` in the serving command
    only).

  Done when every exported symbol has a row, the tables have even columns with no backticks in cells, and each Usage
  example compiles in a scratch program against the working tree.

## 7. Verification

- [ ] 7.1 Verification on `schedule`: `make -C schedule fix`, `make -C schedule lint`, `make -C schedule test` (race)
  and `make -C schedule vulncheck`. Done when all four pass.
- [ ] 7.2 `make sweep` across every module. If it fails, fix it and repeat 7.1 and 7.2 until it passes.

## Workflow follow-up

- Before archiving, record in design.md what actually happened, roll the design's flagged rationale into a new
  `docs/schedule.md` (design, Docs rollup at archive), and link it from the root README's docs list.
