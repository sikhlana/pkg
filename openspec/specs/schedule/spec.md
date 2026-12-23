# schedule Specification

## Purpose

Runs a service's periodic jobs, whether fixed in code or listed as data by the app, once per tick across all of its
replicas, each in its own timezone, without overlapping runs unless a job allows them.

## Requirements

### Requirement: Jobs run at the ticks their cron expression matches

A job SHALL run at each tick its cron expression matches in its timezone, for as long as the command it's registered
in runs the scheduler's runner. A command that registers jobs without the runner SHALL run none of them.

#### Scenario: A job runs at each matching tick

- **WHEN** a job scheduled every five minutes is registered and the runner runs from 10:02 to 10:17
- **THEN** the job runs three times, at 10:05, 10:10 and 10:15

#### Scenario: Without the runner nothing runs

- **WHEN** a command registers a job but doesn't opt in to the runner
- **THEN** the job never runs

### Requirement: Each tick runs on one replica

Every process sharing a lock store SHALL run a given tick of a job or entry at most once between them, including a
process whose timer fires late, however late, or whose clock runs up to five minutes behind, which SHALL skip a tick
another process already ran, even after the winning run has finished.

#### Scenario: Two replicas, one run

- **WHEN** two schedulers on the same lock store both reach a job's tick
- **THEN** the job runs once for that tick

#### Scenario: A late replica skips a tick that already ran

- **WHEN** one replica runs a tick to completion and a second replica's timer fires for the same tick afterwards
- **THEN** the second replica doesn't run it

#### Scenario: A replica whose clock runs behind skips the tick

- **WHEN** a second replica's clock runs two minutes behind the first's, and the first runs a tick
- **THEN** the second replica reaches the tick two minutes later and doesn't run it

#### Scenario: A replica waking hours late doesn't re-run an old tick

- **WHEN** a replica is suspended for three hours while another runs every tick of a job scheduled every five
  minutes, and then resumes
- **THEN** the resumed replica runs no tick the other already ran

### Requirement: A run can read its tick

A run's context SHALL carry the tick it runs for, the scheduled time rather than the time the run started, so a job
can derive idempotent work from it, such as a queue message ID built from the job, key and tick.

#### Scenario: A late run reads its scheduled tick

- **WHEN** a job scheduled at 10:00 starts late, at 10:00:40
- **THEN** reading the tick from the run's context gives 10:00:00 in the job's timezone

#### Scenario: No tick outside a run

- **WHEN** code reads the tick from a context no run gave it
- **THEN** it learns there is none

### Requirement: A clock time runs at most once

A clock time that daylight saving repeats SHALL run once for a job or entry, at its first occurrence, and a more
frequent job's ticks in the repeated hour SHALL be skipped.

#### Scenario: A repeated clock time runs once

- **WHEN** a job scheduled at 01:30 daily in Europe/London reaches 31 October 2027, when the clocks go back from
  02:00 BST to 01:00 GMT
- **THEN** it runs at 01:30 BST and not again at 01:30 GMT

#### Scenario: An hourly job skips the repeated hour

- **WHEN** a job scheduled hourly in Europe/London runs through 31 October 2027
- **THEN** it runs once for 01:00, at 01:00 BST, and next at 02:00 GMT

#### Scenario: A job more frequent than hourly skips the whole repeated hour

- **WHEN** a job scheduled every 15 minutes in Europe/London runs through 31 October 2027
- **THEN** it runs at 01:00, 01:15, 01:30 and 01:45 BST, and next at 02:00 GMT

### Requirement: A clock time daylight saving skips doesn't run

A tick whose local clock time daylight saving skips SHALL NOT run that day; the job or entry SHALL next run at its
following matching tick.

#### Scenario: A skipped clock time waits for the next day

- **WHEN** a job scheduled at 01:30 daily in Europe/London reaches 28 March 2027, when the clocks go forward from
  01:00 GMT to 02:00 BST
- **THEN** it doesn't run on 28 March and next runs at 01:30 BST on 29 March

### Requirement: Timezones are named, and UTC by default

