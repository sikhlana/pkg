# schedule

Runs a service's periodic jobs on cron schedules, once per tick across all of its replicas: jobs fixed in code, and jobs an app keeps as data and lists through a source, each in its own timezone, without overlapping runs unless a job allows them. It's a layer over [lock](../lock/README.md), which claims each tick.

## Configuration

One key, which follows from the capacity of the lock store and of the stores the jobs use:

| Field | Type | Description |
|-------|------|-------------|
| concurrency | int | How many runs each replica has in progress at once, so many entries due together, such as every tenant at midnight, don't all hit the stores at once. A tick beyond it waits for a slot, and one still waiting at its following tick is skipped as late. Zero means DefaultConcurrency, 100; a negative value fails validation. |

```yaml
schedule:
  concurrency: 50
```

A job's cron expression and timezone are what its code relies on, so they're developer wiring, not config, and an operator keeps jobs out of a command by leaving out its runner. The source refresh interval is a developer setting, through WithSettings.

## Exported Members

| Name | Description |
|------|-------------|
| Config | schedule's operator config: concurrency. |
| DefaultConcurrency | 100, the runs each replica has in progress at once when concurrency is zero. |
| Module | Provides one Scheduler, built from Config, which it takes from the graph, with the Settings WithSettings or AsSettings give, over the jobs in JobGroup and lock's Locker. Fails startup with ErrDuplicateJob for a name ProvideJob and ProvideSource register twice, while the app is built and without building any constructor. Runs nothing without ProvideRunner. |
| Scheduler | Runs jobs, and sources' entries, at their ticks, each tick on at most one of the replicas sharing its lock store. Building it starts nothing: Serve runs it. Safe for concurrent use. |
| New | Returns a Scheduler for the jobs in Params, built with Config, which it trusts as validated where it was loaded, and Settings. Checks the Settings, every name and schedule, that every job has a function and every source a Source, and duplicate names, reporting every problem joined. |
| Params | New's input: the Locker, the Jobs from JobGroup, and optional Logger, TracerProvider and MeterProvider. |
| Params.Locker | Claims each tick and keeps a job from overlapping its own runs. Module takes it from lock's Module. |
| Params.Jobs | The jobs and sources to run, from JobGroup under fx. |
| Params.Logger | Logs failed, panicked and skipped runs, failed source reads and skipped entries. Absent, nothing is logged. |
| Params.TracerProvider | Records a span per run on every replica that reaches the tick. Absent, a no-op, never OpenTelemetry's global. |
| Params.MeterProvider | Counts runs by job and outcome, run durations, failed source reads and skipped entries. Absent, a no-op, never OpenTelemetry's global. |
| Scheduler.Serve | Runs the scheduler until a context ends: a reader per source and the loop that hands each job's and entry's ticks to a pool of concurrency workers. Returns once the loop has, leaving runs in flight or waiting for a slot, and any source read still under way, to Stop. Runs once at a time per Scheduler. |
| Scheduler.Stop | Waits for the runs, those waiting for a slot included, and source reads Serve started until a second before its context's deadline, or until the context ends when it has none, leaving that second for the app's later stop steps. Abandons what's still going then, logging how many runs and reads at warn. Returns at once when nothing is in flight, even with the context already ended. Call it after Serve returns and before the Locker's store closes. |
| Scheduler.Refresh | Asks every source to be read again now, without blocking. Requests made during a read lead to one more read. Does nothing while Serve isn't running. |
| ProvideRunner | Opts the command it's listed in in to running its jobs, as the kernelrun runner DefaultRunnerName, whose body is Serve; the app's stop calls Stop. A command without it runs nothing. |
| DefaultRunnerName | schedule, the kernelrun runner name ProvideRunner registers. |
| TickFrom | Returns the tick the run under a context is for, in its job's or entry's timezone: the scheduled time, not when the run started. False outside a run. |
| Job | A named job: a function run on a cron schedule, or a Source whose entries each run on their own. Jobs and sources share one namespace. |
| NewJob | Returns a job running a function at each tick of a cron expression: the five standard fields, or a descriptor such as @hourly. Checked when the Scheduler is built. |
| NewSourceJob | Returns a source job, whose entries a Source lists and runs by key. Checked when the Scheduler is built; its entries at each read. |
| JobOption | Sets an optional behaviour of a job or source. |
| AllowOverlap | Lets a tick run while the job, or the source's entry, still runs from an earlier tick. Without it, such a tick is skipped and counted as overlapped. |
| WithTimezone | Sets the IANA timezone a job runs in, or the one a source's entries run in when they name none. UTC without it; Local is refused. |
| ProvideJob | Registers a job running the function a constructor builds from the graph, built only with the Scheduler. Checks the name and the expression's syntax when called, and the timezone and whether the expression ever fires when the Scheduler is built, so no zone loads in package init; each fails startup with ErrInvalidName or ErrInvalidSchedule, naming the job. |
| ProvideSource | Registers a source whose Source a constructor builds from the graph, built only with the Scheduler. The constructor may return any type implementing Source; a nil one, a nil pointer included, fails startup with ErrNothingToRun. Checks the name when called and the timezone when the Scheduler is built. |
| JobGroup | The fx group tag the Scheduler takes its jobs from. ProvideJob and ProvideSource register into it; a Job annotated into it directly is checked for duplicate names when the Scheduler is built. |
| Source | Lists an app's scheduled entries and runs one by key. Both methods are called concurrently, and a source bounds its own calls. |
| Source.Entries | Lists the source's entries. An error or a panic keeps the entries of the last successful read. |
| Source.Run | Runs one entry, by key, at its tick, so it reads the entry afresh; one deleted or disabled since the last read returns nil. |
| Settings | schedule's developer settings. New checks them. |
| Settings.RefreshInterval | How often each source is read, besides at start and on Refresh. Zero means DefaultRefreshInterval; a negative interval fails startup, naming the field. |
| DefaultRefreshInterval | One minute. |
| WithSettings | Supplies the app's Settings. |
| AsSettings | Annotates a Settings value for fx.Supply, or a constructor returning one first for fx.Provide, to provide the app's Settings. Panics on anything else. |
| Entry | One scheduled item a Source lists. |
| Entry.Key | Identifies the entry within its source, and is what Source.Run is called with: 1 to 100 bytes of letters, digits, -, _, the dot and the colon. |
| Entry.Cron | The entry's schedule: the five standard fields, or a descriptor such as @hourly. |
| Entry.Timezone | The IANA timezone the entry runs in. Empty means its source's, itself UTC by default. |
| Entry.Validate | Reports whether a source would skip the entry as invalid, alone in its read: ErrInvalidEntryKey for its key, ErrInvalidSchedule for its cron expression or timezone, joined when both. An empty timezone passes. |
| ErrInvalidSchedule | A refused cron expression or timezone: malformed, @every, a TZ= or CRON_TZ= prefix, one that never fires, Local, or a zone that doesn't load. Fails startup for a job, naming it, and skips an entry. |
| ErrInvalidEntryKey | An entry key that's empty, over 100 bytes, or holds a character other than a letter, a digit, -, _, the dot or the colon. The entry is skipped. |
| ErrInvalidName | A job or source name that's empty, over 64 bytes, or holds a character other than a lowercase letter, a digit, - or _. Fails startup. fxwiring's sentinel, re-exported. |
| ErrNothingToRun | A job with no function, or a source with no Source, such as a ProvideSource constructor that returned nil. A Source that's a nil pointer, func, map, slice or channel counts as none, so a constructor returning a nil *T is caught too. Fails startup, naming it. |
| ErrDuplicateJob | A name registered twice, whether as jobs, sources or one of each. Fails startup, naming it. |
| ErrDuplicateEntryKey | A valid key appearing more than once in one read of a source. Every copy is skipped. An invalid key that repeats is reported as ErrInvalidEntryKey instead. |
| ErrLate | The error a tick skipped as late is logged with: it started at or after its following tick, its claim didn't land by then, or its run lock came only then, so it didn't run. Carries the following tick. |
| ErrExited | The error a run whose function exited without returning, through runtime.Goexit as t.FailNow does, fails with. Logged and counted as failed. |
| ErrPanicked | Matched by the error a run that panicked, or a source read that panicked, is logged with. |

