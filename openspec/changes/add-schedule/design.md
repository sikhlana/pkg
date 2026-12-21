# Design

## Context

See proposal.md for why. What shapes the approach:

- **lock** (0.4.0) already does the cross-replica part. A `Lock` handle's `TryAcquire` takes a name once, and its
  lease can outlive the call. `Run` keeps a lease alive while a function runs, cancels the function's context with
  `ErrLeaseLost` when the lease goes, and releases it after a return or a panic. Its README already describes the
  scheduler case: take a lease and don't release it.
- **kernelrun** runs loops: a module provides the loop, and `ProvideRunner` opts a command in to running it.
- **robfig/cron v3.0.1** is the cron parser Kubernetes' CronJob controller pins. Its source settles four things
  (finding `01-robfig-dst` and the reads below were run against v3.0.1 in the module cache):
  - its engine starts a job with `startJob(e.WrappedJob)`, passing neither a context nor the scheduled time
    (`cron.go:264-277`);
  - `@every` is a `ConstantDelaySchedule`, whose `Next(t)` is `t` plus the delay (`constantdelay.go:25`), so each
    process counts its ticks from its own start;
  - a `TZ=` or `CRON_TZ=` prefix with no space after it panics the parser, which slices with `strings.Index(spec, " ")`
    when that returns -1 (`parser.go:95-99`);
  - a parsed schedule without a prefix carries the `time.Local` pointer of the moment it was parsed, and `Next`
    compares it with the current `time.Local` by pointer (`parser.go:94`, `spec.go:72-77`). If equal, it works in
    the location of the time it's given; if an app has reassigned `time.Local` since, it works in the old local zone.
    Every schedule is `*cron.SpecSchedule`, whose exported `Location` field overrides both. In a zone with daylight
    saving, `Next` skips a clock time the clocks jump over and returns a repeated clock time twice.
- The constitution's rules decide where each value lives. The cron expression is what the job's code relies on, so it
  is developer wiring, and there is no operator config: an operator keeps jobs out of a command by leaving out its
  runner. The refresh interval is tuning that's the same everywhere, so it is a developer setting with a default.

## Goals / Non-Goals

**Goals:**

- One scheduler for jobs fixed in code and for jobs an app keeps as data, sharing one timer loop, one claim path and
  one set of checks.
- Correct across replicas: once per tick, no overlap by default, even with late clocks, late timers and daylight
  saving.
- Testable without sleeping: a day of ticks runs in virtual time.

**Non-Goals:**

- Operator config, including enabling or disabling jobs per environment.
- A per-job timeout. A job wraps its own context, and a hung job shows up as counted overlapped ticks.
- Seconds, `@every`, and any interval under a minute.
- Running a clock time that daylight saving skips, as classic cron does just after the jump.
- A method to run a job now, outside its schedule. Adding it later breaks nothing.
- Storage for sources, or any import of broadcast or a database client.
- Periodic work that should run on every replica.
- Persisting the last run, or catching up ticks missed while nothing ran.
- A consumer-facing double: jobs are plain functions and sources are the app's own types, both tested directly.

## Decisions

### 1. A singleton Scheduler over lock, with a group of jobs and an opt-in runner

`var Module = wiring.Singleton(New)` provides one `*Scheduler`, and `New(s Settings, p Params) (*Scheduler, error)`
builds it without fx as well. `Params` embeds `fx.In` and holds:

- `Locker *lock.Locker`, required;
- `Jobs []Job`, tagged with `JobGroup` (`group:"schedule:job"`);
- `Logger *slog.Logger`, `TracerProvider trace.TracerProvider` and `MeterProvider metric.MeterProvider`, each
  optional.

One exported `Job` type covers both kinds, so names share one namespace and one group:

- `NewJob(name, cron string, fn func(ctx context.Context) error, opts ...JobOption) Job`;
- `NewSourceJob(name string, src Source, opts ...JobOption) Job`;
- `ProvideJob(name, cron string, constructor any, opts ...JobOption) fx.Option`, whose constructor returns the
  function, optionally followed by an error;
- `ProvideSource(name string, constructor any, opts ...JobOption) fx.Option`, whose constructor returns a `Source`,
  optionally followed by an error;
