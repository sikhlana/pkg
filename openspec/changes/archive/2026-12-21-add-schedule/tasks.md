# Tasks

One pull request: the new module `schedule` at 0.1.0, with the archive. Every sibling it requires is already
published, so nothing waits on another release. No other module changes, so no VERSION bump, README or go generate
task is owed elsewhere. schedule declares no mocked interface (tests use a hand-written Source fake), so it has no
go generate task either.

## 1. Scaffolding

- [x] 1.1 Create `schedule/` with:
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

- [x] 2.1 `validate.go`, `source.go`, `errors.go` (design Decision 4): the schedule check, `Entry` with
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

- [x] 3.1 `job.go`, `source.go`, `settings.go`, `scheduler.go`, `module.go`, `errors.go` (design Decisions 1, 7, 8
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

- [x] 4.1 `loop.go`, `run.go`, `instrument.go`, `runner.go` (design Decisions 3, 5, 6, 9 and 11):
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

- [x] 5.1 `source.go`, `loop.go`, `scheduler.go` (design Decision 8):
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

- [x] 6.1 Read `schedule/README.md` against the constitution's README layout:
  - title, overview and Configuration;
  - Exported Members, with every exported symbol and method;
  - Usage, with Standalone (`New` with a hand-filled `Params`, a `lock.Local` Locker and an `fxtest.NewLifecycle`) and
    With fx (lock's Module and a store, `ProvideJob`, `ProvideSource` and `ProvideRunner` in the serving command
    only).

  Done when every exported symbol has a row, the tables have even columns with no backticks in cells, and each Usage
  example compiles in a scratch program against the working tree.

## 7. Verification

- [x] 7.1 Verification on `schedule`: `make -C schedule fix`, `make -C schedule lint`, `make -C schedule test` (race)
  and `make -C schedule vulncheck`. Done when all four pass.
- [x] 7.2 `make sweep` across every module. If it fails, fix it and repeat 7.1 and 7.2 until it passes.

## 8. Review fixes, round 1

- [x] 8.1 Export `Scheduler.Serve` (today's serve) and `Scheduler.Stop` (today's wait), which `ProvideRunner` calls; add
  their README rows; make the Standalone section run the Scheduler (start the lifecycle, Serve until a context ends,
  Stop); test the standalone flow; record the addition in design.md Decisions 1 and 9. Done when the test runs and
  passes and the README examples compile.
- [x] 8.2 Finding 1: `New` refuses a job with a nil function or a source with a nil `Source` with a new exported
  `ErrNothingToRun` (errors.go, README row), naming the job and joined with its other problems; job versus source
  decided by `sourced` everywhere. Tests through the fx path, the reviewer's kernelrun repro, and direct `New`, for both
  kinds.
- [x] 8.3 Finding 2: the `stopped` outcome for a run, a claim or a run-lock acquire cut off by the run's own context
  ending, logged at info, counted, its duration recorded when the function started, its span not marked failed; design
  Decisions 9 and 11 and the spec scenario "A run cut off by the stop isn't a failure". Tests for a run returning its
  context's error, with and without overlap, and for a claim and a run lock the stop cuts off.
- [x] 8.4 Finding 3: only `lock.ErrLeaseLost` turns a nil return into `failed`; a failed release alone leaves the
  outcome; design Decision 9. Test through a store whose run-lock releases fail.
- [x] 8.5 Finding 4: compare a repeated key's copies regardless of order. Test with copies listed in alternating order,
  one warning per copy in total.
- [x] 8.6 Finding 5 and the pushback: record in design.md why errors are logged with `slog.Any`, the min-heap as noted,
  not acted on, and the round's fixes in a review record.
- [x] 8.7 Re-run 7.1 on `schedule` and 7.2's sweep. Done when both pass.

## 9. Review fixes, round 2

- [x] 9.1 Finding 1: `ErrNothingToRun` also for a `Source` that's a nil pointer, func, map, slice or channel inside the
  interface; godoc and README say typed nils are caught. Tests through `ProvideSource` (the reviewer's kernelrun repro)
  and `NewSourceJob`.
- [x] 9.2 Finding 2: `Stop` warns of abandoned runs only when a run is still in flight at its deadline. Test calling
  `Stop` with an already-ended context and no runs, asserting no warning.
- [x] 9.3 Record round 2 in design.md's Review record.
- [x] 9.4 Re-run 7.1 on `schedule` and 7.2's sweep. Done when both pass.

## 10. Review fixes, round 3

- [x] 10.1 Finding 1: `Serve` returns once the loop has, without waiting for a reader still inside `Entries`; `Stop`
  waits for runs and readers alike. Update design Decision 9's stopping steps and `Serve`'s and `Stop`'s godoc and
  README rows. The reviewer's repro as a real test: a hand-built Scheduler whose source's `Entries` ignores its
  context.
- [x] 10.2 Finding 2: `Stop` stops waiting `stopReserve` (1s) before its context's deadline, or when it ends without
  one, then logs the runs and reads still going at warn. Godoc says what it leaves; tests with a deadline, a deadline
  under a second away and no deadline, each with a run ignoring cancellation; design Decision 9.
- [x] 10.3 Finding 3: rewrap `ProvideSource`'s godoc at 120.
- [x] 10.4 Record round 3, and the four points noted, not acted on, in design.md's Review record.
- [x] 10.5 Re-run 7.1 on `schedule` and 7.2's sweep. Done when both pass.

## 11. Review fixes, round 4

- [x] 11.1 Finding 1: `ProvideJob` checks the name and the cron syntax that needs no zone when called, and
  `ProvideSource` the name; the timezone and the never-fires check move to `New`. Update design Decisions 1 and 4, the
  godoc and the README so the `time/tzdata` advice holds. Tests: a zone that doesn't load builds without a call-time
  error and fails startup with `ErrInvalidSchedule` naming the job, for both helpers; a malformed name, `@every`, a
  prefix and a malformed expression still fail when the helper is called.
- [x] 11.2 Finding 2: the claim looks two hours ahead for a fall-back, through an unexported constant; correct design
  Decision 5. Test: an hourly job through Antarctica/Troll's two-hour fall-back.
- [x] 11.3 Record round 4, and the three points noted, not acted on, in design.md's Review record.
- [x] 11.4 Re-run 7.1 on `schedule` and 7.2's sweep. Done when both pass.

## 12. Review fixes, round 5

- [x] 12.1 Finding 1: the claim's context carries a deadline at the run's following tick; a claim cut off by it doesn't
  run the tick and counts as `lock_failed` (or `stopped` when the run's own context ended). Record in design Decision
  5. Test with a store whose claim acquire blocks until its context ends: no run, and `lock_failed` once the following
  tick passes.
- [x] 12.2 Finding 2: check keys before counting repeats, so an invalid key is skipped with `ErrInvalidEntryKey`
  whether or not it repeats. Test with two empty keys.
- [x] 12.3 Finding 3: a function that exits through `runtime.Goexit` fails with a new exported `ErrExited` (errors.go,
  README row), logged and counted. Test under the run lock and allowing overlap.
- [x] 12.4 Record round 5, and `latest`'s walk as noted, not acted on, in design.md's Review record.
- [x] 12.5 Re-run 7.1 on `schedule` and 7.2's sweep. Done when both pass.

## 13. Review fixes, round 6

- [x] 13.1 Finding 1: name the claim by the UTC instant of the tick's clock time's first occurrence, dropping the zone
  hash, with the TTL rule as it is; update design Decision 5 and the READMEs. Test: a job moved from UTC to
  Europe/London in winter, one replica on each zone, runs the 10:00 tick once; the DST, Troll and timezone-change tests
  still pass.
- [x] 13.2 Finding 2: inside the run lock's callback, check the following tick before calling the function; a late run
  lock counts as `lock_failed` (or `stopped` when the run's own context ended). Record in design Decision 6. Test with
  a store whose first run-lock acquire stalls until after the following tick.
- [x] 13.3 Record round 6, and the two points raised again, in design.md's Review record.
- [x] 13.4 Re-run 7.1 on `schedule` and 7.2's sweep. Done when both pass.

## 14. Review fixes, round 7

- [x] 14.1 Finding 1, go.mod: require `github.com/alitto/pond/v2` v2.7.3.
- [x] 14.2 Finding 1, config.go: `Config{Concurrency int}` (`mapstructure:"concurrency"`, `validate:"gte=0"`),
  `DefaultConcurrency = 100` with an unexported resolver; `New(cfg Config, s Settings, p Params)`, the Module taking
  Config from the graph.
- [x] 14.3 Finding 1, the cap: one pond pool per `Serve`, sized by the resolved concurrency, with an unbounded queue;
  every handed-over tick in flight for `Stop` until it ends; a tick getting a slot after the stop is `stopped` without
  claiming or logging; one starting at or after its following tick, or taking its run lock only then, is the new
  outcome `late`, logged at warn and counted. Tests: concurrency 2 with three jobs due together; the default of 100;
  a tick still waiting at its following tick is late; waiting ticks at the stop are stopped; the validate tag refuses
  a negative value.
- [x] 14.4 Finding 1, docs: the README's Configuration table, Config and DefaultConcurrency rows, both Usage examples;
  the spec requirement "Runs are capped per replica"; the proposal's What Changes and Impact; design's Context,
  Non-Goals, Decisions 1, 3, 6, 9, 11 and the new 13, and Risks.
- [x] 14.5 Finding 2: narrow the root README row's timezone-change promise to the same instant.
- [x] 14.6 Finding 3: describe `claimed_elsewhere` as the tick's claim already held, in godoc, span doc and README.
- [x] 14.7 Finding 4: covered by 14.3's clock check before claiming.
- [x] 14.8 Finding 5: consult the current read's results too, so identical copies of a bad entry log once. Test it.
- [x] 14.9 Record round 7, and the two points noted, not acted on, in design.md's Review record.
- [x] 14.10 Re-run 7.1 on `schedule` and 7.2's sweep. Done when both pass.

## 15. Review fixes, round 8

- [x] 15.1 Finding 1: cap each of the loop's waits at a minute and re-read the clock on every wake; record in design
  Decision 3. Test that a job whose next tick is a day away has the loop waking once a minute and firing nothing
  early.
- [x] 15.2 Finding 2: a claim the following tick cuts off with `context.DeadlineExceeded` is `late`, not
  `lock_failed`. Test with a slot freed just before the following tick and a slow claim; the round 5 stalled-claim test
  now expects `late` too.
- [x] 15.3 Finding 3: build the pool without pond's panic recovery; recover around the attempt into `panicked`, and
  around the whole run into an error log with the stack. Test with a store that panics in `Acquire`.
- [x] 15.4 Finding 4: an exported `ErrLate` (errors.go, README row), wrapped in every late path and matched in the
  tests.
- [x] 15.5 Finding 5: fix the proposal's claim wording, and drop round notes from the proposal and design's Decisions,
  leaving the history in the Review record.
- [x] 15.6 Record round 8, and the point raised again, in design.md's Review record.
- [x] 15.7 Re-run 7.1 on `schedule` and 7.2's sweep. Done when both pass.

## 16. Review fixes, round 9

- [x] 16.1 Log an entry's `lock_failed` and `late` ticks at debug, as its overlapped ones are, keeping a job's at error
  and warn; note it in design Decision 9 and the README. Test both outcomes for an entry.
- [x] 16.2 Re-run 7.1 on `schedule` and 7.2's sweep. Done when both pass.

## Workflow follow-up

- Before archiving, record in design.md what actually happened, roll the design's flagged rationale into a new
  `docs/schedule.md` (design, Docs rollup at archive), and link it from the root README's docs list.
