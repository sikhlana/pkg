# Proposal

## Why

Services need light periodic work inside the process (purging expired rows, warming a cache, reaping stale state), run
once per tick across all replicas rather than once per replica. Some of those jobs are fixed in code; others are data,
such as per-tenant jobs stored in a database and edited at runtime. Today each service hand-rolls a ticker, or a cron
library plus its own distributed lock and its own reconcile loop. lock already provides the hard part, leases that
exclude across replicas with keep-alive, so a scheduler on top of it is small and keeps every service's periodic work
behaving the same way.

## What Changes

- New module `schedule` at 0.1.0: named cron jobs run by one runner, each tick on at most one replica.
  - **Jobs in code:** a job is registered by name with its cron expression and an optional timezone; there is no
    operator config.
  - **Jobs from data:** a source the app implements lists keyed entries (cron, timezone) and runs one by key. The
    scheduler reconciles each source when the runner starts, on an interval, and whenever the app asks it to refresh,
    such as from a broadcast handler.
  - **Once per tick:** each tick is claimed on lock under a name for that tick, never released, so a replica whose
    clock runs late finds it taken. The claim is keyed by the tick's local clock time and zone, so a clock time that
    daylight saving repeats runs once. A run can read its tick, to build idempotent work such as a queue message ID.
  - **No overlap by default:** a tick whose job is still running from an earlier tick is skipped and counted, through a
    per-job lock kept alive while the job runs; a job can opt in to overlapping runs.
  - **Timezones:** a job or entry names an IANA timezone, UTC when empty, never the host's zone. A clock time that
    daylight saving skips doesn't run that day.
  - **Cron syntax:** the five standard fields or a descriptor such as `@hourly`, parsed by robfig/cron v3. `@every`
    is refused, since its ticks count from each replica's start and never line up across replicas; a `TZ=` or
    `CRON_TZ=` prefix is refused in favour of the timezone field. An entry can check itself by the same rules, so an
    app can refuse a bad entry before storing it.
  - **Failures stay contained:** a job's error or panic is logged and counted and the next tick still runs; a source
    that fails keeps its last good entries; an invalid entry is skipped without holding up the rest.
  - **Telemetry:** a span per run and counters and durations by job and outcome, never by entry key, when trace and
    meter providers are injected.
- Missed ticks aren't caught up. The scheduler keeps no state of its own; the claims it leaves in the lock store are
  what stop a restarted or late replica running a tick again.

## Capabilities

### New Capabilities

- `schedule`: running named cron jobs, fixed in code or listed by app-defined sources, once per tick across replicas,
  in a timezone, without overlapping runs unless a job allows them.

### Modified Capabilities

None.

## Impact

- `schedule` (new, 0.1.0): a singleton. It has a `Module` providing one Scheduler, with developer `Settings` (the
  source refresh interval) through `WithSettings` and `AsSettings`, no Config, and a runner opted in with
  `ProvideRunner`, registered with kernelrun under `DefaultRunnerName`. It is a layer over lock, whose Locker it takes
  from the graph, so an app lists lock's Module and a store (`lock.ProvideLocal()` for one replica, redislock across
  several).
- Dependencies: lock, kernelrun, fx/fxwiring, configvalidator, fx, OpenTelemetry's trace and metric APIs, and the new
  third-party `github.com/robfig/cron/v3` v3.0.1 for parsing cron expressions. design.md makes the case for it. Tests
  also use testing/locktest and OpenTelemetry's SDK.
- No other module is touched, so no exported API changes elsewhere.
- Docs: the module's README, a root README row, and `docs/schedule.md` at archive for the rationale.