## Usage

### Standalone

New builds a Scheduler from a hand-filled Params, over a Locker you build yourself, here on the local store, checking the Settings and every job as the Module does and reporting every problem at once. Serve runs it until its context ends, and Stop then waits for the runs and source reads still going:

```go
// lifecycle is an fx.Lifecycle you start and stop yourself, such as fxtest.NewLifecycle(t) in a test.
type lifecycle interface {
	fx.Lifecycle
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

func runJobs(ctx context.Context, lc lifecycle) error {
	l, err := lock.New(lock.Params{Lifecycle: lc, Store: &lock.Local{}})
	if err != nil {
		return err
	}

	s, err := schedule.New(schedule.Config{}, schedule.Settings{}, schedule.Params{
		Locker: l,
		Jobs: []schedule.Job{
			schedule.NewJob("purge-sessions", "*/15 * * * *", purgeSessions),
			schedule.NewSourceJob("digests", digests, schedule.WithTimezone("Europe/London")),
		},
	})
	if err != nil {
		return err
	}

	if err := lc.Start(ctx); err != nil {
		return err
	}

	err = s.Serve(ctx) // until ctx ends, such as on a signal

	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()

	return errors.Join(err, s.Stop(stopCtx), lc.Stop(stopCtx))
}
```

Starting `lc` opens the Locker's store, and stopping it, after Stop, closes it. In a test, pass `fxtest.NewLifecycle(t)`; outside one, a type that keeps the hooks it's given, runs each OnStart in order to start and each OnStop in reverse to stop, will do. Run Serve once at a time per Scheduler: claims still keep each tick to one run, but a second Serve would duplicate the loop and every source read.

