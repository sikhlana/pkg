# Design

## Context

See proposal.md (Why). The repo already has the pattern this change follows: queue and broadcast take a developer
registered set of connectors through an fx group, and an operator's required `mode` selects one
(`queue.ProvideConnector`, `queue.Local`, `redisbroadcast.Module`). redisbroadcast shows a Redis connector built on
`redisclient.Provider` that builds its client only when it opens. testing/<module>test modules hold consumer
doubles; none has offered a conformance suite for third-party connectors before.

Laravel Go's `cache.AtomicLock` (github.com/laravel/go-framework at c766de8, `cache/lock.go`) is the reference for
the caller API: owner tokens, `Acquire`, `Block`, `Run`, `Refresh`. Its locks live on the cache `Store`, which this
design rejects (Decision 1).

## Goals / Non-Goals

**Goals:**

- A lease lock that is correct on any connector honouring a small, testable contract.
- A third-party connector (Postgres, etcd, DynamoDB) is one constructor plus `lock.ProvideConnector`, and proves
  itself with `locktest.Conformance`.
- Every external failure has a named behaviour: a store error never reads as acquired, a lost lease cancels the work
  it protected.

**Non-Goals:**

- Fencing tokens (Decision 12).
- Mutual exclusion under arbitrary process pauses or clock jumps: a lease lock bounds overlap by its TTL, nothing more.
- Redlock or quorum locking across several independent Redis servers.
- Restoring a lock in another process from its owner token (Laravel Go's `RestoreLock`); no caller needs it yet.
- A cache. It is a separate, later change.
- Postgres and MySQL connectors. They come when a service without Redis needs one.

## Decisions

### 1. A lock module of its own, not a cache feature

A cache error degrades (treat as a miss, call the loader); a lock error refuses the work and reaches the caller as
an error, distinct from "held". A cache flush, eviction or failover
is harmless to a cache and silently frees every held lock. A per-process store is a fine cache and a broken lock on
several replicas. Sharing one store interface (Laravel Go) forces both onto the weaker guarantees. Alternative
considered: Laravel Go's single `Store` with lock methods; rejected for those reasons.

### 2. Connectors registered and selected like queue and broadcast

`lock.ProvideConnector(name, constructor, anns...)` registers into `ConnectorGroup` (`group:"lock:connector"`), with
the same private-module pairing, duplicate, unknown-mode and invalid-name checks as `queue.ProvideConnector`.
`Config.Mode` is required with no default. Every registered connector is built, but building opens nothing, so an
unselected one costs nothing and validates nothing; its section is `validate:"-"` in the app's config.
Alternative considered: a single `fx.Provide` of a `Store` the app picks in code; rejected because operators choose
backends per environment, and it would differ from queue and broadcast for no gain.

Connectors, not "backends", to match the two sibling modules' vocabulary.

### 3. The connector contract: open once, three owner-checked operations

```go
type Connector interface {
    Open(ctx context.Context) (Store, error)
}

type Store interface {
    Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error)
    Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error)
    Release(ctx context.Context, name, owner string) (bool, error)
    Close(ctx context.Context) error
}
```

- `Acquire` takes `name` for `owner` when nobody holds it or the holder's lease has expired, atomically. Taking a name
  the same owner already holds succeeds and resets its TTL: that makes retrying an acquire whose reply was lost (a
  timeout after the store applied it) safe. The core never relies on it for exclusion (Decision 4).
- `Refresh` resets the TTL only while `owner` holds `name`. It never takes an expired or free name back (Decision 5).
- `Release` deletes `name` only while `owner` holds it.
- `false` with a nil error means "not yours / not free"; an error means "unknown". The core never turns an error into
  a success.

The `Locker` opens the selected connector in its `OnStart`, so an unreachable store fails startup, and closes the
`Store` in `OnStop`. `Open` must prove the store reachable within the start context (redislock pings, Decision 11),
not only build a client. A lock operation before the `Locker` has started, or after it stopped, fails with
`ErrNotStarted`, as queue's `ErrNotServing` does. The core validates names and TTLs before calling a `Store`, so a
connector only sees valid input.

### 4. The core owns everything that isn't storage

Owner tokens (`crypto/rand.Text`, one per `Lock` handle), name and TTL checks, waiting, keep-alive, release on panic,
telemetry and logging all live in the `lock` core, so no connector repeats them and every connector behaves the same
above the contract.

Caller API, on a handle that does no I/O when made:

```go
l := locker.Lock("billing-sync", time.Minute)
ok, err := l.TryAcquire(ctx)
err = l.Acquire(ctx, 5*time.Second)          // ErrNotAcquired when the wait elapses
ran, err := l.Run(ctx, fn)                   // (false, nil) when another owner holds it
err = l.AcquireRun(ctx, 5*time.Second, fn)
ok, err = l.Refresh(ctx)
ok, err = l.Release(ctx)
```

Names are non-empty and limited to letters, digits, `-`, `_`, `.` and `:` (so `sync:tenant-42` works), up to 200
bytes; anything else fails with `ErrInvalidLockName`. A TTL under one millisecond fails with `ErrInvalidTTL`: no store
honours less, and the keep-alive interval (TTL/3) must stay positive. Both are returned by every operation rather than
panicking in `Lock`, since names are often built at run time.

A handle tracks whether it holds its lock. `TryAcquire`, `Acquire`, `Run` and `AcquireRun` on a handle that already
holds it fail with `ErrAlreadyHeld`, so two goroutines sharing a handle can't both win through the store's same-owner
rule, and `Run` after `Acquire` can't release the outer hold. The handle counts as holding only until its confirmed
expiry (measured as Decision 7 says); after that an acquire goes to the store again, which the same-owner rule makes
safe, so the scheduler's "take a lease as long as the interval, don't release, try again next tick" works on one
handle. `Release`, whether it succeeds or fails, and a `Refresh` that reports the lease lost also clear the state. The
godoc says a handle belongs to one task; each concurrent task makes its own.

### 5. Refresh only extends a lease still held

Laravel Go's `Refresh` re-takes an expired lock nobody else claimed. Here `false` always means the lease is gone, so
the holder stops; a connector's `Refresh` stays a compare-and-extend instead of a second acquire, and the behaviour
won't need to change if fencing arrives (Decision 12).

### 6. Acquire with a wait polls with capped, jittered backoff

`Acquire(ctx, wait)` calls `TryAcquire`, then sleeps 50ms doubling to a 1s cap, with ±20% jitter so waiters on one
name don't stampede, never past the deadline. It returns `nil` once acquired, `ErrNotAcquired` when the wait elapses,
`ctx.Err()` when the context ends, and a store error at once. Alternative considered: Redis keyspace notifications or
pub/sub wake-ups; rejected for the first version because they are Redis-only and polling is correct on every
connector.

### 7. Run keeps the lease alive and cancels the work when it's lost

A function that outlives its TTL would otherwise lose exclusivity silently. `Run` and `AcquireRun` refresh the lease
every TTL/3 while the function runs. When a refresh returns `false`, the lease is lost: the function's context is
cancelled with cause `ErrLeaseLost`, and `Run` returns the function's error joined with `ErrLeaseLost`. When a refresh
errors, the core keeps trying each tick. The lease's confirmed expiry is measured on the monotonic clock from when
the last successful acquire or refresh was sent, never from its reply, so the core's view is never later than the
store's. Once that expiry minus one keep-alive interval passes without a successful refresh, the core treats the lease
as lost, so the function is told to stop before the store can free the name. That cancel fires from its own timer at
the deadline, independent of any refresh in flight, and each refresh runs on a context ending at that deadline, since
a store client may not interrupt a blocked call without one (redisclient on standalone Redis with no timeouts set).
Each successful refresh moves the deadline and the timer. The function decides how to stop; the
core can't stop it. When the function returns, `Run` stops the keep-alive and waits for it before releasing, so a
refresh racing the release never logs a spurious lost lease. Alternative considered: no keep-alive, documenting
"choose a TTL longer than the work" (Laravel Go); rejected because the failure is silent.

### 8. Release runs even when the caller's context has ended

`Run`'s release happens after the function returns or panics, often because the context ended. It uses
`context.WithoutCancel(ctx)` bounded by the lease's TTL (releasing after expiry is pointless). A failed release is
returned joined with the function's error and logged; the lease frees itself at expiry. A panic is re-raised after the
release.

When the store's acquire returns an error, its outcome is unknown: the store may have taken the name. `Run` and
`AcquireRun` then make one best-effort, owner-checked release on the same bounded context (harmless if the name was
never taken), don't call the function, and return the acquire error, so an unknown outcome doesn't block the name for
a full TTL.

### 9. Telemetry and logging

`Params` takes optional `trace.TracerProvider` and `metric.MeterProvider`, with a no-op for each absent one, never the
globals. Spans cover acquire (including its wait), refresh and release, with the lock name as an attribute. Metrics
carry no lock name, since names may be per tenant: acquires by outcome (`acquired`, `held`, `timeout`, `cancelled`
when the context ends during a wait, `error`), leases lost, and wait duration. Input the core rejects (an invalid name
or TTL, `ErrAlreadyHeld`, `ErrNotStarted`) reaches no store and is not counted. The optional `*slog.Logger` in
`Params` (discarding when absent, as queue's `WorkerParams` does) logs only a lost lease and a failed release, at
warn.

### 10. local: an in-process connector

`lock.Local` is a mutex-guarded map of name to owner and expiry, zero value ready, registered as `local` by `Module`.
It honours the full contract within one process, so it also serves tests and single-binary tools. Each acquire
prunes expired entries, so per-tenant names don't accumulate in a long-lived binary. Its README and godoc say it
excludes nothing across processes.

### 11. redislock: single-key Lua scripts

`redislock.Config` holds a required `key_prefix` (letters, digits, `-`, `_`, `.`, so no prefix and name can make
another's key; the key is prefix, colon, name) and a `client` section of `redisclient.Config`. `Open` validates the
section, builds a client named `lock` through `redisclient.Provider`, and sends a `PING` bounded by the start context,
closing the client and failing if it errors, since the Provider connects lazily; `Close` closes it. `Acquire` is one Lua
script (take when absent or owned by the caller, `PX` the TTL rounded up to whole milliseconds), `Refresh` and
`Release` are compare-and-extend and compare-and-delete scripts, run through go-redis's `Script` (EVALSHA with EVAL
fallback). Every script touches one key, so Cluster routes it. go-redis is already the client `redisclient` wraps; no
new dependency.

### 12. Fencing tokens deferred, with an additive path

A lease lock can't stop a holder paused past its TTL from writing afterwards; a fencing token can, if the protected
resource checks it. Saif chose to leave it out for now. If needed later: an optional `FencingStore` interface with
`AcquireFenced(ctx, name, owner, ttl) (token uint64, ok bool, err error)`, detected by the core, and a caller-side
`Lock.AcquireFenced` that fails on a connector without it. Existing connectors and callers keep working. Its cost: a
per-name counter that must outlive leases, and two API paths.

### 13. locktest: conformance suite and fake

`locktest.Conformance(t, func(t *testing.T) lock.Connector)` opens the connector, closes its `Store` with
`t.Cleanup`, and runs the contract as subtests, the same list the locktest spec gives:

1. a free name is acquired;
2. an owner acquiring a name it already holds succeeds and resets the TTL;
3. a held name isn't taken by another owner;
4. an expired lease can be taken;
5. `Refresh` and `Release` by a non-owner change nothing;
6. `Refresh` never takes back an expired lease;
7. a release after expiry and re-take leaves the new owner holding;
8. N racing owners produce exactly one winner;
9. names are independent;
10. a call with a cancelled context returns promptly.

Each subtest uses fresh random names, so a store shared with other tests or parallel runs never collides. Expiry
cases use TTLs of a few hundred milliseconds with `assert.Eventually`, so slow connectors pass. `lock.Local` runs it
in locktest's own tests (lock's tests can't import locktest); `redislock` runs it against a testcontainers Redis,
standalone and Cluster, skipped under `-short`.

`Conformance` takes a real `*testing.T`, since its subtests run through `t.Run`, so a stub `testing.TB` can't observe
its failures. locktest's own test of a broken connector re-runs the test binary in a subprocess, gated by an
environment variable, and asserts the output reports `--- FAIL` for the stale-release subtest.

`locktest.Fake` is an in-process store with `Hold(name)` (another owner holds it until `Free(name)`) and `Fail(err)`
(every store call returns `err`), so app tests can drive the held and error paths. `Fake.Option()` registers it with
`lock.ProvideConnector("locktest", ...)` and `fx.Decorate`s `lock.Config` to set `Mode` to `locktest`, so it replaces
whichever connector the app selected without reaching into lock's private tags. fx allows one decoration of a type
per scope, so an app decorating `lock.Config` itself puts one of the two in an `fx.Module`; the godoc says so, as
`httpclienttest.Fake.Option`'s does.

## Risks / Trade-offs

- [A paused holder writes after its lease expired] → Documented in the README and the spec as a lease's limit;
  keep-alive narrows the window; fencing is the additive fix (Decision 12).
- [Redis failover with asynchronous replication can lose a just-taken lock, letting a second owner take it] → Stated
  in redislock's README; Redlock is a non-goal.
- [Clock skew on a connector that compares wall clocks across processes] → The contract leaves expiry to the store's
  own clock (Redis TTL, `local`'s single process); the conformance suite's README tells connector authors to do the
  same.
- [Keep-alive traffic: one refresh per TTL/3 per running `Run`] → Bounded by the number of concurrent `Run` calls;
  locks are coarse-grained by nature.
- [Polling latency of up to 1s after a release] → Acceptable for job-level coordination; wake-ups are a possible
  later optimisation.
- [Redis eviction frees held locks: every `volatile-*` policy evicts keys with a TTL, which every lock key has, and
  `allkeys-*` evicts anything] → redislock's README says to run it on a Redis with `maxmemory-policy noeviction`, or a
  dedicated one, not on a cache's Redis.

## Migration Plan

Release in three tiers, one pull request each, as the constitution requires: `lock` first; then `locktest` (requires
published `lock`); then `redislock` (its tests require published `locktest`). The change archives on the last tier's
branch. Nothing existing changes, so there is nothing to roll back beyond not adopting the modules.

## Review fixes

Round 1 of the implementation review (2026-12-10), each now covered by a test in `lock`:

1. A function leaving `Run` through `runtime.Goexit` (`t.FailNow`, `require` in a test) skipped the keep-alive's stop
   and the release, so the lease was refreshed until the process exited. The stop and release now run from a defer
   around the function, which also covers a panic without recovering it.
2. `Run` and `AcquireRun` gave the handle's claim back straight after acquiring, so once a refused refresh cleared the
   handle's expiry, a second acquire on the same handle won through the same-owner rule and the run's release freed
   it. The claim is now held until after the release (refines Decision 4).
3. A context that had ended counted as a store error, outcome `error`, and sent an unneeded release. Now a context
   ended before the call reaches no store and returns its error; a store call that fails because the context ended
   counts as `cancelled` (Decision 9) and still gets the unknown-outcome release, since the store may have applied it.
   Round 2 extends that release, Decision 8's, from `Run` and `AcquireRun` to all four acquire paths.
4. `Acquire(ctx, wait)` checked the wait only between polls, so a store call blocked on the network could hold it
   past the wait. Each call during a wait now runs on a context ending with the wait; that ending maps to
   `ErrNotAcquired` and outcome `timeout`, and `AcquireRun` releases what it may have taken (refines Decision 6). A
   wait no longer makes a last attempt at its deadline: the attempt would start with an ended context.
5. The first refresh was scheduled TTL/3 after the keep-alive started, while the deadline was measured from the
   acquire's send, so a slow reply ate into the first refresh's window and a healthy store could lose the lease. Each
   refresh is now scheduled TTL/3 after the previous acquire or refresh was sent (refines Decision 7).
6. Godoc in the new files now links every symbol it mentions with `[Name]`, as the constitution asks.

Round 2 (2026-12-10):

1. After a failed refresh, the keep-alive scheduled the next try a full interval after that refresh was sent, which is
   the deadline, so one transient error cancelled the run with a third of the TTL left. A failed refresh is now retried
   a quarter of the interval later, never past the deadline (refines Decision 7's "keeps trying").
2. `TryAcquire` and `Acquire` returned after a store call with an unknown outcome (a store error, or the wait or the
   context ending mid-call) without the owner-checked release `Run` and `AcquireRun` make, so the store could hold the
   name for a full TTL with no handle believing it held it. The release now lives in the shared acquire path, so all
   four acquire paths make it, each still returning what it did before (extends Decision 8).
3. An acquire span was marked failed for outcomes `timeout` and `cancelled`, so a scheduler polling a busy name would
   fill traces with error spans. Only outcome `error` marks the span; `lock.outcome` still says which (refines
   Decision 9).
4. `lock`'s README referred to redislock and locktest, which publish after it. Its examples now use mode `local` and a
   hand-written connector sketch; tasks 5.4 and 6.4 add those references once the modules exist.

Round 3 (2026-12-10):

1. A failed store acquire counted as a timeout or a cancellation only when its error matched the ending context's, but
   go-redis reports a context deadline as a socket's i/o timeout, so on redislock a wait running out mid-call came back
   as a store error, outcome `error`. A failure is now classified by which context has ended, whatever the store says:
   the caller's means `cancelled`, the error then matching the context's too; the wait's means `timeout`,
   `ErrNotAcquired` (refines Decision 6 and round 1's finding 3).
2. The releases the core makes on its own, after a run and after an acquire with an unknown outcome, were bounded only
   by the TTL, so a cancelled caller against an unreachable store waited out the whole lease, an hour for a scheduler
   leasing its interval. They are now bounded by the shorter of the TTL and 5s; the lease still frees itself at its
   TTL (refines Decision 8).
3. The keep-alive's stop didn't wait for a lost lease already being reported from the deadline timer, so `Run` could
   return while that goroutine still cancelled, counted and logged. A test with a slow log handler showed it; stop now
   waits for it.
4. The `TryAcquire` and `Acquire` godoc are reflowed to 120 columns.

Round 4 (2026-12-10):

1. Once a failed refresh reached the deadline, the keep-alive reset its timer to the time left, zero or less, and
   refreshed in a tight loop until the deadline's timer lost the lease: 73 refreshes across five 30ms runs against an
   always-failing store, where four a run are due. A failed refresh now schedules no retry that can't start before
   the deadline, leaving the timer to lose the lease (refines Decision 7 and round 2's finding 1).
2. `Local` read the clock before taking its mutex, so a call that waited for it judged expiry by a stale time and
   could refresh or re-take a lease that had expired meanwhile. Each method now reads the clock after the lock.
3. The `TryAcquire` and `Acquire` godoc now say a call can return up to the shorter of the TTL and 5s after ctx ends,
   the round-3 release bound, as `Run`'s godoc and the README already did.
4. The tests that wait a second or more (the 5s release bound, the two 2s deadline tests and the waiter released
   after 1.4s) skip under `-short`; `make test` still runs them.
5. The fixed-sleep tests of a refresh and of a same-owner re-acquire left about 50ms of slack; they now use a 600ms TTL
   with 300ms of slack.

Round 5 (2026-12-10):

1. `lock.acquire.duration` is in seconds but took the SDK's default buckets, made for milliseconds, so nearly every
   acquire fell in the first. It now sets boundaries from 5ms to 60s.
2. A store call failing after the wait's deadline came back as bare `ErrNotAcquired`, so a hung store looked like a
   busy name. A store error other than the deadline itself is now wrapped beside `ErrNotAcquired`; the outcome stays
   `timeout` (refines round 3's finding 1).
3. A backoff sleep that ran to the deadline was followed by a call on a context about to end, which a networked store
   fails with an i/o timeout and an unknown-outcome release. The wait now returns `timeout` when the sleep leaves no
   time.
4. A lost lease reported between fn returning and the keep-alive stopping: no change. `stop` is already the first
   statement after fn returns and marks the keep-alive stopped under the lock `lose` checks; the instructions between
   fn's return and that lock can't be removed, and an expiry winning that race is the deadline, a third of the TTL
   before the lease ends, so reporting it errs on the safe side.
5. The `AcquireRun` godoc now says fn's errors come back unchanged, so `ErrNotAcquired` alone doesn't prove fn didn't
   run.
6. The jittered backoff could reach 1.2s against a documented 1s; it's now capped at 1s, and the README says so.

Round 6 (2026-12-10), nits only; round 5's finding 4 accepted as recorded:

1. The `ProvideConnector` godoc suggested `fx.OnStart` and `fx.OnStop` annotations, but every registered constructor
   is built, so such hooks would run for unselected connectors too. It now names only `fx.ParamTags` and `fx.From`,
   and says a connector does its work in `Open` and `Close`.
2. The `Acquire` and `AcquireRun` godoc and the README now say a wait of zero or less makes one attempt bounded only by
   ctx, not by the wait. No behaviour change.
3. The duration buckets were a package-level slice; they're now passed inline in `newInstruments`, whose godoc is back
   on it.
4. Expiry tests slept the TTL plus 10ms; they now sleep twice the TTL.

Tier 2 (testing/locktest), round 1 (2026-12-10), each now covered by a test in `locktest` that re-runs its test
binary against a broken connector:

1. The cancelled-context case timed each call only after it returned, so a connector blocking on a cancelled context
   hung the test binary until go test's timeout, naming no case. Each call now runs in a goroutine, and the case fails,
   naming the operation, when it hasn't returned within a second; the stuck call is left behind.
2. Waiting for a lease to expire continued after the wait ran out, so a lease that never expired piled further failures
   on the real one. The wait now stops the case at "never expired".
3. The case list was a package-level variable; `Conformance` now ranges over a function's result, as the constitution
   asks of global state.
4. `lock`'s Test Helpers snippet never started its app, so copied code got `ErrNotStarted`; it now starts it and stops
   it through `t.Cleanup`.
5. That snippet said `Fake.Fail` fails every store call. `Fail` covers the three lease calls (acquire, refresh and
   release) only, never `Open` or `Close`, so an app under test still starts and stops; the snippet now says so.

Noted, not acted on: `Fake.Hold` keeps its own copy of lock's name rule, so a hold on a name lock would reject fails
the test; lock's rule is stable and unexported, as httpclienttest's input checks are its own.

Tier 2, round 2 (2026-12-10), each covered by a broken connector in `locktest`'s subprocess re-run:

1. The suite passed a connector whose refresh confirmed the owner but never extended the lease: every refresh hit a
   lease still live, so in production `Run`'s keep-alive would succeed while the lease ended at its first TTL.
2. It also passed a connector leasing names for a thousandth of their TTL, since every "still held" check ran straight
   after acquiring.

Both fold into "a held name is not taken by another owner", keeping the spec's ten cases: the holder refreshes its
300ms lease to a minute, and the name must still be its own 300ms after that refresh was sent. The review suggested
timing that by a sentinel name's expiry; a store that scales every TTL down expires the sentinel early too, which the
thousandth-TTL connector proved, so the wait is a 300ms sleep on the caller's clock. It waits for no expiry, only
bounds how short a minute's lease may be, so it doesn't conflict with the spec's polling for expiry, and a slow store
still passes.

Tier 2, round 3 (2026-12-10):

1. Round 2's held-name check gave its first lease 300ms to outlive an acquire, another owner's acquire and the
   refresh's arrival, so a correct connector over a store with round trips of about 160ms failed it, against the
   slow-connector requirement; a loaded runner could hit the same window. A `lock.Local` wrapper adding 80ms before and
   after each call reproduced it. The first lease is now `heldTTL`, one second, and the case checks the name is still
   held a second after the refresh was sent. The non-extending refresh and the thousandth-TTL lease still fail it, and
   the 160ms wrapper passes in `locktest`'s tests, skipped under `-short`.

Tier 2, round 4 (2026-12-10):

1. Opening the connector and closing its store had no time limit. The call the cancelled-context case leaves behind is
   still running when the store closes, so a store whose `Close` waits for calls in flight (a connection pool's)
   hung the binary until go test's timeout, as did an `Open` that never returned, naming no case; broken connectors
   for both reproduced the hang. Both now run in a goroutine bounded by five seconds, failing the case with
   "locktest: opening the connector" or "locktest: closing the store", through the helper the cancelled-context case
   now shares.
2. The broken-connector test handed its parent's `*testing.T` to the connector it built, so an unknown kind called
   `FailNow` on the parent from a subtest; it now uses the subtest's.
3. `Fake.Fail` was tested through an acquire only; a test now shows a handle's refresh and release failing with the
   test's error and the lease still held once `Fail(nil)`.
4. `Fake`'s godoc links `[lock.Local]`.

Noted, not acted on: the held-name case failing at round trips of about 500ms, and `Fake` not pruning expired leases.

Tier 2, round 5 (2026-12-10):

1. The re-acquire case had round 3's flaw: behind round trips of about 160ms its 300ms first lease had expired before
   the re-acquire arrived, so a store whose re-acquire didn't reset the TTL passed. It now takes the same shape as the
   held-name case: a one-second first lease, and the name still held a second after the re-acquire was sent. A
   broken store whose re-acquire leaves the lease fails it bare and behind the 160ms round trips.
2. Running Open, Close and the cancelled-context calls on goroutines of their own (rounds 1 and 4) turned a panic in
   one into a crash naming no case. The goroutine now recovers it and the case fails naming the step, with the panic's
   value and stack.
3. The broken-connector re-runs now also check each failure's message, so each proves the check meant to catch it
   does. The thousandth-TTL store failed the held-name case at its plain second-owner check, since its one-second
   lease lasted 1ms; it now leases a hundredth of the TTL, so its first lease survives and a minute's lease, 600ms,
   fails the check after the refresh.
4. The case list in the godoc and README said a refresh keeps the name for the refresh's TTL; it now says what is
   checked: the name is still held a second after the refresh, or re-acquire, was sent.
5. The godoc and README now say Open and Close must each return within 5s, and that Close may run while a call the
   cancelled-context case left behind is still in flight.

Tier 2, round 6 (2026-12-10):

1. The hundredth-TTL test store gave the held-name case a 10ms first lease, a window a loaded runner could miss, so
   the case would stop before the check its re-run asserts; unreproduced, but structural. It now scales only the
   refresh's TTL, so the first lease is a real second and only the post-refresh check fails it.
2. An `Open` leaving its goroutine through `runtime.Goexit` read as returned, and an `Open` returning neither a store
   nor an error got through; either way the case then panicked on a nil store. The call helper now reports "exited
   without returning", and a nil store fails "locktest: opening the connector returned no store". Broken connectors
   for both are in the re-run test.
3. The suite ran twice under `-short`; the fake's run now skips there, leaving `Local`'s.

Noted, not acted on: a panic in an acquire inside an expiry poll or a racing goroutine still crashes the binary, with
the connector's stack, so its author sees it.

Tier 2, round 7 (2026-12-10):

1. `Open` got the subtest's context, live for the whole case, where an app's `Locker` opens the store on fx's start
   context, cancelled once start returns, so a store that kept Open's context for its calls passed the suite and then
   failed every call after startup. A broken store doing that reproduced it. Open's context now ends as soon as Open
   returns, and the godoc and README say so.
2. Three godoc lines ran past 120 columns; they're re-wrapped.

Tier 2, spec edits (2026-12-10, Saif's call): the locktest spec now says `Fail` fails acquire, refresh and release
while opening and closing keep working, and the held-name case covers a refresh, with a scenario for a connector whose
refresh doesn't extend the lease.

Tier 3 (redis/redislock), round 1 (2026-12-10), each covered by a test in `redislock`:

1. On a single node redisclient sets no socket timeout and go-redis bounds a command by its context's deadline alone,
   so a script call on a cancel-only context (a signal context, `TryAcquire`'s) stayed blocked while Redis didn't
   answer, against the contract that a call with a cancelled context returns promptly; the conformance suite's
   cancelled-context case passed because go-redis checks a context already cancelled before sending. Each script now
   runs on a goroutine while the call waits for it or for the context, as `redisbroadcast`'s publish does, returning an
   error matching the context's; an abandoned script may still apply, which the core already treats as an unknown
   outcome. A test pauses Redis's writes and cancels each of acquire, refresh and release mid-call.
2. No test checked the client's name, so dropping `WithName("lock")` passed; a test now reads `client=lock` from the
   password-load record the Provider logs through the named client's logger.
3. Godoc in `redislock.go` and `connector.go` now links `[Module]` and `[Config]`.
4. `lock`'s README "Writing a connector" sketch read `c.Lock.Postgres` after the Configuration example lost its
   Postgres field; the sketch now shows the `LockConfig` it assumes.

Noted, not acted on: `Release` reporting false when go-redis retries a script whose reply was lost (the lease is
released either way); `millis` overflowing for TTLs near `math.MaxInt64`. The 1.5ms scenario's "remaining time
straight after" half can't be read reliably over a container round trip; the test checks the expiry sent, `2`, and
that Redis expires the key. That's a spec wording point for Saif.

Tier 3, round 2 (2026-12-10):

1. The cancel-only test paused Redis once in its parent, and its three parallel subtests then waited for a slot, so
   on a busy runner the 5s pause could lapse before a call was sent, which then returned nil. Each subtest now pauses
   Redis just before its call and lifts it in its cleanup, and the subtests run one after another, the test itself
   no longer parallel, as tparallel asks.
2. Since round 1, `run` can return before an abandoned script reaches Redis, for instance while its connection is
   still authenticating, so the core's unknown-outcome release could run first and find nothing, and the late acquire
   then set the key for the full TTL: a lease with no owner, every replica told "held" until it expired. An acquire
   whose script returns 1 after `run` has returned now releases the key itself, owner-checked, on a context bounded by
   the shorter of the TTL and 5s, as lock bounds its own releases. A test warms the script cache, pauses writes,
   cancels an acquire, lifts the pause, and checks the store sent the release and the name ends free; without the fix
   the key keeps its minute. A late refresh is left alone: it only extends a lease the core still treats as its own
   until its deadline. Reversed in round 3, finding 1.
3. The unselected-connector test used an empty section, which couldn't show nothing reads a file; its client now
   names a password file that doesn't exist, which any build would fail on, and start still succeeds with nothing
   built.

Pushed back, not acted on: listing `Params.Config` and `Params.Provider` as rows of their own in the README; the
sibling READMEs name fields inside the `Params` row.

Tier 3, round 3 (2026-12-10):

1. Round 2's late release is reversed and removed with its test. Owner tokens belong to the handle, not to one
   attempt, so a same-handle acquire that succeeds before the stalled script lands lets that script match the owner
   and return 1, and the late release then deleted the lease the retry legitimately held, letting a second owner in:
   worse than the ownerless lease it meant to prevent. It also never fired for a context with a deadline, whose read
   times out instead. The README and `Open`'s godoc now state the limit: an acquire abandoned when its context is
   cancelled before any deadline can still land, leaving the name held until its TTL ends, and mutual exclusion is
   never broken (wording corrected in round 4, finding 2).
2. `Open` pinged directly on its context, so on a single node a cancel-only start context (a signal context passed to
   `lc.Start` outside fx) didn't end a ping Redis never answered, the gap round 1 closed for the scripts. The ping now
   runs through the same wait as the scripts, shared as `await`, and the client is closed when ctx ends first. A test
   opens against a listener that never answers and cancels after 200ms; without the fix it hangs.
3. Godoc now links `[New]`, `[Connector]` and `[redisclient.Module]`.

Noted, not acted on: a release abandoned on a cancel-only context landing after a same-handle re-acquire; the core's
releases always carry a deadline, and the rest needs a contrived immediate re-acquire.

Tier 3, round 4 (2026-12-10):

1. Since round 1 a store call ending at its context's deadline returned an error matching
   `context.DeadlineExceeded`, bare when abandoned and joined to go-redis's i/o timeout otherwise, so lock's
   `acquireFailed` read a hung Redis under `Acquire(ctx, wait)` as a busy name and returned a bare `ErrNotAcquired`,
   the case round 5 of tier 1 had closed; a test through `lock.New` against a paused Redis confirmed it ("lock not
   acquired"). A call reaching its deadline now fails with a new exported sentinel, `ErrNoAnswer`, beside go-redis's
   own error where there is one, never matching the deadline; a cancelled call still matches its context's error. A
   socket's read deadline can fire a moment before the context's timer, so a call failing once its deadline has passed
   counts as ended even while `ctx.Err` is still nil (a looped run caught the raw i/o timeout otherwise). `Open`'s ping
   keeps matching the start context's error at the deadline, since nothing reads it as a busy name and fx reports a
   start that ran out of time as one. Tests: each lease call against a paused Redis on a 200ms deadline, the
   deadline-bound `Open` matching the deadline, and `Lock.Acquire` with a short wait, whose error is `ErrNotAcquired`
   carrying `ErrNoAnswer`.
2. The late-landing limit was scoped to a context with no deadline, but any context cancelled before its deadline is
   abandoned the same way, such as `Acquire(signalCtx, wait)`, whose call context has the wait's deadline. The README,
   `Open`'s godoc and round 3's entry now say "an acquire abandoned when its context is cancelled before any
   deadline".

Tier 3, round 5 (2026-12-10):

1. When the socket's read deadline fired before the context's own timer, `run` returned `ErrNoAnswer` while `ctx.Err`
   was still nil, and lock's `acquireFailed`, checking both contexts straight away, could take outcome `error` and
   drop `ErrNotAcquired`. Not reproduced in 50 runs of `TestAHungRedisIsntTakenForABusyName`, but the window is real:
   round 4's looping hit it in `run` itself. `run` and `Open` now wait for such a context to report itself ended before
   returning (`settle`); its deadline has passed, so that costs microseconds. No test forces the window, since a
   context can't be held between its deadline and its timer.
2. Any error at or just after the deadline was wrapped as `ErrNoAnswer`, a reply Redis did send (OOM, READONLY,
   WRONGTYPE) included. Now a `redis.Error` reply comes back unchanged, whichever way the context ended; at a deadline
   only an abandoned call, a timeout or a context error becomes `ErrNoAnswer`, and any other error, such as a refused
   connection, comes back unchanged. Unit tests drive `ended` through `export_test.go`, since a reply can't be timed to
   land at a context's end.
3. `Open` wrapped the context's error around a ping error that already matched it ("context canceled: context
   canceled"); `pingEnded` now adds it only when missing, with a unit test.

Tier 3, round 6 (2026-12-10):

1. Hiding the deadline applied to all three lease calls, though only lock's `acquireFailed` reads a deadline as a busy
   name, so a caller of `Lock.Refresh` or `Lock.Release` with a timeout got an error `local` and `locktest.Fake` never
   return. Only an acquire now hides it; a refresh's or release's `ErrNoAnswer` matches the context's error too.
2. A go-redis error wrapping the deadline ("dialing 10.0.0.5:6379: context deadline exceeded") was dropped for a bare
   `ErrNoAnswer`. Only the deadline itself is dropped now; any other error stays beside `ErrNoAnswer`, and an
   acquire's keeps only its text, so the result never matches the deadline. Unit tests cover both call kinds with a
   bare deadline, a socket timeout and a wrapped deadline.
3. The cluster race test's names all hashed into the first two nodes' slots. Two names in the third node's range join
   them, and the test checks through `CLUSTER KEYSLOT` that the names reach every node.

Pushed back, not acted on: the test app built with `fx.New` rather than `fxtest.New`, which follows redisbroadcast and
redisclient. Noted: a looped run failing in `startServer` on Docker's container start, not the code. With Saif: a spec
requirement for how lease calls fail when their context ends.

Tier 3, round 7 (2026-12-10), nits only:

1. The cluster race test split slots into equal thirds, which puts slot 5461 on the first node where redis-cli gives
   it the second; it now reads each key's shard from `CLUSTER SHARDS`.
2. Lines past 120 columns in `export_test.go`, `connector.go` and a `config.go` nolint comment are re-wrapped.
3. "A single node has no socket timeout" is only redisclient's default. The `await` and `Open` godocs, the README and
   the test comments now say "by default", and that a `read_timeout` shorter than the context ends the call first
   with go-redis's own timeout error, which comes back unchanged. `redislock.go` never made the claim, so it's
   unchanged.

Tier 3, spec edits (2026-12-10, Saif's call): the 1.5ms scenario now checks the expiry sent and Redis expiring the
key, since the remaining time can't be read reliably over a round trip; and a new requirement, "A call ending with its
context fails by how it ended", records the cancellation, `ErrNoAnswer` and error-reply behaviour the review settled.

## What happened

- Shipped in three tiers as planned: lock 0.1.0 (#115), testing/locktest 0.1.0 with lock 0.1.1 (#116), then
  redis/redislock 0.1.0 with lock 0.1.2, archived on the tier 3 branch. Each tier took the seven-round review cap or
  ended on nits; every fix is listed under Review fixes above.
- Deviations from the plan: redislock gained `ErrNoAnswer` (a hung Redis must not read as a busy name), a late
  release for abandoned acquires was added and reversed (it could break exclusion), and the locktest and redislock
  specs were edited during review (Fail's scope, the refresh check, the 1.5ms scenario, context endings).
- Open follow-ups: fencing tokens stay parked (Decision 12); noted-not-acted items are listed per round above.

## Rollup at archive

Durable rationale for `docs/lock.md`: why locks are separate from caching (Decision 1), why `Refresh` never re-takes
(Decision 5), keep-alive and cancellation (Decision 7), and the fencing trade-off (Decision 12).
