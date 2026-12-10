# Proposal

## Why

Services running several replicas need "only one of us does this at a time": a scheduled job that must not overlap,
a migration step, a rebuild of a shared index. Each would otherwise hand-roll `SET NX PX` and a release script, and
get the compare-and-delete or the lost lease wrong. A scheduler module, the next item on the list taken from Laravel
Go, needs exactly this lease lock, so it comes first. It is a module of its own, not part of a cache: a lock error
refuses the work and reaches the caller as an error, distinct from "held", where a cache error degrades to a miss; a
cache flush or failover silently frees held locks; and an in-process lock is a lie across replicas.

## What Changes

- New module `lock`: a `Locker` that hands out named lease locks with random owner tokens, and acquires them at once
  (`TryAcquire`), within a wait (`Acquire`), or around a function (`Run`, which keeps the lease alive while the
  function runs and releases it when the function returns or panics), with `Refresh` and `Release`.
- Storage backends are pluggable the way queue and broadcast connectors are: any module registers one with
  `lock.ProvideConnector(name, constructor)`, and the operator's required `mode` selects one. The contract a backend
  implements is three atomic, owner-checked operations (acquire if free or expired, extend if held, delete if held)
  plus close; the core does names, owners, waiting, keep-alive, telemetry and logging.
- A connector named `local` is always registered: an in-process lock for single-process tools, tests and
  development. `mode` has no default, so it is never chosen by accident on a deployment with several replicas.
- New module `redis/redislock`: the `redis` connector, on `redisclient`, using single-key Lua scripts for
  owner-checked acquire, extend and delete, so it works on standalone, Sentinel and Cluster topologies.
- New module `testing/locktest`: a conformance suite any connector runs to prove the contract, which `local` and
  `redislock` run themselves, and a fake that lets app tests hold a name or fail the store.
- Fencing tokens are left out of this change; the design records how they would be added later without breaking
  connectors.

## Capabilities

### New Capabilities

- `lock`: named lease locks across processes, with pluggable, operator-selected storage connectors and the built-in
  `local` connector.
- `redislock`: the Redis storage connector for `lock`.
- `locktest`: the connector conformance suite and the fake consumers rely on in their tests.

### Modified Capabilities

None.

## Impact

- `lock` (new, 0.1.0): exposure shape is a mode-dispatching constructor; `Config.Mode` selects one registered
  connector. It has a `Module` (provides the `Locker` and registers `local`) and a `Config`; it has no runner, since
  it owns no long-running loop. Exported API is new.
- `redis/redislock` (new, 0.1.0): a connector registered by its `Module` as `redis`; it has a `Config` (key prefix
  and Redis client section), no runner. Requires `lock`, `redisclient` and `configvalidator`.
- `testing/locktest` (new, 0.1.0): consumer-facing doubles and the conformance suite; no `Module`, no `Config`, no
  runner. Requires `lock`, fx and testify.
- Root `README.md` Modules table and `go.work` gain the three modules. No existing module's API or internals change.
- Release order follows the dependency tiers, one pull request each: `lock`, then `locktest`, then `redislock`, since
  `redislock`'s tests require a published `locktest`.