### With fx

List lock's Module with the store the operator selects, schedule's Module and the jobs wherever they're declared, so every command builds the same graph, and ProvideRunner only in the command that serves them:

```go
var Jobs = fx.Options(
	lock.Module,
	redislock.Module,
	redisclient.Module,
	fx.Provide(func(c AppConfig) lock.Config { return c.Lock.Config }),
	fx.Provide(func(c AppConfig) redislock.Config { return c.Lock.Redis }),
	schedule.Module,
	fx.Provide(func(c AppConfig) schedule.Config { return c.Schedule }),
	schedule.ProvideJob("purge-sessions", "*/15 * * * *", NewPurgeSessions),
	schedule.ProvideSource("digests", NewDigests, schedule.WithTimezone("Europe/London")),
)

var serve = fx.Options(Jobs, schedule.ProvideRunner())
```

A command without ProvideRunner runs nothing, and builds no job's constructor unless something injects the Scheduler.

#### Jobs

A job is a name, a cron expression and a function. ProvideJob builds the function from the graph:

```go
func NewPurgeSessions(db *sql.DB) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		_, err := db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at < now()")

		return err
	}
}
```

Names are lowercase letters, digits, - and _, up to 64 bytes, and jobs and sources share them: each lands in lock names, logs and metric labels. A cron expression is the five standard fields (minute, hour, day of month, month, day of week) with ranges, steps and names, or a descriptor: @yearly, @monthly, @weekly, @daily or @hourly. A restricted day of month and day of week match when either does, as in classic cron. @every, seconds, a TZ= or CRON_TZ= prefix and an expression that never fires (0 0 30 2 *) are refused, failing startup with ErrInvalidSchedule, naming the job. A Job from NewJob annotated into JobGroup works too, for a function built without the graph.

Each tick runs at most once across the replicas sharing the lock store. Before running, a replica claims the tick on lock under a name for that tick, and never releases it, so a replica whose timer fires late, or whose clock runs up to 5 minutes behind, finds it taken even after the winner has finished. A claim that hasn't landed by the job's following tick, stuck in a partition or started just before it, gives up rather than land after every other replica's claim has expired, and the tick is skipped as late. Ticks missed while nothing ran aren't caught up: a replica that wakes after several ticks runs only the latest of them, within a minute of waking, since the loop re-reads the clock at least once a minute rather than trust a timer through a suspend or a clock step, and ticks before the runner started never run. A job's error or panic, or an exit through runtime.Goexit (ErrExited), is logged at error and counted, and the job runs again at its next tick; so is a panic elsewhere in the run, such as in a lock store. A lock store failure, claiming the tick or taking the run lock, skips the tick rather than risk running it twice, and is logged at error and counted as lock_failed. A tick that only starts at or after its following tick, having waited that long for a slot under concurrency, or that takes its run lock only then, past a store that stalled once the claim landed, doesn't claim or run: it's logged at warn with ErrLate and counted as late, so a stale tick never runs. For a source's entry, a lock store failure, a late tick and an overlap are logged at debug instead, since schedule.runs already counts them and a store outage would otherwise log once per entry per tick. A timezone change that puts a tick on the same instant, such as UTC to Europe/London in winter, shares the old zone's claim, so replicas still running the old zone don't run the tick again.

#### Timezones