A job or entry SHALL run in the IANA timezone it names. An empty timezone SHALL mean UTC for a job, and the source's
timezone, itself UTC by default, for an entry. The host's local zone SHALL never apply, even if the app changes it
after registering jobs, and the name Local SHALL be refused like an unknown name.

#### Scenario: An empty timezone is UTC on any host

- **WHEN** a job scheduled at 09:00 daily with no timezone runs on a host whose local zone is America/New_York
- **THEN** it runs at 09:00 UTC

#### Scenario: Changing the local zone after registering changes nothing

- **WHEN** a job scheduled at 09:00 daily in Europe/Paris is registered, and the app then sets the process's local
  zone to America/New_York
- **THEN** the job runs at 09:00 Europe/Paris

#### Scenario: An entry without a timezone takes its source's

- **WHEN** a source given Europe/Paris lists an entry with no timezone
- **THEN** the entry runs in Europe/Paris

#### Scenario: The host zone can't be named

- **WHEN** a job names the timezone Local
- **THEN** the app fails to start with `ErrInvalidSchedule`, naming the job

### Requirement: Cron expressions are checked

A cron expression SHALL be the five standard fields or a descriptor such as @hourly. An expression that is malformed,
uses @every, starts with a TZ= or CRON_TZ= prefix, or can never fire SHALL be refused without panicking; a job's
refused expression or timezone SHALL fail startup with `ErrInvalidSchedule`, naming the job.

#### Scenario: A descriptor is accepted

- **WHEN** a job is registered with @daily
- **THEN** the app starts and the job runs at 00:00 in its timezone each day

#### Scenario: @every is refused

- **WHEN** a job is registered with @every 1h
- **THEN** the app fails to start with `ErrInvalidSchedule`, naming the job

#### Scenario: A timezone prefix is refused without a panic

- **WHEN** a job is registered with CRON_TZ=Europe/London and no fields after it
- **THEN** the app fails to start with `ErrInvalidSchedule`, naming the job, and nothing panics

#### Scenario: An expression that never fires is refused

- **WHEN** a job is registered with 0 0 30 2 *, which matches only 30 February
- **THEN** the app fails to start with `ErrInvalidSchedule`, naming the job

### Requirement: Apps can check an entry before storing it

An entry SHALL be checkable on its own, by its key, cron expression and timezone, accepting exactly what a source's
entry accepts, so an app can refuse an entry before storing it rather than see it skipped later. An empty timezone
SHALL pass, since the source supplies one.

#### Scenario: The check and the scheduler agree

- **WHEN** an app checks an entry, and a source then lists it alone
- **THEN** the check refuses it exactly when the scheduler skips it as invalid

#### Scenario: A bad key is caught before storing

- **WHEN** an app checks an entry keyed user@example.com
- **THEN** the check fails with `ErrInvalidEntryKey`

### Requirement: Job and source names are checked and unique

Every job and source name SHALL be non-empty, at most 64 bytes, and only lowercase letters, digits, - and _,
failing startup with `ErrInvalidName` otherwise. Jobs and sources SHALL share one namespace, and a name registered
twice SHALL fail startup with `ErrDuplicateJob`, naming it.

#### Scenario: A malformed name fails startup

- **WHEN** a job is registered as Purge.Sessions
- **THEN** the app fails to start with `ErrInvalidName`, naming it

#### Scenario: A job and a source can't share a name

- **WHEN** a job and a source are both registered as purge
- **THEN** the app fails to start with `ErrDuplicateJob`, naming purge

### Requirement: A tick is skipped while the job still runs

A tick whose job, or whose entry, is still running from an earlier tick on any replica SHALL be skipped, logged and
counted, unless the job allows overlapping runs, in which case it SHALL run alongside the earlier run.

#### Scenario: A slow job skips its next tick

- **WHEN** a job scheduled every five minutes runs for seven minutes
- **THEN** the tick during that run is skipped and counted as overlapped, and the job runs again at the tick after

#### Scenario: A job that allows overlap runs anyway

- **WHEN** the same job allows overlapping runs
- **THEN** the tick during the first run starts a second run

### Requirement: Runs are capped per replica

Each replica SHALL have at most the configured number of runs in progress at once, 100 when the operator sets none. A
tick beyond the cap SHALL wait for a slot and run when one frees. A tick still waiting at its job's or entry's
following tick SHALL NOT run, and SHALL be skipped, logged and counted as late. A tick still waiting when the app stops
SHALL NOT claim or run.