- `TickFrom(ctx context.Context) (time.Time, bool)`, the tick a run's context carries, in the item's zone, as
  `queue.DeliveryFrom` reads a delivery. A job sending work on builds an idempotent ID from it, such as a queue
  message ID of job, key and tick, which `time.Now()` can't give when the timer fires late.

`ProvideJob` and `ProvideSource` check the name, and a job's cron expression and timezone, when called, returning
`fx.Error`, as `queue.ProvideHandler` does. Each also supplies its name with `fx.Supply` under an unexported group
tag, as queue supplies its handlers' queues (not `fx.Private`, which would hide each name inside its own sibling
module), and `Module` invokes a check over that group. A duplicate among `ProvideJob` and `ProvideSource` names
therefore fails while the app is built, in every command, without building any constructor. A `Job` supplied straight
into `JobGroup` isn't covered by that check, since reading the group would build every constructor, so its duplicate
fails in `New`. The constructors themselves are built only when the Scheduler is, so a command that lists the Module
without the runner builds none of them unless something injects the Scheduler. `New` checks the names, schedules and
duplicates again for direct construction, plus the Settings, and joins every problem it finds.

`JobOption` has two options:

- `AllowOverlap()`: Decision 6.
- `WithTimezone(tz string)`: a job's zone, or a source's zone for entries that name none (Decision 4).

`ProvideRunner()` registers through `kernelrun.ProvideRunner` under `DefaultRunnerName` (`schedule`), and appends an
`OnStop` hook that waits for runs in flight (Decision 9). A command without it runs nothing.

*Alternatives:* a separate type per kind (`Job` and a source registration) would need two groups, and a duplicate
check spanning both. Options typed per kind would split `AllowOverlap` in two. A refresh interval per source was
dropped for one module-wide setting (Decision 10), so every remaining option fits both kinds.

### 2. robfig/cron v3.0.1, for its parser only

`cron.ParseStandard` parses the five standard fields and the descriptors, and `Schedule.Next` finds the next match.
That is the fiddly part: field grammar with ranges, steps and names, the rule that a restricted day-of-month and
day-of-week match with OR, and a search through months, leap years and clock changes.

- **Adoption:** Kubernetes' go.mod pins v3.0.1 for CronJob, as does mcuadros/ofelia; about 14k stars.
- **Cost:** no dependencies of its own (its go.mod has no require lines), MIT licence. osv.dev reports no advisories
  for v3.0.1 (checked 2026-12-21).
- **Maintenance:** the last release is v3.0.1 (2020-01-04) and the last commit is from 2021. The reasons that's
  acceptable: cron grammar doesn't change, nothing can rot beneath a module with no dependencies, its largest users
  still pin it, and this module uses only the parser.

*Alternatives:* netresearch/go-cron, a maintained fork, fixes the prefix panic and defaults to matching day-of-month
and day-of-week with AND, with a `DowOrDom` option restoring OR. It's a fork with far less use, and this module needs
only the parser, so robfig's adoption by Kubernetes and its lack of dependencies decide it; the prefix panic is
avoided by refusing prefixes (Decision 4). go-co-op/gocron v2 is a whole engine with its own distributed-locker interface,
which would duplicate lock and still leave the per-tick claim and source reconciling to write. Writing a parser by
hand is ruled out by the constitution.

### 3. Our own timer loop, not robfig's engine

One goroutine, started by the runner, owns a table of scheduled items. An item is a job, or one entry of a source,
with its schedule, its zone and its next tick.

1. It waits on one timer set to the earliest next tick, and on channels carrying source reads and the stop.
2. When the timer fires, it starts a run for every item whose next tick has passed. The run is given the latest tick
   at or before the present, found by stepping `Next` from the scheduled tick until it passes the present: a
   scheduled time, never `time.Now()`. It then sets each such item's next tick to `Next` of that latest tick.
3. A read from a source replaces that source's items (Decision 8).

Giving the run a scheduled tick is what lets a late timer claim the right tick. Giving it the latest one, rather than
the first missed, keeps the claimed tick within one interval of the present, so its claim is still held wherever it
ran (Decision 5), however long the replica slept. A long pause therefore runs once, for the latest tick, and nothing
is caught up. Ticks before the runner started never run, since the first next tick is `Next` of the start.

