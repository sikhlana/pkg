# Proposal

## Why

Services keep recomputing slow or rate-limited work (a report, a count over a big table, a call to an external API)
that doesn't change on every request, and each would otherwise hand-roll a cache over Redis or a map. A shared cache
module is the next item on the list taken from Laravel Go, and the rate limiter after it builds on its counters. It
follows Laravel Go's cache API, adapted to this repo's rules, so the shape is familiar and already proven.

## What Changes

- New module `cache`: a `Cache` that keeps values by key for a lifetime, encoded as JSON, with Laravel Go's API.
  Typed reads and read-through are package functions over an injected `*cache.Cache` (`Get`, `Many`, `Pull`,
  `Remember`, `Flexible`); untyped calls are its methods (`Has`, `Put`, `PutMany`, `Add`, `Touch`, `Increment`,
  `IncrementOrAdd`, `Forget`, `Flush`). `Remember` and `Flexible` collapse concurrent loads of one key within a process;
  `Flexible` serves a stale value while one background refresh replaces it.
- Stores are pluggable the way lock connectors are: a module registers one with `cache.ProvideConnector`, and the
  operator's required `mode` selects one. A store keeps bytes by key with six operations (get with the remaining
  lifetime, put, compare-and-swap, increment, forget, flush); the core does key checks, encoding, lifetimes, typed
  reads, read-through and telemetry. A connector may layer over another registered store, which the core opens
  beneath it.
- Two stores are always registered: `memory`, an in-process store bounded by a byte budget, and `discard`, where every
  read misses. A store's error reaches the caller; there is no failover store.
- New module `redis/rediscache`: the `redis` store on `redisclient`, with keys under a required prefix, atomic
  compare-and-swap and increment, and a flush that deletes only the prefix's keys, on every topology.
- New module `cache/cachetiered`: the `tiered` store, a bounded in-process copy in front of any other registered store,
  kept in step across a service's replicas by broadcast messages that drop stale copies.
- New module `testing/cachetest`: a conformance suite any store runs to prove the contract, and a fake that lets app
  tests make the store fail.
- Atomic locks, which Laravel Go's cache also carries, stay in the `lock` module; per-request memoisation (`Memo`) is
  left out of this change.

## Capabilities

### New Capabilities

- `cache`: keeping values by key for a lifetime, with typed reads, read-through, stale-while-revalidate and counters,
  on an operator-selected store, with the built-in `memory` and `discard` stores.
- `rediscache`: the Redis store for `cache`.
- `cachetiered`: the tiered store for `cache`, an in-process copy in front of another store, kept in step by broadcast.
- `cachetest`: the store conformance suite and the fake consumers rely on in their tests.

### Modified Capabilities

None.

## Impact

- `cache` (new, 0.1.0): exposure shape is a mode-dispatching constructor; `Config.Mode` selects one registered store
  connector. It has a `Module` (provides the `Cache`, registers `memory` and `discard`) and a `Config` (mode and the
  memory store's byte budget); no runner. Its `memory` and `discard` stores are exported. Requires fx, otter,
  `golang.org/x/sync` and OpenTelemetry's trace and metric APIs; values are JSON through `encoding/json`.
- `redis/rediscache` (new, 0.1.0): a connector registered by its `Module` as `redis`; a `Config` (key prefix and Redis
  client section); no runner. Requires `cache`, `redisclient` and `configvalidator`.
- `cache/cachetiered` (new, 0.1.0): a layered connector registered by its `Module` as `tiered`; a `Config` (the L2
  store's mode, L1 byte budget and lifetime cap); no runner of its own, but listing it needs broadcast's `Module` and
  runner. Requires `cache` and `broadcast`.
- `testing/cachetest` (new, 0.1.0): consumer-facing doubles and the conformance suite; no `Module`, no `Config`, no
  runner. Requires `cache`, fx and testify.
- Root `README.md` Modules table and `go.work` gain the four modules. No existing module's API or internals change.
- Release order follows the dependency tiers, one pull request each: `cache`, then `cachetest`, then `rediscache` and
  `cachetiered`, whose tests require a published `cachetest`.
