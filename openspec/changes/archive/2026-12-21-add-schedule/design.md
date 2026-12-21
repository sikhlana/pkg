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
  is developer wiring, not operator config: an operator keeps jobs out of a command by leaving out its runner. The
  refresh interval is tuning that's the same everywhere, so it is a developer setting with a default. The cap on runs
  in progress per replica follows from the capacity of the lock store and the app's stores, so it is operator config
  by rule 2, as queue's concurrency is (Decision 13).

## Goals / Non-Goals

**Goals:**

- One scheduler for jobs fixed in code and for jobs an app keeps as data, sharing one timer loop, one claim path and
  one set of checks.
- Correct across replicas: once per tick, no overlap by default, even with late clocks, late timers and daylight
  saving.
- Testable without sleeping: a day of ticks runs in virtual time.

**Non-Goals:**

- Operator config beyond the per-replica cap (Decision 13), including enabling or disabling jobs per environment.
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

`var Module = wiring.Singleton(New)` provides one `*Scheduler`, and `New(cfg Config, s Settings, p Params)
(*Scheduler, error)` builds it without fx as well; `Module` takes the `Config` from the graph (Decision 13), and `New`
trusts it, as validated where it was loaded. `Params` embeds `fx.In` and holds:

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

`ProvideJob` and `ProvideSource` check the name, and a job's cron expression's syntax (a TZ= or CRON_TZ= prefix,
parsing, `@every`), when called, returning `fx.Error`, as `queue.ProvideHandler` does. Loading the timezone and the
never-fires check wait for `New`, still failing startup with `ErrInvalidSchedule` naming the job, because the
helpers often run in a package-level var, and Go initialises packages in import-path order once their imports are
done, so an app package under a domain path initialises before `time/tzdata`, which the README tells apps to import in
main, and a valid zone would fail to load on an image without zone data.

Each also supplies its name with `fx.Supply` under an unexported group tag, as queue supplies its handlers' queues (not
`fx.Private`, which would hide each name inside its own sibling module), and `Module` invokes a check over that group. A
duplicate among `ProvideJob` and `ProvideSource` names therefore fails while the app is built, in every command, without
building any constructor. A `Job` supplied straight into `JobGroup` isn't covered by that check, since reading the group
would build every constructor, so its duplicate fails in `New`. The constructors themselves are built only when the
Scheduler is, so a command that lists the Module without the runner builds none of them unless something injects the
Scheduler. `New` checks the names, schedules and duplicates again for direct construction, plus the Settings, and joins
every problem it finds.

`JobOption` has two options:

- `AllowOverlap()`: Decision 6.
- `WithTimezone(tz string)`: a job's zone, or a source's zone for entries that name none (Decision 4).

`ProvideRunner()` registers through `kernelrun.ProvideRunner` under `DefaultRunnerName` (`schedule`), and appends an
`OnStop` hook that waits for runs in flight (Decision 9). A command without it runs nothing.

The runner's body and its stop hook are exported, as queue's `Worker` exports its own, so a Scheduler built with `New`
runs without fx. `Scheduler.Serve(ctx) error` runs the loop and a reader per source until ctx ends, returning once the
loop has, without waiting for a read still under way; it runs once at a time per Scheduler, since claims still keep a
tick to one run but a second concurrent Serve would duplicate the loop and every read. `Scheduler.Stop(ctx) error` waits
for runs and reads still going until its reserve before ctx's deadline (Decision 9), abandoning the rest.
`ProvideRunner` calls the same two. `New` also refuses a job with no function, or a source with no `Source` (a
`ProvideSource` constructor that returned nil), with `ErrNothingToRun`, naming it and joined with its other problems; a
job is told from a source by how it was built, never by which field is set.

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
2. When the timer fires, it starts a run, through the capped pool of Decision 13, for every item whose next tick has
   passed. The run is given the latest tick at or before the present, found by stepping `Next` from the scheduled
   tick until it passes the present: a scheduled time, never `time.Now()`. It then sets each such item's next tick to
   `Next` of that latest tick.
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