A job runs in UTC unless WithTimezone names an IANA timezone, such as Europe/London. The host's local zone never applies, even when the app changes time.Local after building its jobs, and the name Local is refused. Zones load from the system's zone data, so an app built on an image without it imports time/tzdata in main. Zones load only when the Scheduler is built, never when ProvideJob or ProvideSource is called, so jobs declared in a package-level var, which Go initialises before time/tzdata whenever the app's import path sorts first, still find the embedded data:

```go
import _ "time/tzdata"
```

In a zone with daylight saving, a schedule follows the local clock:

- A clock time the clocks jump over doesn't run that day: 30 1 * * * in Europe/London doesn't run on 28 March 2027, and next runs at 01:30 BST on 29 March.
- A clock time the clocks repeat runs once, at its first occurrence, since a tick is claimed under the instant its clock time first occurs: 30 1 * * * runs at 01:30 BST on 31 October 2027, and not again at 01:30 GMT. A job running hourly or more often skips the repeated hour's ticks too: */15 * * * * runs at 01:00, 01:15, 01:30 and 01:45 BST, then next at 02:00 GMT.

Use UTC for anything that runs hourly or more often. In a zone with daylight saving, schedule other jobs outside 01:00-03:00 local.

#### Overlap

A tick whose job is still running from an earlier tick, on any replica, is skipped, logged at warn and counted as overlapped. The job runs under a run lock kept alive while it runs, so a replica that dies mid-run frees the job within a minute. When the lock store reports the lease lost mid-run, the job's context is cancelled with cause lock.ErrLeaseLost, which `context.Cause(ctx)` tells from the app stopping, and the run counts as failed whatever the job returns. A run lock whose release fails after the job returned is logged by lock at warn and leaves the run's outcome as the job's. AllowOverlap lets the tick run alongside the earlier run:

```go
schedule.ProvideJob("warm-cache", "* * * * *", NewWarmCache, schedule.AllowOverlap())
```

There's no per-job timeout: a job bounds its own work through its context, and a hung job shows up as overlapped ticks.

#### Idempotent work from the tick

TickFrom reads the tick a run is for: the scheduled time in the job's zone, not when the run started, which drifts when the timer fires late. A job sending work on builds an idempotent ID from it, so a second send for the same tick is recognised:

```go
func NewDailyReport(sender queue.Sender) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		tick, _ := schedule.TickFrom(ctx)
		id := "daily-report:" + tick.Format("2006-01-02")

		return sender.Send(ctx, "reports", Report{Day: tick}, queue.WithID(id))
	}
}
```

#### Stopping

When the runner's context ends, it starts no further tick, and the runs in flight see their contexts cancelled. A run that then returns its context's error isn't a failure: it's logged at info and counted as stopped, as is a tick whose claim or run lock the stop cut off before it started; a run that returns nil stays succeeded. A tick still waiting for a slot is counted as stopped when it gets one, claiming nothing and logging nothing. The app's stop waits for the runs, and any source read still under way, until a second before its own deadline, leaving that second for the app's later stop steps, such as closing the lock store and flushing telemetry; whatever is still going then is abandoned and logged at warn, a run's claim never released and its run lock expiring within a minute. Give long jobs a stop timeout to match (kernelrun's Options.StopTimeout). The stop hook runs before lock's store closes, so a run winding down can still release its run lock.

#### Sharing a lock store

Claims and run locks are named for the job, so two services sharing one lock store with a job of the same name would claim each other's ticks. Give each service its own store prefix, such as redislock's key_prefix. Each claim lives from its tick until shortly after the job's following tick, so an item holds about one claim at a time; a monthly or yearly job's claim lives a month or a year.

#### Sources

A source is the app's own type listing scheduled entries kept as data, such as per-tenant digests in a database, and running one by key. Each entry has a key, a cron expression and an optional timezone, the source's own (UTC by default) when empty:

```go
type Digests struct {
	db *sql.DB
}

func NewDigests(db *sql.DB) *Digests {
	return &Digests{db: db}
}

func (d *Digests) Entries(ctx context.Context) ([]schedule.Entry, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT tenant_id, cron, timezone FROM digest_schedules WHERE enabled")
	if err != nil {
		return nil, err
	}

	defer rows.Close()

	var entries []schedule.Entry

	for rows.Next() {
		var e schedule.Entry

		if err := rows.Scan(&e.Key, &e.Cron, &e.Timezone); err != nil {
			return nil, err
		}

		entries = append(entries, e)
	}

	return entries, rows.Err()
}

func (d *Digests) Run(ctx context.Context, tenant string) error {
	var cron string

	err := d.db.QueryRowContext(ctx,
		"SELECT cron FROM digest_schedules WHERE tenant_id = $1 AND enabled", tenant).Scan(&cron)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // deleted or disabled since the last read
	}

	if err != nil {
		return err
	}

	return d.send(ctx, tenant)
}
```