#### Scenario: A tick beyond the cap waits for a slot

- **WHEN** the cap is two and three jobs, each running for a minute, are due at one tick
- **THEN** two run at the tick, and the third starts when one of them finishes

#### Scenario: An unset cap is a hundred

- **WHEN** the operator sets no cap and 101 jobs, each running for a minute, are due at one tick
- **THEN** 100 run at the tick, and the last starts when one of them finishes

#### Scenario: A tick still waiting at its following tick is late

- **WHEN** a tick waits for a slot until its job's following tick
- **THEN** it doesn't run, and it's logged and counted as late

#### Scenario: A tick waiting at the stop doesn't run

- **WHEN** the app stops while a tick waits for a slot
- **THEN** the tick neither claims nor runs, and the stop doesn't wait for it to run

### Requirement: A dead replica doesn't block later ticks

When a replica stops in the middle of a run without finishing it, the job or entry SHALL be free to run again at its
ticks from at most one minute later.

#### Scenario: A crashed run frees its job

- **WHEN** a replica dies while running a job scheduled every five minutes
- **THEN** another replica runs the job at its next tick that falls a minute or more after the crash

### Requirement: A run stops when the app stops or its lease is lost

A run's context SHALL be cancelled when the app stops, and stopping SHALL wait for runs in flight until the stop
deadline. While a job that doesn't allow overlap runs, losing its lease SHALL cancel the run's context with cause
lock's `ErrLeaseLost`.

#### Scenario: Stopping waits for a run to return

- **WHEN** the app stops while a job runs and the job returns once its context is cancelled
- **THEN** the stop completes after the job returns, and no tick starts after the stop began

#### Scenario: A lost lease cancels the run

- **WHEN** the lock store reports a running job's lease lost
- **THEN** the job's context is cancelled with cause lock's `ErrLeaseLost`

#### Scenario: A run cut off by the stop isn't a failure

- **WHEN** the app stops while a job runs and the job returns its context's error
- **THEN** the run is counted as stopped and logged at info, not as failed

### Requirement: A failed run doesn't stop the job

A run that returns an error or panics SHALL be logged and counted, a panic SHALL never end the app, and the job SHALL
run again at its next tick.

#### Scenario: A panicking job runs again

- **WHEN** a job panics on one tick
- **THEN** the panic is logged and counted as panicked, the app keeps running, and the job runs at its next tick

#### Scenario: A failing job runs again

- **WHEN** a job returns an error on one tick
- **THEN** the error is logged and counted as failed, and the job runs at its next tick

### Requirement: A lock store failure skips the tick

When claiming a tick or taking a job's lock fails with an error, the tick SHALL NOT run, and the failure SHALL be
logged and counted, so an unreachable store never leads to duplicate runs.

#### Scenario: An unreachable store runs nothing

- **WHEN** the lock store fails every call while a job's tick comes round
- **THEN** the job doesn't run and the tick is counted as a lock failure

### Requirement: Missed ticks aren't caught up

A tick that passed while the scheduler wasn't running SHALL NOT run, and when the scheduler wakes after several of a
job's ticks have passed, it SHALL run the job at most once, for the latest tick that passed, before moving to the
job's next tick after the present.

#### Scenario: Ticks before start don't run

- **WHEN** the runner starts at 10:07 with a job scheduled every five minutes
- **THEN** the job first runs at 10:10

#### Scenario: A long pause runs once

- **WHEN** the scheduler is paused across three of a job's ticks and resumes
- **THEN** the job runs once, for the third of those ticks, then at its next tick after the resume

### Requirement: Sources are read at start, on an interval and on request

The scheduler SHALL read each source's entries when the runner starts, then each refresh interval, one minute unless
the app sets another, and promptly whenever the app requests a refresh. Requests made during a read SHALL lead to one
more read. A request without the runner running SHALL do nothing and never block.

#### Scenario: A refresh request is read promptly

- **WHEN** an app adds an entry to its store and requests a refresh
- **THEN** the scheduler reads the source again without waiting for the interval, and the entry runs from its next
  tick

