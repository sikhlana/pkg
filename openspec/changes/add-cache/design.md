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
    CompareAndSwap(ctx, key, old, value []byte, ttl) (bool, error) // old nil: only if missing; value nil: delete
    Increment(ctx, key, by int64) (int64, bool, error)             // false when missing; keeps the TTL
    Forget(ctx, key) error
    Flush(ctx) error                                               // only this store's keys
    Close(ctx) error
}
```

- `Get` returns the remaining lifetime, so a layer copying the value (Decision 9) never keeps it longer than the
  store would.
- The core never passes a lifetime of zero or less: it turns such a write into `Forget`.
- `Increment` fails with `ErrNotInteger` when the value isn't a decimal integer and `ErrOverflow` when the result
  wouldn't fit an `int64`, changing nothing.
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
  stale window (`ttl - fresh`). Only the replica that wins starts the refresh, deduplicated in-process by the same
  singleflight.
- Both expiries run on the store's own clock, so replicas never compare wall clocks.
- The refresh runs on a context detached from the request (`context.WithoutCancel`), bounded by the stale window,
  tracked by the `Cache`.
- A failed refresh is logged once as a warning, and the stale value kept.

### 6. Read-through loads are shared bytes on a detached context

`Remember` and `Flexible` key their singleflight by cache key and share the encoded bytes, so callers asking for
different types each decode for themselves. The load runs through `DoChan` on a context detached from any one caller
(`context.WithoutCancel`), and each caller waits under its own context. One caller's cancellation never fails the
others, and a caller that gives up returns its context's error while the load goes on for the rest. The flight counts
its waiters and cancels the load's context when the last one leaves, so a hung loader nobody waits for doesn't hold
the key's flight for good. A Flexible background refresh holds a waiter of its own until it ends or its stale window
passes, so callers leaving never cancel it; only its own bound does. Loads and refreshes are tracked by the `Cache`.
`OnStop` cancels them and waits for them, then closes the selected store, and then the store beneath it when the
selected one is layered.

### 7. Store errors reach the caller

Every store error is returned, `Remember` and `Flexible` included; nothing turns an error into a miss. A failing store
is visible in the caller's error handling and in the error metric. One exception, Saif's call: when a read-through's
loader succeeds but storing its result fails, the caller gets the loaded value with a nil error. The failed write is
counted (`outcome` `error`) and logged as a warning once per run, since the caller holds a correct value and only the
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
`<key_prefix>:cache:<key>`. The fixed `cache` segment keeps cache keys apart from redislock's `<key_prefix>:<name>`
even when a service gives both the same prefix, which it naturally would.

- `Get` is one Lua script returning the value and its `PTTL`, so the pair is consistent. A key with no expiry
  (written outside the cache) reports the largest lifetime, so a layer copies it for its own cap.
- `Put` is `SET PX`, and `Forget` is `UNLINK`.
- `CompareAndSwap` and `Increment` are single-key Lua scripts. Increment runs only when the key exists and keeps its
  TTL, and its errors map to `ErrNotInteger` and `ErrOverflow`.
- `GetMany` pipelines the `Get` script per key (`EVALSHA`), so it returns lifetimes too, and `PutMany` pipelines
  `SET PX`; go-redis splits pipelines by slot on a cluster.
- `Flush` runs `SCAN MATCH <key_prefix>:cache:*` on every primary (`ForEachMaster` on a cluster) and `UNLINK`s in
  batches. That's slow on a big keyspace, but flush is rare and operator-driven. It touches only this service's cache
  keys, where `FLUSHDB` would also free every lease sharing the Redis, and Cluster has only database 0.
- Calls return when their context ends, as redislock's do.
- Open pings Redis within the start context.

### 10. cachetiered: L1 memory over the layer beneath, broadcast drops

The `tiered` connector is `Layered`. `Config{Under string, MaxBytes, MaxTTL}` (`DefaultMaxTTL` 30s); the broadcast
topic is the constant `cachetiered`, since broadcast's connectors already scope channels per service. L1 is a
`cache.Memory`, so the module needs no otter setup of its own.

- **Reads** check L1, then L2. An L2 hit is copied into L1 for the shorter of `MaxTTL` and the lifetime L2 reports as
  remaining, so a copy never outlives its value; that holds for Flexible's markers too.
- **Writes and removals:** `Put`, `PutMany` and `Forget` go to L2, then L1, then broadcast `{key}`. `CompareAndSwap`
  and `Increment` run on L2, drop the L1 copy and broadcast `{key}`. `Flush` flushes L2, clears L1 and broadcasts
  `{all}`.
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
random keys, expiry by polling, each call bounded, and the flush case on a connector opened for it alone, as
locktest's suite does. It covers the cases in its spec, including the remaining lifetime `Get` reports, delete by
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

## Migration Plan

Release in tiers, one pull request each: `cache`; then `testing/cachetest` (requires published `cache`); then
`redis/rediscache` and `cache/cachetiered` (their tests require published `cachetest`), together or apart. The change
archives on the last tier's branch.

## Rollup at archive

Durable rationale for a new `docs/cache.md`: why the API follows Laravel Go and where it differs (Decision 1), why
errors reach the caller (Decision 7), the layered hook (Decision 4), the flexible marker (Decision 5), prefix-scoped
flush and the key namespace (Decision 9), and the tiered store's consistency limit (Decision 10).