*Why not robfig's engine:* it can't tell a job its tick or give it a context (Context). Working out the tick from
`time.Now()` names the wrong tick when the timer fires over a minute late, on a suspended node say, and two replicas
then both run. Kubernetes uses only robfig's parser too, with its own loop.

Time comes from `time.Now`, through a per-Scheduler field tests can offset, and `time.NewTimer` only, so tests run
the loop under `testing/synctest` (Decision 12).

### 4. One check for cron expressions, timezones and entries

Jobs at registration and entries at each read go through one schedule check, which returns an error wrapping
`ErrInvalidSchedule`:

1. A `TZ=` or `CRON_TZ=` prefix is refused before parsing, so the parser's panic can't happen, with a message pointing
   at the timezone field. Kubernetes refuses the same prefixes now that CronJob has a `timeZone` field.
2. `cron.ParseStandard` must succeed.
3. A `ConstantDelaySchedule` (`@every`) is refused, because its ticks count from each replica's start and never line
   up across replicas, so the claim can't deduplicate them. Every schedule left is a `*cron.SpecSchedule`.
4. The timezone: empty means UTC (for an entry, the source's zone first), `Local` is refused, and anything else must
   load with `time.LoadLocation`. The check itself keeps no cache, since it also runs at registration, often at
   package init, and inside `Entry.Validate`, where a cache could only be a package-level map. Each source's reader
   keeps its own zone cache instead (Decision 8), because it re-checks entries on every read and `LoadLocation` reads
   the zone file on every call. Registration and `Entry.Validate` run once per startup or app write and load directly.
5. The check sets the schedule's `Location` field to the resolved zone, so `Next` works in that zone whatever
   `time.Local` is now or becomes (Context). The host's zone never applies, even when an app reassigns `time.Local`
   after building its jobs, as some do in main.
6. `Next` from the present must not be the zero time, which robfig returns when nothing matches within five years
   (`0 0 30 2 *`). Otherwise such a job would be accepted and never run.

The exported check is `(Entry) Validate() error`, a value-receiver method that checks the key (Decision 8), failing
with `ErrInvalidEntryKey`, and runs the schedule check on the cron expression and timezone. An empty timezone passes,
since the source supplies one. An app runs it before storing an entry, and it accepts exactly what a source's entry
accepts, alone in its read. Jobs in code need no exported check: a bad one fails startup.

The module doesn't import `time/tzdata`: Go's docs say a library shouldn't decide that for a program. The README says
that an app built on an image without zone data imports `time/tzdata` in main. The create-go-project scaffold's
distroless static image ships it.

### 5. Once per tick: a claim named for the tick's clock time and zone

Before a run, the replica takes a fresh handle on the claim name with `TryAcquire`, and never releases it:

- a job's claim is `schedule:tick:<name>:<zone>:<tick>`, and an entry's is `schedule:tick:<name>:<key>:<zone>:<tick>`;
- `<zone>` is the first 6 hex digits of the SHA-256 of the resolved zone's name, UTC included (hashing `UTC`);
- `<tick>` is the tick's local clock time in that zone, formatted `20060102T1504`;
- the zone and tick suffix is a fixed width, so no key can make two claims' names equal;
- the TTL runs from the tick to the item's following tick, plus a 5-minute margin, plus the zone's UTC offset at the
  tick minus its offset one hour after the tick, when that is positive.

Taken by someone else: the tick ran or is running elsewhere, and the replica ends it there (Decision 9). An error: the
tick doesn't run and is counted as `lock_failed`, because running unclaimed could run it twice.

**Why the clock time:** keyed by the UTC instant, a clock time that daylight saving repeats gets two distinct claims,
and robfig returns both (finding `01-robfig-dst`: `30 1 * * *` in Europe/London fires at 00:30Z and 01:30Z on 31
October 2027). Keyed by the clock time, the second finds the first's claim. The cost: in such a zone, a job running
hourly or more often also skips the repeated hour's ticks. Jobs in UTC are unaffected, since there the clock time and
the instant agree.

**Why the zone too:** without it, an entry that ran at 09:00 Europe/London and is then moved to America/New_York
would find its 09:00 New York tick, the same clock-time label, already claimed, and drop it silently. Six hex digits
are enough to tell one entry's old and new zones apart.

**Why that TTL:** the claim has to outlive every replica's attempt at the same tick. Replicas fire within clock skew
of each other, and a replica later than the item's interval claims a newer tick instead (Decision 3), so the gap to
the following tick plus 5 minutes covers them, as long as replicas' clocks stay within 5 minutes of each other. Only
a fall-back needs more: the repeated clock time comes back at most an hour later, by the size of the offset drop.
Comparing the offset at the tick with the offset exactly one hour later includes that endpoint, which matters: a
15-minute job's 01:00 BST tick (00:00Z) repeats at 01:00 GMT (01:00Z), exactly an hour on. A daily or hourly job in
the repeated hour is covered by the gap alone, since its following tick is the repeat itself; the extra time is for
jobs running more often than hourly. Only ticks in the hour before a fall-back get it, so a frequent job keeps about
one live claim, not an hour's worth.

**Why a never-released claim:** a replica whose clock or timer runs late still finds the claim after the winner has
finished. lock's own pattern, one name with a lease as long as the interval, has two holes. A run longer than the
lease overlaps the next tick. And when every replica's clock runs ahead of the store's by more than the margin, a tick
is missed.

lock names allow 200 bytes. Names are capped at 64 bytes (Decision 7) and keys at 100 (Decision 8), so the longest
claim name is 14 + 64 + 1 + 100 + 1 + 6 + 1 + 13 = 200 bytes.

### 6. No overlap by default, through lock.Run

After the claim, a job that doesn't allow overlap runs through `Locker.Lock("schedule:run:<name>[:<key>]",
time.Minute).Run(ctx, fn)`.

- **Held:** the tick is skipped and counted as `overlapped`, logged at warn for a job and at debug for an entry, since
  a slow per-tenant `Run` would otherwise log once per entry per tick and the counter already carries the signal.
  The claim comes first, so a skipped tick is consumed and no other replica runs it instead.
- **Keep-alive:** lock refreshes the lease every 20 seconds while the job runs. A replica that dies frees the job
  within a minute, and a lease lost mid-run cancels the job's context with `ErrLeaseLost`.
- **`AllowOverlap()`:** skips the run lock, so the run starts right after the claim.

The one-minute TTL is an unexported constant rather than a setting. It only bounds how long a dead replica blocks its
job, and nobody needs that to differ.

**Why skip by default:** the jobs this module is for (purges, reapers, cache warming) race with themselves when two
runs overlap. An overlap means the job is too slow for its interval, and a counted skip shows that. Kubernetes,
ofelia and Laravel allow overlap by default. Laravel makes preventing it opt-in partly because its overlap lock
outlives a crash by 24 hours; keep-alive removes that cost.

### 7. Names

Job and source names pass fxwiring's `CheckName` (lowercase letters, digits, `-` and `_`) and a 64-byte cap, failing
with `ErrInvalidName`, fxwiring's sentinel re-exported, with the cap's detail in the wrapping message. A name
registered twice, whatever its kind, fails with `ErrDuplicateJob`. No name reaches operator config, but each lands in
lock names, logs and metric labels, so the instance rule fits.

### 8. Sources: read, diff, run by key

```go
type Source interface {
	Entries(ctx context.Context) ([]Entry, error)
	Run(ctx context.Context, key string) error
}