#### Scenario: A request without the runner does nothing

- **WHEN** an app requests a refresh in a command without the runner
- **THEN** the request returns at once and nothing is read

### Requirement: Entry changes take effect from the next tick

After a read, a new entry SHALL run from its next tick, an entry whose cron expression or timezone changed SHALL run
on its new schedule from its next tick, and an entry no longer listed SHALL run no more ticks, while a run of it
already in flight finishes.

#### Scenario: A changed entry follows its new schedule

- **WHEN** an entry's cron expression changes from hourly to daily and the source is read again
- **THEN** the entry runs at its next daily tick and not at the next hour

#### Scenario: A new timezone runs a clock time the old one already ran

- **WHEN** an entry scheduled at 09:00 daily runs at 09:00 Europe/London, and its timezone then changes to
  America/New_York
- **THEN** it runs at 09:00 America/New_York the same day

#### Scenario: A removed entry stops

- **WHEN** an entry stops being listed while a run of it is in flight
- **THEN** the run finishes, and the entry runs no later ticks

### Requirement: An entry's tick runs its source by key

Each tick of an entry SHALL call its source's run with the entry's key, at the time of the tick, so an app that reads
the entry afresh sees any change made since the last read.

#### Scenario: A tick reaches the source with the key

- **WHEN** an entry keyed tenant-7:digest reaches its tick
- **THEN** its source runs with the key tenant-7:digest

### Requirement: Invalid entries are skipped

An entry whose key is empty, over 100 bytes, or holds a character other than a letter, a digit, -, _, the dot or the
colon (`ErrInvalidEntryKey`), whose cron expression or timezone is refused (`ErrInvalidSchedule`), or whose key
repeats within one read (`ErrDuplicateEntryKey`) SHALL be skipped, logged with that error and counted, while the
source's other entries run.

#### Scenario: A bad entry doesn't hold up the others

- **WHEN** a source lists three entries, one with the cron expression every day at 9
- **THEN** that entry is skipped, logged with `ErrInvalidSchedule` and counted, and the other two run

#### Scenario: A repeated key skips every copy

- **WHEN** a source lists two entries with the same key and different cron expressions
- **THEN** neither runs, and the repeat is logged with `ErrDuplicateEntryKey` and counted

### Requirement: A failing source keeps its last entries

When reading a source fails or panics, the scheduler SHALL keep running the entries of its last successful read, log
and count the failure, and read again at the next interval or request. A source failing SHALL never fail startup,
stop the runner or end the app.

#### Scenario: A source outage keeps the schedule

- **WHEN** a source's store becomes unreachable after a successful read
- **THEN** the entries from that read keep running at their ticks, and the next read is tried at the next interval

#### Scenario: A source failing at start doesn't block startup

- **WHEN** a source fails its first read as the runner starts
- **THEN** the app starts, jobs in code run, and the source is read again at the next interval

#### Scenario: A panicking read is a failed read

- **WHEN** a source panics while listing its entries
- **THEN** the panic is logged with `ErrPanicked` and counted as a source failure, the app keeps running, and the last
  good entries keep running

### Requirement: Runs are traced and counted by job, never by key

With a tracer provider injected, each run SHALL record a span carrying the job or source name, the entry key for an
entry, and the tick. With a meter provider, runs SHALL be counted and timed by job or source name and outcome, never
by entry key. Without them nothing SHALL be recorded, and OpenTelemetry's globals SHALL never be read.

#### Scenario: Metrics carry no entry keys

- **WHEN** a source's entries for many tenants run with a meter provider injected
- **THEN** every recorded data point carries the source's name and an outcome, and none carries an entry key

#### Scenario: No providers records nothing

- **WHEN** jobs run with no tracer or meter provider in the graph
- **THEN** nothing is recorded and OpenTelemetry's global providers are never read

### Requirement: Settings are checked when the scheduler is built

The scheduler's developer settings SHALL be checked when it's built: a negative refresh interval SHALL fail startup,
naming the field, and zero SHALL mean the default of one minute.

#### Scenario: A negative interval fails startup

- **WHEN** the app supplies settings with a refresh interval of minus one second
- **THEN** the app fails to start, naming the refresh interval field
