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

## Instances are declared in code, and config is keyed by instance

Code relies on a cache by name, so the code declares the instances, with `cache.ProvideInstance`, and lists the stores they may use; nothing is built in, so the memory and discard stores are opted into with `cache.ProvideMemory()` and `cache.ProvideDiscard()` like any other. The operator's config is keyed by instance: `cache.<name>.store` picks the instance's store among those listed, resolved like a mode (unset, the only one; with several, required), beside sections keyed by store name, `cache.<name>.redis` or `cache.<name>.memory`. An instance may keep sections for stores it doesn't choose, so environments can differ by `store` alone, and only the chosen store checks its section. A declared instance with no entry resolves the same way with its store's defaults, so an app listing only the memory store needs no cache config.

Each section decodes straight into its store's typed `Config`, keeping configloader's unknown-key check and decode hooks, and reports problems under `cache.<name>.redis.<key>`. cache can't import the stores, which import it, so the struct naming the sections is the app's, `cache.Config[S]`, and `cache.ProvideConfig` hands each store its instances' sections in one pass at startup. Two shapes were turned down. Laravel's single `stores` map with a `driver` field per entry can't decode an entry into a typed `Config` until the driver is known, losing that check. One map per driver, `cache.redis.<name>`, had the operator declare the instances the code relies on, and left no per-instance choice of store, so moving an instance from memory to Redis between environments meant moving its section.

The default cache's instance is the developer's `Settings.Default`, resolved like a mode: with one instance declared it's that one, so a one-cache app sets nothing; with several it's required, so a forgotten setting fails startup rather than caching per process on a deployment with several replicas. Names follow the instance-name rule, lowercase letters, digits, `-` and `_`, and match exactly: code declares them, and configloader lowercases the map keys that reach them, so a name with a capital fails startup rather than matching loosely.

A tiered instance is declared in code with its store pinned, through `cachetiered.ProvideInstance`, because the instance beneath it and its L1 cap set how stale a read can be, which the code relies on. A pinned store serves only the instances pinned to it and isn't among a plain instance's choices, so listing cachetiered doesn't make every plain instance name its store. Logs and metrics label a cache `cache.instance`, since `store` names the backend.

## A store is built cheaply and opened at start

Every declared instance's store is built at startup, from its section, whether a cache uses it or not, so building one keeps its inputs and nothing more: it reads no file and dials nothing. An instance a cache uses is opened when the app starts, which checks its section, builds its client and proves the store reachable, failing startup otherwise, and closed when it stops. An instance no cache uses has its section checked only for checks across a store's instances, such as rediscache's comparison of key prefixes across every instance on the redis store, since a repeated prefix is wrong whichever instances a deploy happens to use ([redis/rediscache/README.md](../redis/rediscache/README.md)). Building and opening are two steps of one `Store`, not two types, so the module names one thing. `Open` may run again after `Close`, when the app starts again, and the memory store begins that run empty.

## One owner opens the instances

`Caches` owns the instances; a `Cache` only uses one. Its one lifecycle hook works out the instances in use, each cache's plus the instance beneath each layer, opens the plain ones, then each layer over its instance with `OpenOver`, then starts every cache. On stop it stops every cache, cancelling loads and refreshes and waiting for them, then closes the layers, then the plain instances. So an instance shared by several caches, directly or beneath a layer, opens once and closes once, in dependency order. Reference-counting `Open` and `Close` per instance, with a hook per cache, was the alternative: the order between a layer and the instance beneath would then depend on fx's hook order across caches. A standalone `Cache` from `New` keeps its own hook, opening and closing the store it was given through the same steps.

A layered instance names the instance beneath it, and the owner opens that one first and the layer over it, then closes it after the layer. The tiered store needs no access to the registered stores, so no constructor depends on the group it registers into.

## Named caches are asked for during construction

A consumer asks `Caches` for a cache by name in its own constructor, which depends on `*Caches`, so the owner's hook is appended first and the cache opens before the consumer's own hooks run, before an HTTP server binds its port, say. A new name asked for while the app runs fails with `ErrStarted`: a cache built then would never open and every call would fail with `ErrNotStarted`, a worse place to find out. Once the app has stopped, asking is allowed again, and the next start opens every cache handed out so far. `Module` resolves `Settings.Default` at startup without building its cache, so a wrong default fails even in an app that never injects the `*Cache`, and an unused default instance is never opened.

Sharing an instance has two caveats. A plain cache over an instance a layer also sits on bypasses the layer: its writes don't drop the layer's copies, so the same key read through both goes stale; read a key through one cache. And `Flush` on a shared instance removes every cache's keys in it.

## rediscache: its own namespace, a flush that touches only it

Each value lives under `<key_prefix>/cache/<key>`. The `/` can't appear in a redislock name, which allows `:`, so a cache key and a lock lease never share a Redis key even when a service gives both the same prefix, and the flush's `SCAN <key_prefix>/cache/*` never reaches a lease. Flush deletes in batches on every primary, slow on a large keyspace but touching only this service's cache, where `FLUSHDB` would also free every lease and Cluster has only database 0. The cache's Redis is best one of its own, with `maxmemory-policy volatile-lru`, since redislock's Redis must never evict.

## cachetiered: a copy that never outlives its value

L1 copies an L2 hit for the shorter of its cap and the lifetime L2 reports as remaining, so a copy never outlives its value. Writes drop the local copy rather than writing it, so two writers in one process can't leave L1 disagreeing with L2, and every change broadcasts a drop to the other replicas in the background, so a hung broadcast never holds up a write. Broadcast is at most once, so a lost drop leaves a stale copy until L1's cap, 30 seconds by default: the price of reads that skip the network. A counter incremented per request costs a broadcast per increment, so a rate limiter is better pointed at the store beneath.

A drop names the instance beneath the layer that changed, not the layer itself, and reaches every tiered instance over that instance on every replica. Two layers over one Redis with different L1 budgets then stay in step, while layers over another instance keep their copies. The sender never hears its own broadcast, so a change also drops the copies of its sibling layers in the same process directly. Naming the sending layer instead would have left those siblings stale until their cap, and forbidding two layers over one instance would have ruled out a sensible setup. A drop naming no instance, from a replica not yet upgraded during a rolling deploy, reaches every layer: extra drops only cost a reload from L2. Stores built by hand, without the module, share no relay, so they don't keep sibling layers in one process in step.