type Entry struct {
	Key      string
	Cron     string
	Timezone string
}
```

**Reads.** Each source gets its own reader goroutine, started by the runner. It reads once at start, then every
refresh interval and on `Scheduler.Refresh()`. It checks the entries itself, re-checking only those new or changed
since its last read and loading zones through a cache of its own, so parsing and zone loading stay off the loop
goroutine and no state is shared between sources or kept at package level. It then hands the checked read to the
loop, selecting on the stop as it does, so a read finishing after the loop has exited never blocks.

- **Refresh requests:** `Refresh` puts a signal in each reader's one-slot channel without blocking, so requests made
  during a read lead to exactly one more. Without the runner there are no readers, and the call does nothing.
- **Hanging reads:** a read that hangs holds up only its own source. The source bounds its own calls, as it bounds
  `Run`.
- **Panicking reads:** the reader isn't a kernelrun runner, so nothing above it would recover a panic in `Entries`.
  It recovers one itself and treats it as a failed read, wrapping `ErrPanicked`, logged with its stack.

**The diff.** The loop applies each read by key:

- a new key is scheduled from the present;
- a key whose cron expression or zone changed is rescheduled from the present;
- an unchanged key keeps its next tick;
- a key that's gone is dropped, and a run of it in flight finishes on its own context.

**Bad entries.** An entry is skipped when:

- its key is empty, over 100 bytes, or holds a character other than a letter, a digit, `-`, `_`, `.` or `:` (lock's
  name characters): `ErrInvalidEntryKey`;
- its schedule fails Decision 4's check: `ErrInvalidSchedule`;
- or its key appears more than once in the read, which skips every copy, since there's no telling which is right:
  `ErrDuplicateEntryKey`.

The first two are exactly what `Entry.Validate` reports. A skipped entry is logged at warn with its error when it
first appears or changes, not on every read, and the number skipped in the latest read is reported per source as a
gauge.

**Failures.** A failed or panicking read keeps the last good entries, is logged at error and counted, and the reader
tries again at the next interval or request. A source that fails its first read starts with no entries. Startup never
waits on a source.

**Runs.** A tick of an entry calls `src.Run(ctx, key)` at tick time, so the app reads its row afresh. A row deleted or
disabled since the last read then returns nil, and nothing needs a skip sentinel. Each replica holds the entries of its
own last read. After an edit, replicas can briefly disagree about an entry's schedule, until each has read again.
Refreshing on a broadcast keeps that to milliseconds; the interval alone keeps it under a minute.

### 9. Runs and stopping

Each due item runs in its own goroutine, on a context derived from the runner's and carrying the tick for `TickFrom`.
Every step runs inside a `schedule.run` span, started before the claim, so lock's claim and run-lock spans nest under
it rather than standing alone as root spans on every replica:

1. Claim (Decision 5). Taken elsewhere: end the span with outcome `claimed_elsewhere` and stop, with no log and no
   count, since every replica but one takes this path every tick.
2. Take the run lock (Decision 6), unless the job allows overlap.
3. Call the function, a job's or `src.Run(ctx, key)`, through a wrapper that recovers a panic, on both paths: inside
   the function handed to `lock.Run`, so lock releases normally instead of re-raising it, and directly when the job
   allows overlap. The panic becomes an error wrapping `ErrPanicked`, and it's logged with its stack.
4. Record the outcome:
   - `succeeded`;
   - `failed` (an error, including `ErrLeaseLost`);
   - `panicked`;
   - `overlapped`;
   - `lock_failed`.
5. Log at error for `failed`, `panicked` and `lock_failed`, and for `overlapped` as Decision 6 says.

The span carries `schedule.job`, `schedule.key` for an entry, `schedule.tick` (the tick's instant, RFC 3339) and
`schedule.outcome`, and it is marked failed for `failed`, `panicked` and `lock_failed`. Every replica records one per
tick per item; sampling keeps that in check, as it does for lock's spans.

**Stopping.** When the runner's context ends:

1. The loop stops its timer and starts no further tick. The readers stop, and a read finishing late selects the stop
   instead of blocking on the loop (Decision 8).
2. The run contexts end with the runner's, so jobs see cancellation.
3. The runner returns once the loop and every reader have returned.
4. The `OnStop` hook `ProvideRunner` appends waits for runs in flight until its own context ends, as queue's worker
   drains. The runner's constructor takes the Scheduler, which takes the Locker, so this hook is appended after the
   Locker's and runs before the Locker closes the store, as queue's runner documents for its own hooks.

A run still going at the stop deadline is abandoned. Its claim was never going to be released, and its run lock
expires within a minute.

### 10. Settings

`Settings{RefreshInterval time.Duration}`, tagged `validate:"gte=0"`, comes through `WithSettings` and `AsSettings`,
built on fxwiring. Zero means `DefaultRefreshInterval`, one minute, through an unexported resolver. `New` checks it
with configvalidator, so a negative value names `Settings.RefreshInterval`.

### 11. Telemetry

The instrumentation scope is `go.saifmahmud.name/pkg/schedule`. With providers absent, it uses no-ops and never reads
the globals, as lock does.

- `schedule.runs`, a counter by `schedule.job` and `schedule.outcome`, for every outcome but `claimed_elsewhere`,
  which appears only on spans.
- `schedule.run.duration`, a histogram in seconds, by the same attributes, for runs that started (`succeeded`,
  `failed` and `panicked`).
- `schedule.source.failures`, a counter by `schedule.job`.
- `schedule.entries.skipped`, a gauge by `schedule.job`: the entries skipped as invalid in the source's latest read.

`schedule.job` holds the job or source name. Entry keys appear only on spans, since keys are per tenant or per row and
would explode the series count, as lock keeps lock names off its metrics.

### 12. Tests

- **Virtual time:** the loop runs under `testing/synctest`, as password, llmclient, configvalue and tlsconfig already
  do, so a day of ticks takes no real time.
- **Replicas:** two Schedulers, each over its own Locker on one shared `lock.Local`, stand for two replicas.
- **Store faults:** `testing/locktest`'s Fake holds names for another owner, and fails calls to simulate an
  unreachable store. It's lock's double, not schedule's, so the rule against a module importing its own double doesn't
  apply.
- **The bubble's clock:** a synctest bubble starts at 2000-01-01T00:00Z and its clock can't be set. Each test sleeps
  to its scenario's start, such as 10:02 or a day before a 2027 clock change, before starting the runner. Sleeping
  with nothing else running is instant, whereas a running scheduler would tick through every year in between.
- **Clock changes:** tests use Europe/London's 2027 changes, as the spec's scenarios do, and import `time/tzdata` so
  they don't depend on the host's zone data.
- **The local zone:** the test that reassigns `time.Local` builds its job first, then sets `time.Local` to
  America/New_York, then asserts the ticks, restoring it afterwards and running not in parallel.
- **Late timers and skewed clocks:** in a bubble every replica's timer fires at the same virtual instant, and work
  takes no virtual time, so lateness needs two test seams. Both are unexported fields on each Scheduler, set from
  `export_test.go`, never package variables:
  - `beforeFire func()`, called by the loop after its timer fires and before it handles the fired items. A test
    blocks it on a channel to hold one replica while the other runs ticks to completion, or while the bubble's clock
    moves three hours on, then releases it. This reaches Decision 3's latest-tick code, which a fresh start never
    does.
  - `now func() time.Time`, defaulting to `time.Now`, which every reading of the present goes through. A test gives
    one replica `time.Now().Add(-2 * time.Minute)` to stand for a clock running behind.
- **Doubles:** a `Source` is a small hand-written fake in the tests, so there's no gomock interface and no
  `go generate` step.

## Risks / Trade-offs

- [robfig/cron is unmaintained] → Only its parser and `Next` are used. Tests pin the behaviour this design relies on
  (the descriptors, the OR rule, clock changes, the five-year limit), so a fork or replacement shows up any difference.
- [A frequent job in a zone with daylight saving loses the repeated hour's ticks] → It's documented. The README
  recommends UTC for anything running hourly or more often.
- [A clock time daylight saving skips doesn't run that day] → It's documented. The README says to schedule outside
  01:00-03:00 local in such a zone, or to use UTC.
- [Replicas briefly disagree about an entry after an edit] → Refresh on a broadcast. The window is bounded by the
  refresh interval either way.
- [Two services sharing one lock store with the same job names would claim each other's ticks] → The README tells
  each service to use its own store prefix, such as redislock's key prefix.
- [Many entries due at one tick, such as every tenant at midnight] → Each run is a goroutine and two lock calls per
  replica. The README recommends that heavy per-entry work send a queue message from `Run`. A cap on concurrent runs
  can come later if a service needs one.
- [A source that hangs] → It holds up only its own reads. The source bounds its own calls.
- [Claims take room in the lock store, which redislock runs with noeviction] → An item holds about one live claim at a
  time, the current tick's, and two in the 5 minutes after its next tick (an hour longer only before a fall-back), so a
  source of 10k entries costs about 10k to 20k small keys. Claims for monthly or yearly jobs live a month or a year,
  one key each.

## Migration Plan

A new module: merging releases schedule 0.1.0, and services adopt it by listing it. Nothing else changes, so rollback
is reverting the pull request. All its sibling dependencies are already published, so it is one pull request with the
archive.

## Docs rollup at archive

Flagged for `docs/schedule.md`:

- why the loop is our own on robfig's parser;
- why the claim is named for the clock time and never released;
- why overlap is skipped by default;
- why sources are read and diffed rather than pushed;
- what daylight saving does to a schedule;
- why a run carries its tick, for idempotent work sent on.