**Why the loop wakes at least once a minute:** a Go timer counts monotonic time, which stops while a host is suspended
or a VM is paused and ignores a wall-clock step, while ticks and the present are wall-clock. One timer for a day-long
gap would then fire a due tick only once the rest of the old sleep had passed, not on wake. So each wait is capped at a
minute, an unexported constant, and every wake re-reads the clock, firing what's due or re-arming: a suspend or a
clock step delays a tick by at most a minute.

### 4. One check for cron expressions, timezones and entries

Jobs at registration and entries at each read go through one schedule check, which returns an error wrapping
`ErrInvalidSchedule`:

1. A `TZ=` or `CRON_TZ=` prefix is refused before parsing, so the parser's panic can't happen, with a message pointing
   at the timezone field. Kubernetes refuses the same prefixes now that CronJob has a `timeZone` field.
2. `cron.ParseStandard` must succeed.
3. A `ConstantDelaySchedule` (`@every`) is refused, because its ticks count from each replica's start and never line
   up across replicas, so the claim can't deduplicate them. Every schedule left is a `*cron.SpecSchedule`.
4. The timezone: empty means UTC (for an entry, the source's zone first), `Local` is refused, and anything else must
   load with `time.LoadLocation`. The check itself keeps no cache, since it also runs in `New` and inside
   `Entry.Validate`, where a cache could only be a package-level map. Registration, often at package init, runs only
   steps 1 to 3, which need no zone data. Each source's reader keeps its own zone cache instead (Decision 8), because it
   re-checks entries on every read and `LoadLocation` reads the zone file on every call. `New` and `Entry.Validate` run
   once per startup or app write and load directly.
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

### 5. Once per tick: a claim named for the instant the tick's clock time first occurs

Before a run, the replica takes a fresh handle on the claim name with `TryAcquire`, and never releases it:

- a job's claim is `schedule:tick:<name>:<instant>`, and an entry's is `schedule:tick:<name>:<key>:<instant>`;
- `<instant>` is the UTC instant of the first occurrence of the tick's clock time in its zone, formatted
  `20060102T1504Z`: the tick's own instant, or, when the zone's UTC offset fell within two hours before the tick and
  the clock time read the same before the fall, that earlier instant;
- the instant suffix is a fixed width, so no key can make two claims' names equal;
- the TTL runs from the tick to the item's following tick, plus a 5-minute margin, plus the zone's UTC offset at the
  tick minus its offset two hours after the tick, when that is positive.

The claim's context carries a deadline at the item's following tick, on the Scheduler's clock: a claim stuck in a
partition, against a store bounded only by its context's deadline as a single-node Redis is, could otherwise land after
every replica's claim had expired, the following tick plus the margin, and run the tick again. A claim that hasn't
landed by then is stale; every replica's claim on the tick is still held until then, even with a clock up to 5 minutes
behind. One the deadline cuts off is `late`, whatever held it up, a slot freed just before the following tick or a
stalled store, since nothing tells them apart, or `stopped` when the run's own context had ended; lock's owner-checked
release on an unknown outcome removes a claim that may have landed.

Taken by someone else: the tick ran or is running elsewhere, and the replica ends it there (Decision 9). An error: the
tick doesn't run and is counted as `lock_failed`, because running unclaimed could run it twice.

**Why the first occurrence:** keyed by the tick's own instant, a clock time that daylight saving repeats gets two
distinct claims, and robfig returns both (finding `01-robfig-dst`: `30 1 * * *` in Europe/London fires at 00:30Z and
01:30Z on 31 October 2027). Keyed by its first occurrence, both name 00:30Z, and the second finds the first's claim.
The cost: in such a zone, a job running hourly or more often also skips the repeated hour's ticks. Jobs in UTC are
unaffected, since there every clock time occurs once.

**Why an instant, not the clock time and zone:** an entry moved from Europe/London to America/New_York must run its
09:00 New York tick the day it ran 09:00 London, and an instant keeps those apart, since they're different instants
(08:00Z and 13:00Z). A name of the clock time and a hash of the zone would keep them apart too, but would also split
two zones that put a tick on the same instant (UTC and Europe/London in winter, London and Lisbon at any time): after
a timezone change, replicas still holding the old read would claim a different name for the same instant, both claims
would succeed, and the tick would run twice once the first run freed its run lock. Named by the instant, they share
one claim.

**Why that TTL:** the claim has to outlive every replica's attempt at the same tick. Replicas fire within clock skew
of each other, and a replica later than the item's interval claims a newer tick instead (Decision 3), so the gap to
the following tick plus 5 minutes covers them, as long as replicas' clocks stay within 5 minutes of each other. Only
a fall-back needs more: the repeated clock time comes back later by the size of the offset drop, at most two hours
in current zone data (Antarctica/Troll falls from +02 to +00), so the claim looks
that far ahead, through an unexported constant. Comparing the offset at the tick with the offset exactly that long
after includes the endpoint, which matters: a 15-minute job's 01:00 BST tick (00:00Z) repeats at 01:00 GMT (01:00Z),
exactly an hour on, and Troll's 01:00 +02 (23:00Z) at 01:00 +00 (01:00Z), exactly two. A daily job in the repeated
hours, or an hourly one where the fall is an hour, is covered by the gap alone, since its following tick is the repeat
itself; the extra time is for jobs running more often, and for hourly jobs in Troll. Only ticks within two hours before
a fall-back get it, so a frequent job keeps a few hours' worth of claims at most once a year.

**Why a never-released claim:** a replica whose clock or timer runs late still finds the claim after the winner has
finished. lock's own pattern, one name with a lease as long as the interval, has two holes. A run longer than the
lease overlaps the next tick. And when every replica's clock runs ahead of the store's by more than the margin, a tick
is missed.

lock names allow 200 bytes. Names are capped at 64 bytes (Decision 7) and keys at 100 (Decision 8), so the longest
claim name is 14 + 64 + 1 + 100 + 1 + 14 = 194 bytes.

### 6. No overlap by default, through lock.Run

After the claim, a job that doesn't allow overlap runs through `Locker.Lock("schedule:run:<name>[:<key>]",
time.Minute).Run(ctx, fn)`.

- **Held:** the tick is skipped and counted as `overlapped`, logged at warn for a job and at debug for an entry, since
  a slow per-tenant `Run` would otherwise log once per entry per tick and the counter already carries the signal.
  The claim comes first, so a skipped tick is consumed and no other replica runs it instead.
- **Keep-alive:** lock refreshes the lease every 20 seconds while the job runs. A replica that dies frees the job
  within a minute, and a lease lost mid-run cancels the job's context with `ErrLeaseLost`.
- **`AllowOverlap()`:** skips the run lock, so the run starts right after the claim.
- **A late run lock:** `Lock.Run`'s acquire is bounded only by the run's context, which has no deadline, since one
  would cut the job off too. So a store that stalls just after the claim landed, a single-node Redis in a partition
  say, could hand over the run lock hours later, run the stale tick, which `TickFrom` still gives, and skip the current
  one as overlapped. Inside `Run`'s callback, before calling the function, the run checks the Scheduler's clock
  against the item's following tick: once it has passed, the function isn't called, and the tick counts as `late`,
  its error wrapping `ErrLate`, or `stopped` when the run's own context had ended.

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
  `Run`. At the stop it holds nothing up either: `Serve` returns without waiting for it, and `Stop` gives up on it with
  its reserve left (Decision 9).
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
- or its valid key appears more than once in the read, which skips every copy, since there's no telling which is
  right: `ErrDuplicateEntryKey`. Keys are checked first, so two entries sharing an invalid key, two
  rows with an empty tenant column say, are each reported as `ErrInvalidEntryKey`, the real fault, not hidden as a
  repeat. The reader keeps each entry's check by the whole entry, so such copies are told apart and logged once.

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
   allows overlap. The panic becomes an error wrapping `ErrPanicked`, and it's logged with its stack. The wrapper runs
   the function in a goroutine of its own, with a returned flag in that goroutine's defer, so a
   function exiting through `runtime.Goexit`, as t.FailNow does, ends only that goroutine and fails with `ErrExited`,
   logged and counted, as lock and kernelrun turn a Goexit into a failure; a Goexit can't be stopped once it starts
   unwinding, so a flag in a defer on the run's own goroutine couldn't resume the run to record it.
4. Record the outcome:
   - `succeeded`;
   - `failed` (an error, or a lease lost under the run whatever the function returned);
   - `panicked`;
   - `overlapped`;
   - `lock_failed`;
   - `stopped`: the run's own context, the runner's before `lock.Run`'s inner one, has ended and
     the run's error is a context error that doesn't match `ErrLeaseLost`; or the claim or run-lock acquire failed only
     because that context had ended. A function that returns nil after the cancel stays `succeeded`, and one that
     panics stays `panicked`. A tick that waited for a slot (Decision 13) until after that context ended is `stopped`
     too, claiming nothing and logging nothing;
   - `late`, its error wrapping `ErrLate`: the tick started at or after its following tick, having waited that long
     for a slot or its goroutine having been starved, so it doesn't claim, since a claim then could land after another
     replica's had expired; its claim didn't land by the following tick (Decision 5); or its run lock came only after
     the following tick (Decision 6).

A panic outside the job's own function, in a lock store, say, is recovered around the run's attempt into `panicked`,
logged and counted like a job's; one past that, in a log handler or an instrument, is recovered around the whole run
and logged at error with its stack, since the pool's own recovery would drop it silently and leave a scheduler doing
nothing.
5. Log at error for `failed`, `panicked` and `lock_failed`, for `overlapped` as Decision 6 says, at info for
   `stopped`, unless it claimed nothing, and at warn for `late` ("schedule tick skipped: started after its following
   tick"). An entry's `lock_failed`, `late` and `overlapped` ticks are logged at debug instead, since `schedule.runs`
   carries them and a store outage, or a batch the cap can't drain, would otherwise log once per entry per tick.

A failed release of the run lock after the function returned leaves the function's outcome: lock
already logs it at warn, the lease expires within a minute, and the job's work is done. Only `ErrLeaseLost` on the run
turns a nil return into `failed`.

The span carries `schedule.job`, `schedule.key` for an entry, `schedule.tick` (the tick's instant, RFC 3339) and
`schedule.outcome`, and it is marked failed for `failed`, `panicked` and `lock_failed`, never for `stopped`. Every
replica records one per tick per item; sampling keeps that in check, as it does for lock's spans.

**Stopping.** When the runner's context ends:

1. The loop stops its timer and starts no further tick. The readers stop, and a read finishing late selects the stop
   instead of blocking on the loop (Decision 8).
2. The run contexts end with the runner's, so jobs see cancellation.
3. The runner returns once the loop has, not once every reader has too. A reader outside
   `Entries` returns at once; one inside `Entries`, which may ignore its context, is left to `Stop`, and its read,
   finishing later, selects the stop rather than reaching the loop. kernelrun waits for every runner before any
   `OnStop` hook, so a runner waiting on a stuck read would keep the stop timeout from ever applying.
4. The `OnStop` hook `ProvideRunner` appends, `Scheduler.Stop`, waits for runs and readers still going, as queue's
   worker drains, until `stopReserve` (1s) before its context's deadline, or until the context ends when it has none,
   so the hooks after it, the Locker's close and telemetry's flush, keep that second whatever a job
   or source does. The runner's constructor takes the Scheduler, which takes the Locker, so this hook is appended after
   the Locker's and runs before the Locker closes the store, as queue's runner documents for its own hooks.

A run or read still going then is abandoned and logged at warn, with how many of each. A run's claim was never going
to be released, and its run lock expires within a minute.

### 10. Settings

`Settings{RefreshInterval time.Duration}`, tagged `validate:"gte=0"`, comes through `WithSettings` and `AsSettings`,
built on fxwiring. Zero means `DefaultRefreshInterval`, one minute, through an unexported resolver. `New` checks it
with configvalidator, so a negative value names `Settings.RefreshInterval`.

### 11. Telemetry

The instrumentation scope is `go.saifmahmud.name/pkg/schedule`. With providers absent, it uses no-ops and never reads
the globals, as lock does.

- `schedule.runs`, a counter by `schedule.job` and `schedule.outcome` (`succeeded`, `failed`, `panicked`,
  `overlapped`, `lock_failed`, `stopped` and `late`), for every outcome but
  `claimed_elsewhere`, which appears only on spans: the tick's claim was already held, because another replica ran it
  or its clock time already ran in an hour daylight saving repeats.
- `schedule.run.duration`, a histogram in seconds, by the same attributes, for runs whose function started
  (`succeeded`, `failed`, `panicked`, and `stopped` once the function had started).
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

### 13. A per-replica cap on runs, through pond

Each `Serve` hands its due ticks to a worker pool from `github.com/alitto/pond/v2` v2.7.3, sized by
`Config.Concurrency` (`mapstructure:"concurrency"`, `validate:"gte=0"`), zero meaning `DefaultConcurrency`, 100,
through an unexported resolver. The pool's queue is unbounded, so the loop never blocks handing over a tick; readers
stay outside it. A tick counts as in flight, for `Stop`, from when it's handed over, waiting included, until it ends,
and `Stop` waits for waiting and running ticks alike within its reserve. A tick that gets a slot after the runner's
context ended is `stopped` without claiming; one that gets it at or after its following tick is `late` (Decision 9).
The pool is built without pond's panic recovery, which would drop a panic silently since nothing reads a task's
result; the run recovers its own (Decision 9).

The pool isn't stopped when `Serve` returns: pond's `Stop` waits through a
package-level default pool, whose wait group a synctest bubble would claim for itself, failing every other test bubble,
and nothing needs it, since the loop hands over no tick once it has returned and the pool's workers exit as soon as its
queue is empty.

**Why a cap:** without one, every due item starts its own goroutine, so a source with 50k entries due at midnight
starts 50k goroutines on each replica, each making two lock calls at once, queuing on the lock store's pool and loading
the app's stores. The cap follows from those stores' capacity, so it is operator config by the constitution's rule 2.

**Why pond over a channel semaphore:** a semaphore still starts a goroutine per tick, each parked on the channel until
a slot frees; with pond, a queued tick waits as a small closure in the pool's queue, and only the capped number of
goroutines exist. Writing a queued pool by hand is the fiddly kind of code the constitution sends to a library.

- **Adoption:** about 2.2k stars; the latest release, v2.7.3, is from 2026-10-17.
- **Cost:** no dependencies of its own (its go.mod has no require lines), MIT licence. osv.dev reports no advisories
  for v2.7.3.
- **Maintenance:** releases through 2026, and the v2 API is stable.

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
- [Many entries due at one tick, such as every tenant at midnight] → Each replica runs at
  most `Config.Concurrency` ticks at once (Decision 13), the rest waiting as queued closures, and one still waiting at
  its following tick is skipped as late. The README still recommends that heavy per-entry work send a queue message
  from `Run`.
- [A source that hangs] → It holds up only its own reads. The source bounds its own calls.
- [Claims take room in the lock store, which redislock runs with noeviction] → An item holds about one live claim at a
  time, the current tick's, and two in the 5 minutes after its next tick (up to two hours longer only before a
  fall-back), so a source of 10k entries costs about 10k to 20k small keys. Claims for monthly or yearly jobs live a
  month or a year, one key each.

## Migration Plan

A new module: merging releases schedule 0.1.0, and services adopt it by listing it. Nothing else changes, so rollback
is reverting the pull request. All its sibling dependencies are already published, so it is one pull request with the
archive.

## What happened

schedule 0.1.0 shipped in one pull request with this archive, as planned. The implementation review ran nine rounds
of findings, two past the usual cap, to review the run cap added in round 7; the Review record below lists every
fix. Deviations from the design as first reviewed:

- **Exports added:** `Scheduler.Serve` and `Scheduler.Stop`, so the Scheduler runs without fx as queue's Worker does;
  `ErrNothingToRun`, `ErrExited` and `ErrLate`; `Config` and `DefaultConcurrency`.
- **Operator config:** the design had none. The run cap, `concurrency`, follows from the stores' capacity, so it's
  operator config by the constitution's rule 2, as queue's is; `New` takes the Config, and alitto/pond is a second
  third-party dependency (Decision 13).
- **Outcomes added:** `stopped` for a run or tick the app's stop cuts off, and `late` for a tick that starts, claims or
  gets its run lock only after its following tick.
- **Claim name:** first a hash of the zone beside the local clock time, now the UTC instant of the clock time's first
  occurrence (Decision 5), which also merges a timezone change that keeps the instant.
- **Timing:** the loop waits at most a minute at a time; the claim is bounded by the following tick; zones load in
  `New`, not when `ProvideJob` is called; `Stop` keeps a second of its deadline for later stop steps.

Follow-ups left open:

- A method to run a job now, outside its schedule, for a CLI command or an admin action; additive.
- A live check of two replicas on redislock: every test runs on lock.Local or locktest's fake in simulated time.
- The items noted, not acted on, below: a min-heap for the loop, a jump-ahead after a long pause, releasing a claim
  when the function never started.

## Review record

Round 1 (2026-12-21), fixed on the branch:

1. A nil `Source`, or a nil job function, passed startup and panicked when the runner started or at every tick. `New`
   now fails with the new `ErrNothingToRun`, naming the job, and a job is told from a source by how it was built
   (`sourced`) everywhere. Decision 1.
2. A run cut off by the app stopping was logged and counted as `failed`, and a tick starting at the stop instant as
   `lock_failed`. Both are now the new outcome `stopped`, logged at info and never marking the span failed. Decisions
   9 and 11, and a spec scenario under "A run stops when the app stops or its lease is lost".
3. A job that returned nil counted as `failed` when the run lock's release failed afterwards. Only `ErrLeaseLost` now
   does. Decision 9.
4. A repeated key's copies were compared in read order, so a source listing them in another order on each read logged
   them again every read. They're now sorted by cron expression and timezone before comparing.
5. Errors are logged with `slog.Any("error", err)` rather than a typed attribute: it keeps the error value, so
   handlers and `errors.Is` can match it, as kernelrun does.
6. `Scheduler.Serve` and `Scheduler.Stop` exported for standalone use (Decision 1's review addition).

Round 2 (2026-12-21), fixed on the branch:

1. A source whose `Source` was a typed nil, such as a constructor returning a nil `*T` with a nil error, passed the
   `ErrNothingToRun` check inside its non-nil interface, then panicked on every read. A nil pointer, func, map, slice
   or channel behind the interface now counts as none, through the same reflect check httpclient's middleware uses; a
   job's function is a plain func, so its nil was already caught.
2. `Stop` with an already-ended context and no runs in flight could take the ended context's case before the waiting
   goroutine closed its channel, and warn of abandoned runs that didn't exist. The Scheduler now counts runs in flight:
   `Stop` returns at once when none are, and warns, with how many, only for runs still going at the deadline.

Round 3 (2026-12-21), fixed on the branch:

1. `Serve` waited for every reader after the loop returned, so a `Source` whose `Entries` ignored its context kept
   the runner from returning; kernelrun waits for every runner before any `OnStop` hook, so the stop timeout never
   applied and no stop hook ran. `Serve` now returns once the loop has, and `Stop` waits for runs and readers alike.
   Decision 9, and Decision 8's hanging reads.
2. `Stop` waited until its context ended, so one run or read ignoring cancellation spent kernelrun's whole shared stop
   budget, leaving the Locker's close and telemetry's flush an ended context. `Stop` now gives up `stopReserve` (1s,
   as queue's worker) before its context's deadline, or when it ends without one. Decision 9.
3. One line of `ProvideSource`'s godoc ran to 183 characters; rewrapped at 120.

Round 4 (2026-12-21), fixed on the branch:

1. `ProvideJob` and `ProvideSource` loaded a named timezone when called, often in a package-level var, which Go may
   initialise before `time/tzdata` (packages initialise in import-path order once their imports are done), so a valid
   zone failed startup on an image without zone data. The helpers now check only the name and a job's cron syntax;
   the zone and the never-fires check run in `New`. Decisions 1 and 4.
2. The claim looked one hour ahead for a fall-back, and Decision 5 said no zone repeats more than an hour, but
   Antarctica/Troll falls back two (+02 to +00), so an hourly job there re-ran 01:00. It now looks two hours ahead,
   the largest fall in current zone data. Decision 5.

Round 5 (2026-12-21), fixed on the branch:

1. The claim ran on the run's context, which has no deadline, so against a store bounded only by its context's
   deadline (a single-node Redis) a claim stuck in a partition could land after the winner's claim expired and run the
   tick again. The claim is now bounded by the item's following tick. Decision 5.
2. Repeated keys were split off before any key check, so two entries with an invalid key were logged as
   `ErrDuplicateEntryKey`, hiding the real fault. Keys are checked first, and only valid keys count as repeats.
   Decision 8.
3. A function exiting through `runtime.Goexit` unwound past the panic wrapper, so the run was neither logged nor
   counted and its span had no outcome. It now runs in a goroutine of its own whose deferred returned flag fails it
   with the new `ErrExited`. Decision 9. The review asked for the flag in `call`'s defer; that defer can't resume a
   Goexit, so the flag sits at the top of the function's own goroutine, as kernelrun's does for each runner.

Round 6 (2026-12-21), fixed on the branch:

1. The claim paired a hash of the zone with the clock time, so a timezone change to a zone with the same UTC offset
   at that moment (UTC to Europe/London in winter) gave replicas holding the old read a different name for the same
   instant, and the tick ran twice. The claim is now named by the UTC instant of the clock time's first occurrence,
   which still keeps a repeated clock time on one claim and a London to New York move apart. Decision 5.
2. `Lock.Run`'s acquire is bounded only by the run's context, so a store stalling just after the claim could hand
   over the run lock long after the following tick and run the stale tick. The callback now checks the following
   tick first, and a late run lock counts as `lock_failed` without calling the function. Decision 6.

Round 7 (2026-12-21), fixed on the branch:

1. Every due item started its own goroutine with no bound, so many entries due together started that many goroutines,
   each making lock calls at once. Runs now go through a pond worker pool capped by a new operator `Config`'s
   `concurrency`, 100 by default, with the outcome `late` for a tick that starts at or after its following tick and
   `stopped` for one that waited past the stop. New takes the Config; pond is the second third-party dependency.
   Decisions 1, 6, 9, 11 and the new 13, the Context and Risks, the proposal, a new spec requirement, and the
   README's Configuration table. The pool isn't stopped when Serve returns (Decision 13 says why).
2. The root README row promised no double run after any timezone change between replicas; it now says only when the
   tick stays on the same instant.
3. `claimed_elsewhere` was described as another replica having the tick, though a single replica records it in a
   repeated daylight saving hour too; godoc, span doc and README now say the tick's claim was already held.
4. A claim starting at or after the following tick got an already-expired context and was logged as a lock store
   failure. Covered by 1: the clock is checked before claiming, and such a tick is `late`.
5. On a source's first read, identical copies of an entry with an invalid key were each checked and logged; the
   current read's results are now consulted too.

Round 8 (2026-12-21), fixed on the branch:

1. The loop set one timer for the whole gap to the earliest tick, and a timer counts monotonic time, which stops in a
   suspend, so a due tick ran only when the rest of the old sleep had passed. Each wait is now capped at a minute.
   Decision 3.
2. A tick that got its slot just before its following tick claimed with a deadline about to pass and was logged as a
   lock store failure. A claim the following tick cuts off is now `late`; that includes the stalled store of round 5,
   since nothing tells the two apart. Decision 5.
3. pond's panic recovery dropped a panic outside the job's function silently. The pool is built without it; the
   attempt recovers into `panicked`, logged and counted, and the run as a whole logs anything past that at error.
   Decisions 9 and 13.
4. The late errors were ad-hoc; they now wrap a new exported `ErrLate`.
5. The proposal still keyed the claim by local clock time and zone, and it and the Decisions carried round notes. They
   now state the design, and the history stays here.

Round 9 (2026-12-21), the final round, fixed on the branch: an entry's `lock_failed` and `late` ticks are logged at
debug, as its `overlapped` ones already were, so a store outage or a batch the cap can't drain doesn't log a line per
entry per tick; a job's stay at error and warn. Decision 9.

Noted, not acted on: a min-heap of items for the loop instead of scanning the table on each wake. Ticks are
minute-aligned, so the loop wakes at most about once a minute, and two scans of N items per wake are negligible even
at 100k entries; a heap can come if profiling ever shows the scan. Raised again in round 2 without new evidence, with
round 1's slog.Any point, and the heap again in round 3; both stand as recorded.

Noted, not acted on, in round 3:

- Releasing a claim when the function never started, after a stop or a run-lock failure between the claim and the
  run. The window is the gap between two lock calls at the tick instant, and the release would itself need a context
  outliving the stop; a tick lost that way is rare, and its next tick runs.
- A timezone changed to an alias of the same zone (UTC to Etc/UTC) running one instant twice while replicas hold
  different reads, since the claim's zone hash differs. Contrived, and bounded by the refresh window. Resolved since
  by round 6: claims are named by the instant, so an alias shares the old zone's claim.
- A negative claim TTL on a schedule's last tick within robfig's five-year search (29 February 2096, say), which lock
  would refuse as an invalid TTL. Not realistic.

Noted, not acted on, in round 4:

- A nil Locker in a hand-filled Params: lock.New doesn't check a nil Store either, the Module always sets it, and
  siblings don't guard required dependencies.
- A floor on Settings.RefreshInterval against a unit mistake: no sibling floors its durations (queue's are gte=0 too).
- schedule.run spans for ticks claimed elsewhere: decided in the proposal review (Decision 9), so lock's claim spans
  nest under one root; sampling keeps the volume in check.

Raised again in round 6 without new evidence, and standing as recorded in round 4: a nil Locker in a hand-filled
Params, and spans for ticks claimed elsewhere.

Raised a fourth time in round 8 without new evidence, and standing as decided in Decision 9: spans for ticks claimed
elsewhere.

Noted, not acted on, in round 7: the min-heap, raised a fourth time without new evidence; and narrowing `isNil` to
pointers, kept since it matches the constitution's Ordered rule, which treats nil funcs, maps, slices and channels
behind an interface as absent.

Noted, not acted on, in round 5:

- `latest` stepping through every missed tick after a long pause. It only costs anything with thousands of
  per-minute entries and a pause of hours, which happens on a laptop resuming, not a serving pod, and the walk is
  one-off; a jump-ahead can come if it ever shows up.

## Docs rollup at archive

Rolled into `docs/schedule.md`, linked from the root README:

- why the loop is our own on robfig's parser;
- why the claim is named for the instant its tick's clock time first occurs, and never released;
- why overlap is skipped by default;
- why sources are read and diffed rather than pushed;
- what daylight saving does to a schedule;
- why a run carries its tick, for idempotent work sent on;
- why runs are capped per replica through a pool, and why that cap is operator config.
