# Lock

[lock/README.md](../lock/README.md) says how to take, run under and release a lock and how to write a store; [redis/redislock/README.md](../redis/redislock/README.md) says how to configure the Redis store, and [testing/locktest/README.md](../testing/locktest/README.md) how to prove a store and test code that locks. This page says why the module makes the promises it does. The full discussion is in the [add-lock](../openspec/changes/archive/2026-12-10-add-lock/design.md) change.

## A module of its own, not a cache feature

A cache and a lock want opposite things from a failure. A cache error degrades: treat it as a miss and call the loader. A lock error refuses the work and reaches the caller as an error, never confused with "held". A flush, an eviction or a failover is harmless to a cache and silently frees every held lock, and a per-process store is a fine cache but a broken lock across replicas. One store interface carrying both, as some frameworks have, forces both onto the weaker guarantees, so lock has its own stores, which the operator picks among as cache's are.

## A store is built cheaply and opened at start

The app lists the stores the operator may pick, and each registers a factory. Only the picked one's runs, and only in a command that uses the `Locker`, so a store nobody picked reads no file, checks no config and dials nothing, and a command that takes no lock starts while the store is down or its section is incomplete. What every command does check, as it's built, is that the choice names a listed store and that every section the app names belongs to one: both are mistakes wherever the command runs.

Building a store checks its section and keeps its inputs, and nothing more. The `Locker` calls the store's `Open` when the app starts, which builds its client and proves the store reachable, failing startup otherwise, and `Close` when it stops. Building and opening are two steps of one `Store`, not two types, so the module names one thing. `Open` may run again after `Close`, when the app starts again.

## A refresh never takes a lease back

A refresh only extends a lease its owner still holds; it never re-takes one that expired, even if nobody else claimed it. So false always means the lease is gone and the holder must stop, a store's refresh stays a compare-and-extend rather than a second acquire, and the behaviour won't need to change if fencing arrives.

## Run keeps the lease alive and says when it's lost

Work that outlives its TTL would otherwise lose exclusivity without anyone noticing, so Run and AcquireRun refresh the lease every third of its TTL while the function runs. A refresh that fails is retried; a refresh that's refused means the lease is lost, and the function's context is cancelled with cause ErrLeaseLost.

The core's view of the lease is measured from when the last successful acquire or refresh was sent, never from its reply, so it's never later than the store's. Once that expiry, less one keep-alive interval, passes without a successful refresh, the core cancels the function from its own timer, before the store can free the name, independently of any refresh still in flight. The function decides how to stop: the core can't stop it, only tell it. "Choose a TTL longer than the work" was the alternative, and was rejected because its failure is silent.

## Every store call is bounded, and an unknown outcome is released

A store client may not interrupt a blocked call unless its context ends: go-redis on a single node with no socket timeout waits as long as Redis stays silent. So the keep-alive's refreshes and every release run on contexts that end. A refresh gets half the time between when it's due and when the lease counts as lost, not all of it: after a failover or a dropped NAT entry one pooled connection can be dead while the store is healthy, and a refresh that waited on it to the end would leave no time for a second one on another connection. A refresh given up on can still land later, which does no harm, since a store extends a lease only for the owner that holds it. redislock returns as soon as its context does, cancelled or past its deadline, even while its command is still in flight. When an acquire's outcome is unknown, the core releases the name straight away. An acquire abandoned on a cancelled context can still land after that release, leaving the name held until its TTL ends with no handle believing it holds it; a late release from the abandoned call was tried and dropped, because owner tokens belong to the handle, and it could delete a lease the same handle had since taken back. A name stuck until its TTL is the price of never having two holders.

A hung store isn't taken for a busy name: redislock's acquire at its deadline fails with ErrNoAnswer, which never matches the deadline, so the core reports it beside ErrNotAcquired rather than as a plain timeout.

## Fencing is left out, with an additive path

A lease can't stop a holder paused past its TTL, by a long GC pause or a stopped VM, from writing afterwards; only a fencing token the protected resource checks can. The first version leaves it out. If it's needed, an optional FencingStore interface with AcquireFenced, detected by the core, and a Lock.AcquireFenced that fails on a store without it, add it without breaking a store or a caller. Its cost is a per-name counter that must outlive leases, and two API paths.

## memory: an unbounded otter cache, nothing in the background

The memory store keeps leases in an otter cache rather than a hand-rolled map, since a concurrent map with per-entry expiry is a solved problem, and the cache module will build on the same library. Each acquire, refresh and release is one Compute on the name's key, so the check and the write are atomic per name. The cache is never bounded: a size bound evicts, and an evicted lease is a freed lock, two holders at once.

otter's documented clock is the wall clock, so `Memory` hands it a monotonic one of its own: a clock step can't end or extend every lease at once. The clock gives no ticks and otter's maintenance runs on the caller, so a `Memory` runs nothing in the background, and a consumer's leak checks and synctest bubbles see no goroutine of its. Expired names are cleared by later acquires instead, up to about a second after their TTL as otter's timer wheel turns. Close stays a no-op, so a `Memory` reopened by another app keeps its leases and goes on clearing expired ones ([use-otter-local-lock](../openspec/changes/archive/2026-12-10-use-otter-local-lock/design.md)).

## redislock: one key per call

Every Redis call is one Lua script touching one key, the prefix, a colon and the lock name, so Redis Cluster routes it to the node owning the key and the check and the write happen atomically there. The prefix is limited to plain characters so no prefix and name can make another service's key. Expiry is Redis's own key expiry, with the TTL rounded up to whole milliseconds, so no process's clock decides who holds a name. Redis must run with `maxmemory-policy noeviction`: an evicted key is a freed lock.

## locktest: one conformance suite for every store

Unlike broadcast, lock ships a conformance suite, because its contract is small and checkable from outside: a list of cases a store must pass, run against lock's memory store, the fake and redislock on standalone and Cluster. It uses fresh random names per case, so it can share a store, waits out expiry by polling the store and leaves room for latency, so slow stores pass, and bounds every call, so a broken store fails a named case instead of hanging the run.
