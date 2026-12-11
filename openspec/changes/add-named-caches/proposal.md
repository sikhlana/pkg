# Proposal

## Why

An app gets one `*cache.Cache`, and each kind of store exists at most once: `cache.redis` is one Redis, `cache.mode`
picks one kind. An operator can't give a rate limiter its counters on one Redis while the app caches on another, nor
run two memory caches with different budgets. The next module on the backlog, httpratelimit, lets the operator name
the cache its counters live in, the way Laravel's `cache.limiter` names a store from `cache.stores`.

## What Changes

- **BREAKING** operator config: each store driver's section becomes a map of named instances,
  `cache.<driver>.<name>`, and `cache.mode` becomes `cache.default`, naming the instance the app's default cache uses:

  ```yaml
  cache:
    default: app
    tiered:
      app: { under: shared }
    redis:
      shared:  { key_prefix: orders, client: { addr: redis-a:6379 } }
      limiter: { key_prefix: orders-limits, client: { addr: redis-b:6379 } }
  ```

  `memory` (default budget) and `discard` stay built-in names, so `default: memory` keeps working; further memory
  instances are declared as `cache.memory.<name>.max_bytes`. Instance names are unique across drivers and matched
  ignoring case, since the config loader lowercases them. lock, broadcast and queue keep `mode`.
- `cache` gains `Caches`, provided by `Module`: `Caches.Cache(name)` returns the `*Cache` over the instance of that
  name, the same one for every call with the name. The `*Cache` `Module` provides is the one for `default`.
- A cache asked for opens with the app and closes when it stops; an instance no cache asks for is never opened and its
  section is checked only for rediscache's prefix comparison. An instance shared by several caches, directly or beneath
  a tiered layer, opens once, before any layer over it, and closes once, after them.
- **BREAKING** `ErrUnknownMode` goes. A name that matches no instance, from `default`, a tiered `under`, or
  `Caches.Cache`, fails with a new `ErrUnknownName`, carrying the name and the declared names. `Caches.Cache` for a new
  name after the app started fails with a new `ErrStarted`.
- **BREAKING** `cache.Config.Mode` becomes `Config.Default`, and `Config.Memory` a map of `MemoryConfig` by name. A
  store module registers one store per instance through a new `ProvideStores`; `ProvideStore` keeps registering one
  fixed-name store. The group's members become an exported `NamedStore`.
- A cache from `Caches` labels its `cache.operations` and `cache.write_failures` counts, and its warn logs, with
  `cache.store`, its instance name.
- `redis/rediscache`: one store per `cache.redis` entry, each with its own client, named `cache.<name>`. Two entries
  sharing a `key_prefix` fail startup with a new `ErrDuplicateKeyPrefix`, since their keys and flushes would collide.
- `cache/cachetiered`: one store per `cache.tiered` entry, its `under` naming an instance. A drop names the instance
  beneath the layer that changed and reaches every tiered instance over it, on every replica; a drop naming none, from
  a replica not yet upgraded, reaches every instance.
- `testing/cachetest`: `Fake.Option` decorates `default` instead of `mode`.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `cache`: stores are declared as named instances and the default is named by `default`; caches are handed out by
  instance name, each instance opened and closed once however many caches share it; counts carry the instance's name.
- `rediscache`: one store per declared instance; prefixes unique across instances; the client is named per instance.
- `cachetiered`: one store per declared instance; `under` names an instance; drops reach every layer over the changed
  instance.
- `cachetest`: the fake replaces the store `default` names.

## Impact

- `cache`: exported API changes (`Caches`, `NewCaches`, `CachesParams`, `NamedStore`, `ProvideStores`,
  `ErrUnknownName` and `ErrStarted` added; `ErrUnknownMode` removed; `Config.Mode` renamed to `Default`;
  `Config.Memory` a map); operator config breaks; minor bump to 0.3.0 before 1.0. README and `docs/cache.md` updated.
- `testing/cachetest`: exported API unchanged; `Fake.Option` follows the renamed field; requires cache 0.3.0, so it
  releases after cache (minor bump).
- `redis/rediscache`: exported API changes (the Module takes a map of `Config` by name, `New` takes the instance
  name, `ErrDuplicateKeyPrefix` added); operator config breaks; releases after cachetest, whose suite its tests run
  (minor bump).
- `cache/cachetiered`: exported API changes (the Module takes a map of `Config` by name, `New` takes the instance name);
  the drop message gains the name of the instance beneath, compatibly; operator config breaks; releases with rediscache
  (minor bump).
- Root README rows for cache, rediscache and cachetiered, where they mention selecting a store by mode.
