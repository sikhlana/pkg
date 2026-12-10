# Design

## Context

Laravel Go's cache ([laravel.com/go/docs/cache](https://laravel.com/go/docs/cache)) gives one API over every store:
typed `Get`, `Remember`, `Flexible` (stale-while-revalidate), `Put`, `Add`, counters, `Forget`, `Flush`, values as
JSON, a key prefix, and a `Store` interface that keeps bytes only. This repo already has the pieces around it: `lock`
shows the connector pattern (registered by name, selected by a required mode, built-in in-process connector,
conformance suite in `testing/<module>test`), `redisclient` builds Redis clients, `broadcast` carries messages between
a service's replicas, and `lock.Local` shows how otter runs with nothing in the background (use-otter-local-lock).

## Goals / Non-Goals

**Goals:**

- Laravel Go's cache API, so consumers and the coming rate limiter get a familiar, proven shape.
- Pluggable stores with a small bytes-only contract, as lock's connectors are.
- A memory store, a Redis store and a tiered store (memory in front of another store) in this change.

**Non-Goals:**

- Atomic locks inside the cache (Laravel Go's `cache.Lock`): `lock` is its own module (archived add-lock, Decision 1).
- A failover store: the tiered store's L1 already keeps hot keys served while L2 is down, without hiding errors.
- Per-request memoisation (`Memo`): it needs request-scoped wiring in every app, and the tiered L1 covers repeated
  reads. It can be added later as a context-scoped option without breaking anything.
- A database store, tags, `RememberForever`: every value has a lifetime, as in Laravel Go; the database store needs
  tables and its own change.

## Decisions

### 1. Laravel Go's API, adapted to Go and the repo's rules

| Laravel Go | here | why |
|---|---|---|
| `cache.Get[T](r, key)`, the app found through the context | `cache.Get[T](ctx, c, key)`, `c` an injected `*cache.Cache` | no global state; methods can't take type parameters |
| `Remember`, `Flexible`, `Pull`, `Many` | package functions, as `Get` | typed results |
| `Put`, `PutMany`, `Add`, `Touch`, `Has`, `Increment`, `IncrementOrAdd`, `Forget`, `Flush` | methods on `*cache.Cache` | untyped |
| `Store` with lock methods | `Store` without them | locks live in `lock` |
| concurrent `Remember` misses each load | one load per key per process | `golang.org/x/sync/singleflight`, cheap and maintained |
| a debug log line per key read or written | metrics per operation and outcome, no per-key logs | per-key logs on a hot path are noise |
| memory store unbounded | bounded by bytes | eviction is safe for a cache |

`Get` returns `(T, bool, error)`; a value that doesn't decode as `T` is an error. `Remember` and `Flexible` treat such
a value as missing and compute it again. Values are encoded with `encoding/json`'s `Marshal` and `Unmarshal`, which
add no trailing newline (`codec.JSON.Encode` does, and Redis's `INCRBY` then rejects a counter), so `cache` doesn't
require `codec`. Decoding is lenient, as `encoding/json`'s is: unknown fields are ignored and missing ones left zero,
so a struct that changed shape between deploys reads half-filled rather than failing. The README tells consumers to
put a schema version in the key when a cached type changes incompatibly.

### 2. Keys

A key is a non-empty string of at most 1024 bytes without `#`; anything else fails with `ErrInvalidKey` before any
store call. `#` is reserved for the keys the core derives (Decision 5), so a consumer's key can never collide with
them. Tenant identity, where a service has tenants, goes into the keys the app builds.

### 3. The Store contract

```go
type Store interface {
    Get(ctx, key) (value []byte, ttl time.Duration, err error)     // nil, 0, nil when missing; ttl is what remains
    Put(ctx, key, value []byte, ttl) error
    CompareAndSwap(ctx, key, old, value []byte, ttl) (bool, error) // old nil: only if missing; value nil: delete, ttl ignored
    Increment(ctx, key, by int64) (int64, bool, error)             // false when missing; keeps the TTL
    Forget(ctx, key) error
    Flush(ctx) error                                               // only this store's keys
    Close(ctx) error
}
```

- `Get` returns the remaining lifetime, so a layer copying the value (Decision 9) never keeps it longer than the
  store would.
- The core never passes a lifetime of zero or less with a value to store: it turns such a write into `Forget`. A
  `CompareAndSwap` to a nil value deletes, and its lifetime is ignored.
- `Increment` fails with `ErrNotInteger` when the value isn't a decimal integer and `ErrOverflow` when the result
  wouldn't fit an `int64`, changing nothing. A decimal integer is Redis's canonical form: an optional `-`, then `0`
  alone or digits not starting with `0`, with no `+` and no spaces (defined in cachetest review round 1).
- An optional `ManyStore` (`GetMany`, `PutMany`) lets a store batch; the core falls back to one call per key.
- Counters are stored as decimal integers (`strconv.AppendInt`), which is also valid JSON, so `Get[int64]` reads them.

The core builds the rest from these:

- `Add` is `CompareAndSwap(old nil)`.
- `IncrementOrAdd` is `Increment`, then `Add` of the amount when missing, then `Increment` again when the add lost a
  race.
- `Touch` is `Get`, then `CompareAndSwap` of the same bytes with the new lifetime; `Pull` is `Get`, then
  `CompareAndSwap` to nil. When the swap loses to a concurrent write, each retries from the `Get`, up to three times,
  then fails with `ErrContended`; a key found missing reports false.

### 4. Connectors registered and selected like lock's, with a hook for layers

`cache.ProvideConnector(name, ctor, anns...)` registers into `ConnectorGroup`; `Config.Mode` is required; unknown,
duplicate and invalid names fail startup with `ErrUnknownMode`, `ErrDuplicateConnector` and `ErrInvalidName`. The
selection code is copied from lock's, with one addition: a connector may implement `Layered`:

```go
type Layered interface {
    Connector
    Under() string                                       // the mode of the store beneath
    OpenOver(ctx context.Context, under Store) (Store, error)
}
```

When the selected connector is `Layered`, the core opens the connector `Under()` names first, from the same
registrations, and passes its `Store` to `OpenOver`; the core never calls a layered connector's `Open`. The core owns
the store beneath: it closes it after the layer's store, and the layer's `Close` never closes it. An unknown name
fails startup with `ErrUnknownMode`; a `Layered` connector beneath another fails with `ErrLayeredUnder`. The tiered
store needs no access to the group, so no constructor depends on the group it registers into. `memory` and `discard`
are always registered, and their stores, `cache.Memory` and `cache.Discard`, are exported and directly constructible.

### 5. Flexible: a freshness marker on the store's clock

`Flexible(ctx, c, key, fresh, ttl, fn)` requires `0 < fresh < ttl`, else `ErrInvalidLifetime`. It stores the value
for `ttl` and a marker under `key#fresh` for `fresh`.

- Marker present: the value is fresh.
- Marker gone, value present: the value is stale. The read returns it and tries to `Add` `key#refreshing` for the
  value's remaining lifetime (the stale window, `ttl - fresh`, replaced in review round 1). Only the replica that wins starts the refresh, deduplicated in-process by the same
  singleflight.
- Both expiries run on the store's own clock, so replicas never compare wall clocks.
- The refresh runs on a context detached from the request (`context.WithoutCancel`), bounded by the value's
  remaining lifetime (the stale window, replaced in review round 1), tracked by the `Cache`.
- A failed refresh is logged once as a warning, and the stale value kept.

### 6. Read-through loads are shared bytes on a detached context

`Remember` and `Flexible` key their singleflight by cache key and share the encoded bytes, so callers asking for
different types each decode for themselves. The load runs through `DoChan` on a context detached from any one caller
(`context.WithoutCancel`), and each caller waits under its own context. One caller's cancellation never fails the
others, and a caller that gives up returns its context's error while the load goes on for the rest. The flight counts
its waiters and cancels the load's context when the last one leaves, so a hung loader nobody waits for doesn't hold
the key's flight for good. A Flexible background refresh holds a waiter of its own until it ends or the value's
remaining lifetime passes (the stale window, replaced in review round 1), so callers leaving never cancel it; only its own bound does. Loads and refreshes are tracked by the `Cache`.
`OnStop` cancels them and waits for them, then closes the selected store, and then the store beneath it when the
selected one is layered.

### 7. Store errors reach the caller

Every store error is returned, `Remember` and `Flexible` included; nothing turns an error into a miss. A failing store
is visible in the caller's error handling and in the error metric. One exception, Saif's call: when a read-through's
loader succeeds but storing its result fails, the caller gets the loaded value with a nil error. The failed write is
counted (on `cache.write_failures`, amended in review round 1) and logged as a warning once per run, since the caller holds a correct value and only the
caching failed.

### 8. The memory store: otter, bounded, nothing in the background

An otter cache with `MaximumWeight` set from `memory.max_bytes` (`DefaultMaxBytes`, 64 MiB), each entry weighing its
key plus its value. Each entry holds an absolute deadline, and its `ExpiryCalculator` returns what remains until that
deadline:

- `Put` and `CompareAndSwap` set a new deadline;
- `Increment` keeps the old one, so a counter keeps its lifetime.

It has a monotonic clock that gives no ticks and a caller-run executor, as `lock.Local` has, so it runs nothing in the
background; expired entries are cleared by later writes and maintenance on the caller. `Increment` and
`CompareAndSwap` run as one `Compute` each. otter's eviction policy decides what goes when the budget is full. The
`memory` section is mode-specific: it's `validate:"-"`, and `Config.Validate` checks it (`max_bytes` at least 0) only
when the mode is `memory`.

### 9. rediscache: plain commands where atomic already, scripts where not

`Config{KeyPrefix, Client redisclient.Config}`, validated on open as redislock's. Each key lives under
`<key_prefix>/cache/<key>` (`<key_prefix>:cache:<key>` until rediscache review round 1). The `/` separators keep cache
keys apart from redislock's `<key_prefix>:<name>` even when a service gives both the same prefix, which it naturally
would: neither a prefix nor a lock name can hold `/`, and SCAN's glob treats it as a plain character.

- `Get` is one Lua script returning the value and its `PTTL`, so the pair is consistent. A key with no expiry
  (written outside the cache) reports the largest lifetime, so a layer copies it for its own cap.
- `Put` is `SET PX`, and `Forget` is `UNLINK`.
- `CompareAndSwap` and `Increment` are single-key Lua scripts. Increment runs only when the key exists and keeps its
  TTL, and its errors map to `ErrNotInteger` and `ErrOverflow`.
- `GetMany` pipelines the `Get` script per key (`EVALSHA`), so it returns lifetimes too, and `PutMany` pipelines
  `SET PX`; go-redis splits pipelines by slot on a cluster.
- `Flush` runs `SCAN MATCH <key_prefix>/cache/*` on every primary (`ForEachMaster` on a cluster) and `UNLINK`s in
  batches. That's slow on a big keyspace, but flush is rare and operator-driven. It touches only this service's cache
  keys, where `FLUSHDB` would also free every lease sharing the Redis, and Cluster has only database 0.
- Calls return when their context ends, as redislock's do. A context with a deadline runs the command on the
  caller's goroutine, since go-redis bounds it, its wait for a pooled connection included, by the deadline; only a
  cancellable context with no deadline pays a goroutine and a channel per call, which a single node with no socket
  timeout needs (per-call cost amended in rediscache review round 3).
- Open pings Redis within the start context.

### 10. cachetiered: L1 memory over the layer beneath, broadcast drops

The `tiered` connector is `Layered`. `Config{Under string, MaxBytes, MaxTTL}` (`DefaultMaxTTL` 30s); the broadcast
topic is the constant `cachetiered`, since broadcast's connectors already scope channels per service. L1 is a
`cache.Memory`, so the module needs no otter setup of its own.

- **Reads** check L1, then L2. An L2 hit is copied into L1 for the shorter of `MaxTTL` and the lifetime L2 reports as
  remaining, so a copy never outlives its value; that holds for Flexible's markers too.
- **Writes and removals:** `Put`, `PutMany` and `Forget` go to L2, then drop the L1 copy (`Put` and `PutMany` wrote
  it into L1 until cachetiered review round 1), then broadcast `{key}`. `CompareAndSwap` and `Increment` run on L2,
  drop the L1 copy and broadcast `{key}` when they may have written (amended in cachetiered review round 1). `Flush`
  flushes L2, clears L1 and broadcasts `{all}`. Drops are broadcast on a context detached from the caller's, bounded by
  5s, on a goroutine of their own the store's `Close` waits for, so a hung broadcast never holds up a write (amended
  in cachetiered review round 3).
- **Copies racing changes:** a read copying an L2 hit into L1 discards its copy when a change or a drop landed on its
  key meanwhile, judged by a generation per stripe of 256 keys chosen by hash; a flush bumps every stripe (striped in
  cachetiered review round 3).
- **Drops:** a `broadcast.Subscriber` with `SkipSelf` drops L1 copies on the other replicas. The message is a small
  JSON struct through broadcast's codec chain; it stays within one service's replicas. The subscriber is registered
  whenever the module is listed and does nothing until a tiered store has opened. So listing the module needs
  `broadcast.Module` and its runner in the app, and opens nothing when tiered isn't selected.
- **Per-write cost:** every counter increment or swap costs one broadcast publish. A rate limiter counting per request
  is better pointed at L2's mode directly; the README says so.
- **Telemetry:** cachetiered's `Params` take an optional `MeterProvider` and `Logger`, never the globals.
- **A failed broadcast** after the L2 write succeeded doesn't fail the write: the value is in L2. It's counted
  (`cache.tiered.drop_failures`) and logged as a warning once per run, and other replicas' copies lapse within
  `MaxTTL`.
- **Lost drops:** broadcast is at most once, so a lost drop leaves a stale copy until `MaxTTL`. That's the reason for
  a short default cap, and the README says so.

### 11. Telemetry by injection

Optional `TracerProvider`, `MeterProvider` and `Logger` in `Params`, never the globals. `cache.operations` counts
each operation by `operation` and `outcome` (`hit`, `miss`, `stored`, `not_stored`, `error`), with no key. A span
`cache.load` wraps each loader call in `Remember` and `Flexible`, carrying the key; store calls aren't traced by the
core, since `redisclient` already traces Redis commands.

### 12. cachetest: conformance suite and fake

`cachetest.Conformance(t, func(t *testing.T) cache.Connector)` runs the store contract as named subtests, with fresh
random keys, expiry by polling, each call bounded, and the flush case opening a second store with the caller's `open`
and checking a flush of the first leaves the second's key (replaced in cachetest review round 1), as locktest's suite
does. It covers the cases in its spec, including the remaining lifetime `Get` reports, delete by
nil-value swap, negative and failing increments, and `ManyStore` when the store has it. Given a `Layered`
connector, it opens it with `OpenOver` over a fresh `cache.Memory` per case, as the core would over a real store.
`cachetest.Fake` is a `cache.Memory` with `Fail(err)`; `Fake.Option()` registers it as `cachetest` and decorates
`cache.Config` to select it.

## Risks / Trade-offs

- [A stale L1 copy after a lost broadcast drop] → bounded by `MaxTTL`, 30s by default; documented in cachetiered's
  README.
- [A cache Redis filling up] → rediscache's README recommends a Redis of its own for the cache, with
  `maxmemory-policy volatile-lru` (every cache key has a lifetime), never the Redis that holds redislock's leases,
  matching redislock's README. Under `noeviction` a full Redis fails every `Put`, `Add` and counter write, while
  `Remember` serves loaded values uncached and counts the failures (Decision 7).
- [Flush on a large keyspace is slow] → SCAN in batches without blocking Redis; documented.
- [Every rediscache read runs a script rather than a plain `GET`] → one round trip either way; it buys the tiered
  store's correct copy lifetimes.
- [The freshness marker doubles keys for flexible values] → only for `Flexible`; each marker is a few bytes and
  expires first.
- [New dependencies] → otter (already in `lock`), `golang.org/x/sync` (singleflight, maintained by the Go team).

## Implementation notes

- `cache` requires `configvalidator`: the constitution has a mode-dispatching `Config.Validate` delegate to the active
  section with `configvalidator.ValidateField`, and Decision 8 has `Config.Validate` check the `memory` section only in
  mode `memory`, so problems are reported under `memory.` (`memory.max_bytes`). The proposal's Impact list and task
  1.1 left it out.

### Review fixes, round 1

1. A panicking loader killed the process, since singleflight re-raises it on the flight's goroutine. The flight's
   function now recovers it and returns `ErrLoaderPanic` (a new sentinel), carrying the value and stack, to every
   waiter, storing nothing.
2. A negative `memory.max_bytes` panicked at startup in any mode, since `Module` always builds the memory connector and
   otter rejects a weigher with a maximum weight of zero. `MemoryConfig.maxBytes` now returns `DefaultMaxBytes` for any
   value of zero or less; `Config.Validate` still rejects a negative one in mode `memory`.
3. Decision 5's `#refreshing` claim lasted `ttl - fresh` from the stale read, so a failed or cancelled refresh's claim
   outlived its value and blocked the next value's refresh. The claim and the refresh are now bounded by the value's
   remaining lifetime (`Get`'s ttl), the refresh gives up its claim when it ends however it ends, and a read-through
   storing a new value gives it up too. A failed refresh is therefore retried by the next stale read.
4. Decision 11 amended: a read-through whose loaded value fails to store counted both `miss` and `error`. Each call
   now records one outcome on `cache.operations`, and the failed write is counted on a separate counter,
   `cache.write_failures`, by `operation`. Decision 7's "the failed write is counted" refers to it.
5. Decision 3 amended: `Pull` and a non-positive `Touch` swap to a nil value with a lifetime of zero or the caller's;
   the contract now says a nil-value `CompareAndSwap` ignores its lifetime, as `Memory` does.
6. The derived keys' marker was a package-level byte slice handed to stores, which may keep it; it's a string constant
   converted per call.
7. The README's examples used `rediscache`, which publishes in tier 3; they use `memory` and `discard` only, and the
   Redis and tiered stores are mentioned as coming.

### Review fixes, round 2

1. Decision 8 amended: a write whose lifetime had already run out when otter computed its expiry left a live entry,
   since otter keeps the current deadline for a duration of zero or less (none on create, the old one on update).
   `Get` reported it missing while `CompareAndSwap` and `Increment` found it. The expiry calculator now returns at
   least a nanosecond, and both `Compute` functions treat an entry past its deadline as missing, as `Get` does.
2. Decision 6 amended: a flight outlived its singleflight call while it had waiters, so a later caller's call ran on
   the flight's context, carrying a long-gone caller's values. Each flight now has a singleflight key of its own and
   leaves the flights map when its call finishes, so a later caller starts a new flight on its own context; waiters
   are still counted per flight.
3. The memory store's weigher summed lengths as int against `math.MaxUint32`, which overflows int on 32-bit targets;
   it sums in uint64.
4. Decision 11 amended: `Many` counted one outcome per key; it counts one per call, hit when any key held a value.
5. The write after a load ran on the flight's context, so a stop or the last caller leaving after the loader returned
   failed a write to a healthy store. It runs on a context detached from the flight, bounded by 5s, as the refresh
   claim's release is.
6. The README's standalone example declared a value it never used; it uses it.

### Review fixes, round 3

1. Decision 5 amended: every failed background refresh logged a warning and then gave up its claim, so a fast-failing
   loader logged about once per stale read. Refresh failures are now logged once per run, behind a flag a successful
   refresh resets, as failed writes are, and a refresh ended by its own deadline isn't logged. Confirmed first with a
   test counting log records: 20 warnings for 20 failed refreshes before the fix, 1 after.
2. A value whose remaining lifetime reads 0 (a Redis PTTL in the key's last millisecond) was claimed with a lifetime
   of 0, which the Store contract forbids. Such a read returns the stale value without claiming a refresh.
3. A successful refresh gave up its claim twice: its write already had, and the second could free a claim another
   replica took in between. Only a failed refresh gives it up after the load.
4. Stopping cleared the stop context before cancelling it, so a refresh that found the cache stopped in that gap saw
   its stop context live and logged a spurious warning. Stopping cancels it first.
5. The memory budget counts keys and values only; the godoc, the Configuration row and the README now say it
   excludes roughly 100 bytes of overhead an entry, so small entries use more.
6. The memory connector built its otter cache at graph build in every mode, against the Connector contract. The
   registered connector now builds its `Memory` on `Open`; `NewMemory` is unchanged.
7. `Remember` and `Flexible` on one key share its load, so whichever starts it decides the lifetime and the marker.
   Both godocs and the README say to read a key with one of them, not both; the read-through-joins-the-refresh test
   now uses `Flexible` for both.
8. Decision 7's parenthetical and task 3.3 still described replaced behaviour; both are amended with a note.
9. The memory connector's constructor took `Config` positionally; it takes an unexported `fx.In` struct.

### Review fixes, round 4

1. A refresh whose loader succeeded but whose write failed never gave up its `#refreshing` claim: the write stopped
   before forgetting it, and the refresh took its success branch, skipping the release and ending the run of refresh
   failures. Confirmed first with a store whose `Put` of the key fails: the claim stayed and no later stale read
   refreshed. The write now gives up the claim whatever the puts return (writing the marker only over a stored value,
   so a failed write never marks the old value fresh), and a shared load reports its write's error to a background
   refresh, which then leaves the run of refresh failures going.
2. Decision 8 amended: an entry's deadline, now plus the lifetime, wrapped for a lifetime near the largest duration (a
   natural "forever"), so the entry read as present but `CompareAndSwap` and `Increment` found it missing. The
   deadline saturates at the clock's end, as otter's does.
3. Timing tests with 50ms and 100ms margins on short lifetimes were widened (lifetimes of 500ms to 2s, sleeps well
   inside them), and the stale-claim test checks each state (stale, expired, refreshed) before acting on it.
4. The README, `Params.Logger` and `Flexible`'s godoc said each failed refresh logs; they say once per run of refresh
   failures, and not when the refresh's own window ended it.
5. A panicking loader's `cache.load` span ended without an error, since the panic was recovered outside it. The loader
   now runs through the recovery inside the span, which records `ErrLoaderPanic` with an error status; the flight
   still recovers its whole call, so a panicking store write fails the load too.

### Review fixes, cachetest round 1

1. Decision 12 amended: the flush case relied on the caller's `open` recognising it by subtest name, and never checked
   that a flush leaves other stores' keys, so a `FLUSHDB` store passed. Each call of `open` must now return a store
   whose `Flush` removes only the keys written through it (over a shared backend, a namespace of its own per call,
   such as a fresh key prefix). The flush case opens a second store with `open`, puts a key in each, flushes the first
   and checks the second's key survives. The shared-store test gives each call its own namespace over one memory store
   through a test-only prefixing wrapper. Confirmed first with a store whose `Flush` empties the shared memory store:
   the suite passed it before the fix and fails it after.
2. The replaced-value and incremented-counter checks were skipped whenever a read came back empty, so a `Put` that
   deletes rather than replaces, or an `Increment` reporting a stored counter missing, passed. Each write is now timed
   from before it was sent, and a missing read fails the case while less than the short lifetime has passed. Confirmed
   first with both broken stores, which passed before the fix.
3. The racing-swap and atomic-increment cases wrote a call's results into variables the case had already read when
   the call outlived its 5s bound, a data race under `-race`. Every store call now hands its result back through a
   buffered channel (`call[T]`), so a call left behind writes nothing the suite reads. Confirmed first with a store
   whose first swap and first increment return after the bound: `-race` reported the race before the fix.
4. Decision 3 amended: "decimal integer" was undefined, and `cache.Memory`'s `strconv.ParseInt` accepted `+5`, `007` and
   `-0`, which Redis's `INCRBY` rejects. `cache.Memory` now refuses anything but the canonical form with
   `ErrNotInteger`, the `Store` and `ErrNotInteger` godoc and the README say so, and cache's own memory tests check the
   refusals. It rides on `cache`'s 0.1.1 patch in this tier's pull request. Coordinator's decision, to avoid an interim
   `cache` release: the suite keeps only the integer rows every published store already meets (it reads `0` and `-5`
   and refuses `abc` and `1.5`), so `testing/cachetest` requires the published `cache` v0.1.0 and passes with `GOWORK`
   off. rediscache's own tests check the canonical refusals (`+5`, `007`, ` 5`) directly (task 5.3).
5. The batched case didn't check that a missing key's `Entry.TTL` is zero; it does, matching `Get`'s `(nil, 0)`.

### Implementation notes, rediscache and cachetiered

Four calls made while implementing tier 3, accepted by the coordinator in review round 1:

1. `cachetiered.ErrOpenedAlone`, a new sentinel: `Connector.Open` must exist to satisfy `cache.Connector`, cache never
   calls it on a `Layered` connector, and the constitution wants every error an exported sentinel.
2. `cachetiered.Connector.Subscriber()`, a new export, so an app building the connector without fx registers the drop
   subscriber with broadcast itself. `Module` registers it through a private relay the connector shares, since the
   connector takes broadcast's `Sender`, whose `Broadcaster` takes the `Receiver`, which takes the subscribers: taking
   the connector in the subscriber's constructor made a cycle.
3. cachetiered's section isn't validated: `max_bytes` and `max_ttl` of zero or less mean their defaults, as cache's
   memory section's `maxBytes` does, so it needs no `configvalidator`, which this design didn't name for it. An unset
   or unknown `under` still fails startup through cache's `ErrUnknownMode`.
4. rediscache has no `ErrNoAnswer`: a call ended by its context fails with an error matching the context's. redislock's
   sentinel exists so lock tells a hung Redis from a busy name, which a cache doesn't need to.

### Review fixes, rediscache and cachetiered round 1

1. Decision 9 amended: lock names may hold `:`, so a redislock lease named `cache:warm` lived at
   `<key_prefix>:cache:warm`, the key of the cache value `warm`, and inside the flush's SCAN pattern; a put overwrote
   the lease and a flush freed it. Keys live under `<key_prefix>/cache/<key>`. Confirmed first with a test holding a
   lease named `cache:warm` across a put and a flush of `warm`: it failed on the old namespace and passes on the new.
2. go-redis stamps a pipeline's transport error on every command, so `GetMany` read a timeout at its deadline as a
   command's own failure and returned it without the context's error, unlike every other call. Any command error that
   isn't a Redis reply (`redis.Nil` and `NOSCRIPT` are replies) now fails the pipeline and is classified as a single
   call's is. Confirmed from go-redis's `pipelineErrShouldStamp`; a paused Redis looped 25 times never lost the race
   to the context, so the test checks the classification directly with a stamped timeout, which failed before the fix.
3. Decision 10 amended: `Put` and `PutMany` wrote L2, then L1, as separate steps, so two writers in one process could
   interleave and leave L1 holding the value whose L2 write came first, until `max_ttl`, with `SkipSelf` leaving
   nothing to repair it. A write now drops the L1 copy after L2, and the next read copies from L2, the generation check
   guarding that copy against a racing change. Confirmed first with two goroutines putting in a loop under `-race`: L1
   and L2 disagreed within 15 to 183 rounds before the fix, and never in 500 rounds after.
4. Drops were broadcast on the caller's context, so a request ending right after L2 accepted its change left other
   replicas stale and counted a drop failure. They're broadcast on `context.WithoutCancel`, bounded by 5s.
5. Decision 10 and the cachetiered spec amended: `Increment` broadcast on `ErrNotInteger` and `ErrOverflow`, which
   change nothing, while `CompareAndSwap` skipped a swap that didn't happen. Both now broadcast only when they may have
   written: a swap that swapped, an increment that found its counter, or an unknown error.
6. A rediscache read in a key's last millisecond, whose PTTL reads 0, returned the value with a lifetime of 0, which
   `cache.Memory` reports missing; it reads as missing too.
7. The registered-but-not-selected test couldn't fail. The idle replica's store beneath now counts opens, and the test
   asserts after an observer replica has dropped its copy, so the idle one has had the same drop.
8. cachetiered's fx tests moved to `module_test.go`, as rediscache's are.
9. cache's README still called the Redis and tiered stores coming; it links both modules, published by this tier's
   merge, and `cache` takes a patch, 0.1.2.

### Review fixes, rediscache and cachetiered round 2

1. On a cluster, a pipeline's Exec returns the first failed command in the order they were added, so a missing key's
   `redis.Nil` early in a `GetMany` could hide another node's timeout, which then came back raw, without the context's
   error. The pipeline now fails when Exec's error or any command's error isn't a Redis reply. Confirmed first with
   stamped commands, a `redis.Nil` before a timeout: classified per command before the fix, as the pipeline's after.
2. `PutMany` given no values still broadcast an empty drop, bumping every replica's generation for nothing; it returns
   after the L2 call with no broadcast. Confirmed first with a spy counting broadcasts.
3. `copy`'s godoc still said a write of this process may have put a copy in L1; writes only drop now, and it says the
   compare-and-swap from no value keeps whichever concurrent read copied first.
4. The rediscache spec's lease-and-value scenario used the lock name `nightly`, which never collided; it uses a lease
   named `cache:warm` and the cache key `warm`, as the test does.
5. rediscache's classification tests sat in `classify_test.go` with no `classify.go`; they're in `connector_test.go`.

### Review fixes, rediscache and cachetiered round 3

1. Decision 10 amended: with the broadcast context detached, every tiered write waited up to 5s on the broadcast
   publish, even past the caller's deadline, so a hung broadcast Redis stalled every write in the service. Drops are
   sent on goroutines of their own, on the detached 5s context, and `Close` waits for those in flight until its context
   ends; drops are idempotent, so their order doesn't matter. Confirmed first with a broadcaster that blocks until
   released: a `Put` on a 100ms context took 5s before the fix, and returns at once after, with `Close` waiting for the
   drop. Tests reading broadcasts wait for them, through `Close` or until recorded.
2. Decision 10 amended: one generation counter for every key, bumped by every local change, remote drop and no-op
   drop, meant that under a steady fleet-wide write rate almost no L2 read survived to be copied, and `GetMany` lost
   whole batches to unrelated keys. Each key now has the generation of its stripe, one of 256 chosen by `hash/maphash`
   with a seed per store, and a flush bumps them all. Confirmed first with a store beneath that changes another key
   between the read of L2 and the copy: the copy was discarded with one counter, forced back for the check, and
   survives with stripes, for `Get` and `GetMany`.
3. Decision 9 amended: every rediscache call on a cancellable context started a goroutine and allocated a channel on
   the cache's hottest path. A context with a deadline now runs the command on the caller's goroutine, go-redis
   bounding it by the deadline; only a cancellable context with no deadline keeps the goroutine. The deadline tests
   now exercise the direct path and pass, five runs in a row. The trade-off, accepted for no goroutine per call on the
   hot path: a call on a context with both a deadline and a cancellation ends at the deadline, even if cancelled
   earlier, on a Redis that doesn't answer. The README and godocs say so (round 4).
4. "tiers 3" read "tier 3", and task 5.3's namespace notes its amendment in 5.6.

Noted, not acted on: a flush's UNLINK meeting MOVED during a cluster reshard, a rare overlap of two operator actions.

## Migration Plan

Release in tiers, one pull request each: `cache`; then `testing/cachetest` (requires published `cache`); then
`redis/rediscache` and `cache/cachetiered` (their tests require published `cachetest`), together or apart. The change
archives on the last tier's branch.

## What happened

- Shipped in three tiers as planned: `cache` 0.1.0 (#119); `testing/cachetest` 0.1.0 with `cache` 0.1.1 (#120);
  `redis/rediscache` 0.1.0 and `cache/cachetiered` 0.1.0 together with `cache` 0.1.2, archived on that branch. The
  tiers took 5, 2 and 4 review rounds; every fix is listed above.
- Deviations from the plan: `cache` requires `configvalidator` (constitution rule for mode-specific config); `Increment`
  takes only canonical decimal integers, enforced from `cache` 0.1.1, with the suite keeping only rows every published
  store met; rediscache keys moved from `<key_prefix>:cache:<key>` to `<key_prefix>/cache/<key>`, since redislock
  names may contain `:`; tiered writes drop the L1 copy rather than writing it, broadcast in the background, and guard
  copies with per-stripe generations; cachetiered gained `ErrOpenedAlone` and `Connector.Subscriber()`.
- Specs edited during review to match decisions: the write-failure counter, flush isolation, canonical integers,
  tiered broadcasts only when something may have changed, the lock-collision scenario.
- Open follow-ups: `Memo`, a database store, and a cluster flush that follows `MOVED` during a reshard are not done;
  the rate limiter is the next consumer.

## Rollup at archive

Durable rationale for a new `docs/cache.md`: why the API follows Laravel Go and where it differs (Decision 1), why
errors reach the caller (Decision 7), the layered hook (Decision 4), the flexible marker (Decision 5), prefix-scoped
flush and the key namespace (Decision 9), and the tiered store's consistency limit (Decision 10).