The scheduler reads each source when the runner starts, every Settings.RefreshInterval (a minute by default) and on Scheduler.Refresh, and calls Run with an entry's key at each of its ticks. A new entry runs from its next tick, a changed one follows its new schedule from its next tick, and a removed one runs no more ticks, while a run of it in flight finishes. Run is called at the tick, so it reads the row afresh: one deleted or disabled since the last read returns nil, and nothing needs a sentinel to skip it. Each tick of an entry is claimed and kept from overlapping as a job's is, under its own key, so one slow tenant never holds up another.

An entry whose key, cron expression or timezone is refused, or whose valid key appears more than once in a read (every copy then; an invalid key is reported as one however often it repeats), is skipped while the source's other entries run, logged at warn with ErrInvalidEntryKey, ErrInvalidSchedule or ErrDuplicateEntryKey when it first appears or changes, and counted. Entry.Validate refuses exactly what a source would skip, alone in its read, so check an entry before storing it:

```go
func (d *Digests) Save(ctx context.Context, tenant, cron, timezone string) error {
	if err := (schedule.Entry{Key: tenant, Cron: cron, Timezone: timezone}).Validate(); err != nil {
		return fmt.Errorf("refusing digest schedule: %w", err)
	}

	_, err := d.db.ExecContext(ctx,
		"INSERT INTO digest_schedules (tenant_id, cron, timezone, enabled) VALUES ($1, $2, $3, true)",
		tenant, cron, timezone)

	return err
}
```

A failed or panicking read keeps the entries of the last good one, and is logged at error, with ErrPanicked for a panic, and counted; the source is read again at the next interval or request. A source that fails its first read starts with no entries, and startup never waits on a source. A read that hangs holds up only its own source, so a source bounds its own calls, as it bounds Run. At the stop, the runner returns without waiting for a read still under way, and the stop gives up on it a second before its deadline, so a stalled store never holds the app's stop past its timeout.

Each replica runs the entries of its own last read, so right after an edit replicas can disagree about an entry's schedule until each has read again: under the refresh interval at most. Refresh on every replica when the app changes an entry, such as from a broadcast subscriber, to keep that window to the broadcast's delay:

```go
broadcast.ProvideSubscriber[string]("digests.changed", func(s *schedule.Scheduler) func(context.Context, string) error {
	return func(context.Context, string) error {
		s.Refresh()

		return nil
	}
})
```

Many entries can fall due at once, such as every tenant at midnight. Each replica runs at most concurrency of them at once, 100 unless the operator sets another, and the rest wait for a slot as small queued closures; one still waiting at its following tick is skipped as late. Keep Run light: send heavy per-entry work as a queue message, with an ID built from the key and the tick, so a second send for the same tick is recognised:

```go
func (d *Digests) Run(ctx context.Context, tenant string) error {
	tick, _ := schedule.TickFrom(ctx)
	id := "digest:" + tenant + ":" + tick.Format(time.RFC3339)

	return d.sender.Send(ctx, "digests", Digest{Tenant: tenant, Tick: tick}, queue.WithID(id))
}
```

#### Instrumentation

With a trace.TracerProvider or metric.MeterProvider in the graph, each tick records a span, schedule.run, on every replica that reaches it, carrying schedule.job, schedule.key for an entry, schedule.tick (RFC 3339) and schedule.outcome: succeeded, failed, panicked, overlapped, lock_failed, stopped, late, or claimed_elsewhere when the tick's claim was already held: another replica ran it, or its clock time already ran in a repeated hour. It's marked failed for failed, panicked and lock_failed, and lock's claim and run-lock spans nest under it. Metrics carry the job's or source's name and never an entry key, since keys are per tenant or per row:

- schedule.runs, by schedule.job and schedule.outcome, for every outcome but claimed_elsewhere;
- schedule.run.duration, in seconds, by the same, for the runs whose function started;
- schedule.source.failures, by schedule.job: failed or panicking source reads;
- schedule.entries.skipped, a gauge by schedule.job: the entries skipped as invalid in the source's latest read.

Without them nothing is recorded, and OpenTelemetry's globals are never read.
