# Design

## Context

`lock.Local` (lock/local.go) is a `sync.Mutex` over a `map[string]localLease`, each lease an owner and an expiry on
the monotonic clock. Acquire drops every expired lease, then takes the name when it's absent or the caller's; refresh
and release are owner-checked. Its zero value is ready, `Close` does nothing, and a `Local` reopened by another app
keeps its leases. `Module` registers it as mode `local` (Decision 10 of the archived add-lock change). Its tests reach
into it through `export_test.go`'s `Leases()` and `Block()`, which touch the mutex and map directly.

otter v2.4.0, read from source for this design:

- `Compute(key, func(old V, found bool) (V, ComputeOp))` runs the function under the key's bucket lock; `found` is
  false for an entry past its expiry (`prev.live`), and a `CancelOp` on one removes it. It reads the clock under that
  bucket lock (mutation.go).
- An unbounded cache (no `MaximumSize` or `MaximumWeight`) never evicts. Per-entry expiry comes from an
  `ExpiryCalculator`; `ExpiryWritingFunc` sets each entry's timer on every write and leaves it alone on reads.
- A cache with expiry does periodic clean-up only on its `Clock`'s `Tick(time.Second)`; a clock giving a nil channel
  means none (cache_impl.go, `periodicCleanUp`). `CleanUp()` runs a clean-up on demand.
- `nextDeadline` keeps an entry's current deadline for a calculator duration that isn't positive (deadline.go), so a
  new entry given 0 never expires.
- The default `Clock` is documented as `time.Now().UnixNano()`. In v2.4.0 it's implemented as the wall clock read once
  at build plus `time.Since` that start, so monotonic in practice, but that's undocumented.
- Its go.mod requires testify and, indirectly, `go.yaml.in/yaml/v3`, which lock already has.

## Goals / Non-Goals

**Goals:**

- `Local` keeps the same exported API, zero-value readiness, reopen behaviour and full store contract, on otter.
- Expiry stops costing a scan of every lease per acquire, and stale names still don't pile up.
- The cache module can take the same dependency later without a second in-memory map design.

**Non-Goals:**

- A bounded `Local`. A size bound evicts, and an evicted lease is a freed lock, two holders at once.
- Changing locktest's `Fake`. It carries hold and fail state a cache doesn't model, and it mirrors `Local`'s contract,
  not its storage.
- A new mode or connector. `local` stays the only built-in.

## Decisions

### 1. otter over the hand-rolled map

A concurrent map with per-entry expiry and atomic compare-and-write is a solved problem, and otter is maintained,
benchmarked and adds no module lock doesn't already have beyond itself and testify. The cache module will need the
same thing, so one dependency serves both. Alternative considered: keep the map and replace the scan with a min-heap
of expiries; rejected as more hand-rolled code for a problem otter already solves.

### 2. Each operation is one Compute

The lease value is `{owner string; ttl time.Duration}`, and the `ExpiryCalculator` is an `ExpiryWritingFunc`
returning the entry's `ttl`, so every write sets the lease's expiry to its own TTL from now. An acquire or refresh
with a TTL that isn't positive returns `InvalidateOp` once its owner check passes, so nothing is stored and the name is
free at once, as the old `Local` left it.

- Acquire: first `CleanUp()`, so expired names are cleared on later acquires as the old scan cleared them; then
  `found` false or `old.owner == owner` returns `WriteOp` with the new lease; otherwise `CancelOp`.
- Refresh: `found` and `old.owner == owner` returns `WriteOp` with the new TTL; otherwise `CancelOp`, so an expired
  lease is never taken back.
- Release: `found` and `old.owner == owner` returns `InvalidateOp`; otherwise `CancelOp`.

The result comes from a variable the function sets, not from `Compute`'s returned `ok`, which reports only whether an
entry exists afterwards. Each call checks `ctx.Err()` first, as now. Nothing inside a `Compute` function calls back
into the cache, since its bucket locks aren't reentrant. otter reads the clock under the bucket lock, so a call that
waited for another on the same name still judges expiry by the time it runs, which the existing
`TestLocalJudgesExpiryAfterWaitingForItsLock` checks.

### 3. Local owns a monotonic Clock

