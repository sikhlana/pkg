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

## Rollup at archive

Durable rationale for `docs/lock.md`: why locks are separate from caching (Decision 1), why `Refresh` never re-takes
(Decision 5), keep-alive and cancellation (Decision 7), and the fencing trade-off (Decision 12).
