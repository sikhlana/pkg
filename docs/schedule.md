# Schedule

[schedule/README.md](../schedule/README.md) says how to register jobs and sources, run them and read their outcomes. This page says why the module makes the promises it does. The full discussion is in the [add-schedule](../openspec/changes/archive/2026-12-21-add-schedule/design.md) change.

## robfig's parser, our own loop

Cron's grammar is the fiddly part: ranges, steps and names in five fields, a restricted day-of-month and day-of-week matching with OR, and a search for the next match through months, leap years and clock changes. robfig/cron v3.0.1 does that, with no dependencies of its own, and Kubernetes' CronJob controller pins the same release. Its engine doesn't fit, though: it starts a job with no context and without the time it was scheduled for, and the claim below needs that time. Working the tick out from the clock when the job starts names the wrong tick whenever a timer fires late, so the module keeps robfig's parser and `Next` and runs a short loop of its own, as Kubernetes does. `@every` is refused, because robfig counts its ticks from each process's start, so replicas never agree on one.

The search doesn't run in the job's zone. robfig steps through real hours and checks the day again only when it lands on hour 0, so where the clocks skip midnight, as Cairo's and Beirut's do, a job for Thursdays ran on the Friday and one for Fridays missed it. The module gives `Next` the zone's clock times read as UTC, which never jump, and turns each match into an instant in the zone. A clock time the clocks skip has no such instant and is passed over; one they repeat gives its first occurrence alone.

The loop waits at most a minute at a time and reads the wall clock on every wake. A timer counts monotonic time, which stops while a host is suspended, so one long wait would run a due tick only when the rest of the old sleep had passed.

## A claim per tick, never released

Each replica fires every tick, and only the one that claims it on lock runs it. The claim is a lock name for that tick, taken once and never released: a replica whose clock or timer runs late finds it taken even after the winner has finished. lock's simpler pattern, one name with a lease as long as the interval, has two holes: a run longer than the lease overlaps the next tick, and a tick is missed when every replica's clock runs ahead of the store's. The claim lives until the item's next tick plus five minutes, which covers clock skew between replicas. A replica later than a whole interval claims the latest tick that has passed rather than the first it missed, so its claim is still held wherever that tick ran, and a pause never catches up older ticks. The claim call itself is bounded by the next tick, so a store stalled in a partition can't land a stale claim after the winner's has expired.

## The claim is named for the tick's instant

A claim named by the clock time and the zone would let a timezone change between replicas run one instant twice, when the old and new zones agree on it. So the claim is named by the tick's instant in UTC. A London-to-New-York move stays two ticks (09:00 in each is a different instant), and a change to a zone that puts the tick on the same instant shares its claim. Two instants of one clock time can't both run, since a repeated clock time ticks only the first time it occurs. The cost is that a job running hourly or more often in a zone with daylight saving skips the repeated hour's ticks, and a clock time the clocks skip doesn't run that day, so the README recommends UTC for frequent jobs.

## Overlap is skipped by default

The jobs this module is for (purges, reapers, cache warming) race with themselves when two runs overlap, and an overlap means a job is too slow for its interval, which a counted skip shows. So a tick whose job is still running anywhere is skipped, through a run lock kept alive while the job runs; `AllowOverlap` opts out. Kubernetes, ofelia and Laravel all allow overlap by default, Laravel partly because its overlap lock outlives a crash by a day. lock's keep-alive takes that cost away: a replica that dies mid-run frees its job within a minute.

## Sources are read and diffed, not pushed

Jobs an app keeps as data, such as per-tenant schedules in its own database, come from a source the app implements: it lists keyed entries and runs one by key. Each replica reads its sources at start, on an interval and whenever the app asks, and diffs each read by key. Pushing changes to every replica would need a transport schedule doesn't own; reading keeps the database the truth, and a broadcast handler calling `Refresh` makes edits take effect within milliseconds. A tick calls the source with the key, so the app reads its row afresh and a row deleted since the last read simply returns. schedule owns no table and imports no database client or broadcast, which keeps each service's data its own.

## A run carries its tick

Work a job sends on, such as a queue message, needs an ID that's the same when a tick is retried, and the clock when the job starts is the wrong input when its timer fired late. The run's context carries the tick it was scheduled for, so the job, key and tick make a deterministic ID.

## Runs are capped per replica, by operator config

Many entries can fall due at once, such as every tenant's job at midnight. One goroutine per entry would start them all together, each making lock calls and loading the app's stores, so runs go through a worker pool, alitto/pond, capped at `concurrency` runs per replica, 100 by default. Queued ticks wait as small closures rather than parked goroutines, and one still waiting at its next tick is skipped as late. The cap follows from the capacity of the stores the operator runs, so it's operator config, as queue's concurrency is; the cron expressions stay in code.

## Stopping is not failing

A run the app's stop cuts off counts as stopped and logs at info, so deploys don't raise failures. `Stop` waits for runs and source reads, then gives up a second before its deadline, as queue's worker does, so the lock store's close and telemetry's flush still get time. `Serve` doesn't wait for a source read still in progress, so a source that ignores its context can't hang shutdown.
