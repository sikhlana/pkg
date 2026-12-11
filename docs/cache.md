# Cache

[cache/README.md](../cache/README.md) says how to read, write and read through values and how to write a store; [redis/rediscache/README.md](../redis/rediscache/README.md) and [cache/cachetiered/README.md](../cache/cachetiered/README.md) say how to configure the Redis and tiered stores, and [testing/cachetest/README.md](../testing/cachetest/README.md) how to prove a store and test code that caches. This page says why the module makes the promises it does. The full discussion is in the [add-cache](../openspec/changes/archive/2026-12-10-add-cache/design.md) change.

## Laravel Go's API, adapted

The API follows [Laravel Go's cache](https://laravel.com/go/docs/cache): typed reads, `Remember`, `Flexible`, `Put`, `Add`, counters, `Forget`, `Flush`, values as JSON, and a store contract that keeps bytes only. It's a proven shape, and the rate limiter after it builds on its counters. Where Laravel Go finds the app through the request context, here a `*cache.Cache` is injected and the typed calls are package functions taking it, since the repo has no global state and Go methods can't take type parameters. Locks stay in the lock module ([docs/lock.md](./lock.md)), concurrent misses of one key share one load in a process, and operations are counted by outcome rather than logged per key.

Values are JSON through `encoding/json`, whose decoding is lenient: a struct that changed shape between deploys reads half-filled rather than failing, so a cached type that changes incompatibly needs a schema version in its key.

## Store errors reach the caller

A store error is returned from every call, read-through included, and never read as a miss: a failing store shows in the caller's error handling and the metrics, not as a silent drop in hit rate. The one exception is a read-through whose loader succeeded but whose write failed: the caller holds a correct value, so it gets it, and the failed write is counted on `cache.write_failures`. There's no failover store; the tiered store's L1 keeps hot keys served while L2 is down, without hiding errors.

## Shared loads belong to the caller who started them

`Remember` and `Flexible` collapse concurrent misses of one key into one load, which runs on a context detached from each caller but carrying the values of the one who started it, and each caller waits under its own context. One caller giving up never fails the others, and the load is cancelled once nobody waits for it, so a hung loader doesn't hold the key forever. A panicking loader reaches every waiter as `ErrLoaderPanic` rather than killing the process from singleflight's goroutine.

## Flexible keeps freshness on the store's clock

A flexible value is stored for its lifetime with a marker key for its fresh window, both expiring on the store's clock, so replicas never compare wall clocks. Once the marker lapses, the read returns the stale value at once, and the one replica that claims the refresh, through an atomic add bounded by the value's remaining lifetime, reloads it in the background. A claim bounded by the remaining lifetime can't outlive the value it guards, and a failed refresh gives its claim up, so the next stale read tries again.

## A store is built cheaply and opened at start

Every registered store is built when the graph is, whether the mode selects it or not, so building one keeps its inputs and nothing more: it reads no file and dials nothing. The `Cache` calls the selected store's `Open` when the app starts, which builds its client and proves the store reachable, failing startup otherwise, and `Close` when it stops. Building and opening are two steps of one `Store`, not two types, so the module names one thing. `Open` may run again after `Close`, when the app starts again, and the memory store begins that run empty.

## Layers are opened by the core

A store may sit on another: a `Layered` store names the store beneath it, and the core opens that store first and opens the layer over it with `OpenOver`, then closes it after the layer. The tiered store needs no access to the registered stores, so no constructor depends on the group it registers into.

## rediscache: its own namespace, a flush that touches only it

Each value lives under `<key_prefix>/cache/<key>`. The `/` can't appear in a redislock name, which allows `:`, so a cache key and a lock lease never share a Redis key even when a service gives both the same prefix, and the flush's `SCAN <key_prefix>/cache/*` never reaches a lease. Flush deletes in batches on every primary, slow on a large keyspace but touching only this service's cache, where `FLUSHDB` would also free every lease and Cluster has only database 0. The cache's Redis is best one of its own, with `maxmemory-policy volatile-lru`, since redislock's Redis must never evict.

## cachetiered: a copy that never outlives its value

L1 copies an L2 hit for the shorter of its cap and the lifetime L2 reports as remaining, so a copy never outlives its value. Writes drop the local copy rather than writing it, so two writers in one process can't leave L1 disagreeing with L2, and every change broadcasts a drop to the other replicas in the background, so a hung broadcast never holds up a write. Broadcast is at most once, so a lost drop leaves a stale copy until L1's cap, 30 seconds by default: the price of reads that skip the network. A counter incremented per request costs a broadcast per increment, so a rate limiter is better pointed at the store beneath.