otter's documented clock is wall-clock nanoseconds; its monotonic behaviour today is an implementation detail a
release could change, and an NTP step would then end or extend every lease at once. `Local` owns the guarantee by
handing otter a `Clock` whose `NowNano` is `time.Since` the cache's build time (monotonic), and whose `Tick` returns
nil, so otter does no periodic clean-up, and an `Executor` that runs each task on the caller, so maintenance after a
write runs there too. `Local` runs nothing in the background: acquires clean up instead (Decision 2). The caller-run
executor is safe because no `Compute` function calls back into the cache and there's no `OnDeletion`. Consumers checking for leaks, or running inside a `testing/synctest` bubble, see nothing left running.

### 4. Zero value ready, Close still a no-op

`Local` holds a `sync.Once` and the cache; the first `Open` or call builds it. `Close` does nothing, as now: the
leases stay for a `Local` reopened by another app, whose acquires keep clearing expired names. There's nothing for
`Close` to stop.

## Risks / Trade-offs

- [otter's `Compute` liveness semantics change in a later release] → lock's own tests catch it:
  `TestLocalExpiredLeaseTaken`, `TestLocalRefreshNeverRetakesExpiredLease`, `TestLocalStaleReleaseLeavesNewOwner` and
  the reacquire-resets-TTL test run against `Local` in lock's CI, including on a Dependabot bump of otter. locktest's
  conformance run doesn't: it pins a published lock.
- [Expired entries for names never touched again stay until a later acquire clears them] → An expired name is cleared
  by the first acquire after its roughly one-second timer slot passes, so up to about a second later than the old
  scan, which cleared it on the first acquire after expiry. A process that stops acquiring keeps its expired names, as
  before.
- [A new dependency for every `lock` user] → otter adds itself and testify, which lock already requires.

## Migration Plan

This change branched from `origin/main` at the published `lock/v0.1.2` and takes `lock` to 0.2.0: gorelease's floor
demands a minor bump for an added requirement. No consumer changes are needed.

## Review fixes

Round 1 (2026-12-10):

- A TTL that isn't positive made a lease that never expired, and a refresh with one reset nothing, since otter keeps a
  deadline for such a duration. The calculator now returns at least one nanosecond (Decision 2);
  `TestLocalNonPositiveTTLExpiresAtOnce` covers acquire and refresh.
- Every `Local` started otter's clean-up goroutine, which nothing stopped, so a consumer under a goroutine-leak check
  or in a `testing/synctest` bubble would see a leak or a hang. Changes Decisions 3 and 4: the clock gives no ticks and
  each acquire runs `CleanUp()` first (Decision 2). `TestLocalLeavesNoGoroutine` checks that nothing is left running;
  `TestLocalAcquireClearsExpiredNames` checks that an acquire, even a refused one, clears expired names.
- The clean-up test counted three 50ms leases through a helper that ran a clean-up, so a slow runner could see fewer.
  It now counts only after the wait, and `export_test.go`'s `Leases()` no longer cleans up, so it shows what acquires
  cleared.

Round 2 (2026-12-10), nits:

- A one-nanosecond floor on the expiry still left a lease alive until a coarse monotonic clock moved. Acquire and
  refresh now drop the name (`InvalidateOp`) for a TTL that isn't positive, and the calculator returns the TTL as is.
- otter's default executor ran each write's maintenance on a short-lived goroutine. `Local` now runs it on the caller
  (Decision 3). `TestLocalLeavesNoGoroutine` still polls, since otter starts its clean-up goroutine when the cache is
  built and that goroutine returns on its own a moment later.
- `export_test.go`'s `Block` takes the test and releases the bucket lock in its clean-up, at most once, so a failing
  test can't leave it held.
- The Migration Plan and the Risks line on clearing expired names now match what happened, and the proposal no longer
  describes a periodic clean-up.

## What happened

- Shipped as planned in one pull request: `lock` 0.2.0, with `Local` on otter v2.4.0. locktest's conformance suite
  passed against it in workspace mode (76 subtests).
- Deviation from the plan: the clean-up moved from otter's periodic goroutine back to acquire time, with a clock that
  gives no ticks and a caller-run executor, so `Local` runs nothing in the background (review round 1). A
  non-positive TTL stores nothing.
- Rolled up into `docs/lock.md` ("local: an unbounded otter cache, nothing in the background"). No open follow-ups;
  the cache module is to build on otter.

## Rollup at archive

Durable rationale for `docs/lock.md`: why `local` sits on an unbounded otter cache with its own monotonic clock, why
it's never bounded, and why `Close` stays a no-op (Decisions 1, 3 and 4, the bounded non-goal).
