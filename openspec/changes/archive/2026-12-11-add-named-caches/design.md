# Design

## Context

`cache.Module` builds every store registered with `ProvideStore`, one per kind (`memory`, `discard`, `redis`,
`tiered`), each reading its one section from the graph, selects one by `cache.mode` (and the store beneath it when
it's `Layered`) and provides one `*Cache` from `New`, which opens and closes those stores in its own lifecycle hook.
Store ownership and cache behaviour are fused in `Cache`: `open`, `openStores` and `close` open, layer and close the
stores the cache was given, so two `Cache`s given one store would each open and close it. See proposal.md for why
operators need named instances.

## Goals / Non-Goals

**Goals:**

- The operator declares any number of instances per driver, each with its own section, and names the default.
- A consumer gets a cache over any instance by name, during graph construction.
- Each instance in use opens once and closes once, in dependency order, whichever caches share it.
- Config stays typed: every instance's section decodes through configloader into its driver's `Config`.

**Non-Goals:**

- Laravel's single `stores` map with a `driver` field per entry: its entries can't be decoded into a typed `Config`
  until the driver is known, losing configloader's unknown-key check and decode hooks.
- Asking for a cache after the app has started.
- Making `cachetest.Fake.Option` stand in for caches other than the default; a consumer's test config names the
  fake's instance.
- Named instances, or renaming `mode`, in lock, broadcast and queue.

## Decisions

### 1. One map per driver, keyed by instance name

Each driver's section is a `map[string]<driver>.Config`: `cache.memory`, `cache.redis`, `cache.tiered`. The app's
cache config holds them typed, so configloader decodes each entry with its hooks and reports unknown keys under
`redis.<name>.<key>`. `memory` and `discard` stay fixed names, always registered: `memory` with the default budget,
since configloader drops a map entry with no keys, so `memory: { local: {} }` would vanish and an all-default memory
instance couldn't be declared; `default: memory` keeps working for today's operators. A declared entry named `memory`
or `discard` fails with `ErrDuplicateStore`.

`cache.Config` becomes `Default string` (`default`, required) and `Memory map[string]MemoryConfig` (`validate:"-"`).
`Default` stays required with no fallback for the same reason `mode` was: a forgotten setting must fail rather than
cache per process on a deployment with several replicas. `Config.Validate` no longer checks memory sections; each
declared instance validates its own section when it opens, keyed `memory.<name>.max_bytes`. That check lives in an
unexported wrapper the memory registration builds, which keeps the instance's name, validates in `Open` and delegates
to `*Memory`. `Memory` itself is unchanged: `Memory.Open` still does nothing, and `NewMemory` callers (cachetiered's
L1, `cachetest.Fake`) keep treating a non-positive budget as the default.

Instance names come from map keys, which configloader lowercases and which can't hold a dot. Names are therefore
matched ignoring case everywhere (`default`, `under`, `Caches.Cache`, the duplicate check), so `default: Limiter`
finds the entry loaded as `limiter`. The character rule still applies to every name; a dotted name can only come from
`ProvideStore`. The README's Configuration table says so.

Alternative: Laravel's `stores` map with a `driver` field. Rejected, see Non-Goals.

### 2. `ProvideStores` registers one store per instance

`ProvideStores(constructor, anns...)` registers a constructor returning `[]NamedStore` into `StoreGroup`, flattened by
`,flatten` on that result tag only; the exported `StoreGroup` constant stays `group:"cache:store"`, which
`CachesParams.Stores` reads, since fx refuses `flatten` on a parameter. `rediscache.Module`, `cachetiered.Module` and
cache's own memory registration build one store per map entry with it. `ProvideStore(name, constructor)` stays for a
single fixed-name store, now a one-element `[]NamedStore`. Building a store still costs nothing: each keeps its section
and inputs, and does its work in `Open`.

A store module takes its map from the graph as a named type, `rediscache.Configs` and `cachetiered.Configs`
(`map[string]Config`), which the app provides from its config, as it provides `Config` today. `New` in both takes the
instance name in its `Params`, for the client name and the keys of its section's problems.

Alternative: one fx provide per instance. Impossible: instance names are in config, which fx sees only once the
graph runs.

### 3. `Caches` owns the instances; `Cache` only uses them

`NewCaches` takes the group, checks names (`ErrInvalidName`, `ErrDuplicateStore` across drivers) and registers one
lifecycle hook. `Caches.Cache(name)` builds and remembers a cache the first time a name is asked for, under a mutex,
resolving a layered instance's `Under` there (`ErrUnknownName`, `ErrLayeredUnder`).

On start the hook works out the instances in use (each cache's, plus the instance beneath each layered one), opens
the plain ones, then each layer over its instance with `OpenOver`, then marks every cache opened. On stop it stops
every cache (cancel loads and refreshes, drain), closes the layers, then the plain instances. An instance failing to
open closes, in reverse, everything opened before it, since fx doesn't call a hook's `OnStop` after its own `OnStart`
fails.

`Cache`'s state (opened flag, stop context, tracked work) splits from store ownership into unexported start and stop
steps `Caches` drives. `New` keeps its contract for a standalone cache: its own hook opens its store (and the one
beneath), starts the cache, and stops the cache before closing them, through the same helpers. `Params.Store` and
`Params.Under` lose the private selection tags, which no longer exist; the fields stay for a caller filling them by
hand.

Alternative: reference-count `Open` and `Close` in a wrapper per instance, keeping a hook per cache. Rejected: the
order between a layer and the instance beneath it would then depend on fx's hook order across caches, and the wrapper
would sit between `Layered.OpenOver` and the store it expects.

### 4. Caches are asked for during construction only

A consumer asks in its own constructor, which depends on `*Caches`, so `Caches`' hook is appended first and the cache
opens before, say, an HTTP server binds its port. While the app runs, from the hook's start until its stop, a new name
fails with `ErrStarted`: a cache built then would never open and every call would fail with `ErrNotStarted`, a worse
place to find out. A name already handed out still returns its cache. Once the app has stopped, asking is allowed
again, and the next start opens every cache handed out so far, as the store contract's reopen after close expects.

`Module` provides `*Caches` from `NewCaches` and the `*Cache` as `Caches.Cache(cfg.Default)`, and keeps an invoke
that checks `default` at startup through an unexported lookup that resolves the name, and a layer's `Under`, without
registering a cache. An unknown default then fails startup even in an app that never injects the `*Cache`, as `mode`
did, and an unused default instance is never opened, as unselected stores weren't.

### 5. Errors

- `ErrUnknownName`: a name, empty included, that matches no instance, from `default`, a layer's `Under` or
  `Caches.Cache`. Carries the name and the declared names, sorted.
- `ErrUnknownMode` is removed: no setting is a mode any more.
- `ErrStarted`: `Caches.Cache` for a new name after start.
- `ErrDuplicateStore`, `ErrInvalidName` and `ErrLayeredUnder` keep their meaning, now about instances.
- `rediscache.ErrDuplicateKeyPrefix`: two redis instances with one non-empty prefix, checked by the module's
  constructor over the whole map, used instances or not, at startup, naming both. It's the one check made on an unused
  instance's section, deliberately: a repeated prefix is wrong whichever instances a deploy happens to use, and
  checking only opened ones would let a later consumer turn it into a surprise. An empty prefix is skipped there and
  reported as required when its instance opens. Comparing servers instead (single, Sentinel, cluster addresses) would be
  fiddly and miss DNS aliases; a distinct prefix per instance costs the operator nothing.

### 6. Tiered drops name the instance beneath

The drop message, JSON on the `cachetiered` topic, gains an optional `under` field: the name of the instance beneath the
tiered instance that changed it. On a receiving replica the module's one subscriber hands the drop to every open tiered
instance over that instance. Locally, a change through one tiered instance also drops the copies of its sibling layers
over the same instance, since `SkipSelf` means the sender never hears its own drop. Two layers over one instance
(different L1 budgets over one Redis) then stay in step, while layers over other instances keep their copies. A drop
without the field, from a replica not yet upgraded during a rolling deploy, reaches every open tiered instance; extra
drops only cost a reload from L2. The drop carries the resolved instance name, the map key as loaded, and receivers
compare it ignoring case like every other name. A `Store` built by hand, without the module, applies through
`Store.Subscriber` the drops naming its own `under`, and those naming none.

Alternatives: name the sending tiered instance, which leaves sibling layers over the same instance stale until their
cap; or forbid two layers over one instance, which rules out a sensible setup.

### 7. `cache.store` on counts and logs

Each cache from `Caches` adds `cache.store=<instance>` to `cache.operations`, `cache.write_failures` and its warn
logs. Instances number a handful, so cardinality stays flat. A cache from `New` has no name and adds nothing.

### 8. Redis client names

Each redis instance builds its client with `redisclient.WithName("cache." + name)`, so the client's logs, spans and
pool metrics tell instances apart.

## Risks / Trade-offs

- [Operator config breaks for cache, rediscache and cachetiered at once] → One coordinated set of releases, called
  out in each README and in the PR bodies; the startup errors name the new keys (`default`, `redis.<name>.key_prefix`).
- [A plain cache over an instance a layer also sits on bypasses the layer: its writes don't drop the layer's copies,
  so the same keys read through both go stale] → Documented in `docs/cache.md`: read a key through one cache.
  httpratelimit's counter keys never overlap the app's.
- [`Flush` on a shared instance removes every cache's keys in it] → Documented beside the caveat above.
- [Removing `ErrUnknownMode` breaks code matching it] → Pre-1.0 minor bumps with `!`; in-repo, only cachetiered's
  tests match it, updated in tier 3.

## Migration Plan

Three tiers, one PR each, in dependency order:

1. `cache` 0.3.0: instances, `default`, `Caches`, `ProvideStores`, the errors, the attribute, README and
   `docs/cache.md`.
2. `testing/cachetest` 0.3.0, once cache 0.3.0 is published: `Fake.Option` decorates `Default`.
3. `redis/rediscache` 0.3.0 and `cache/cachetiered` 0.3.0, once cachetest 0.3.0 is published: per-instance modules,
   the prefix check, tiered drops naming the instance beneath.

Between merges the workspace sweep fails in the modules of later tiers; their `GOWORK=off` runs against published
versions stay green. The change archives on tier 3's branch. Operators update their config with the release that
moves them to cache 0.3.0. Rollback is reverting the PRs and the config together.

## Rationale to roll up

At archive, fold Decision 1 (one typed map per driver, not Laravel's `stores` map), Decision 3 (one owner opens shared
instances in order), Decision 4 (named caches only during construction), Decision 6 and the two shared-instance
caveats into `docs/cache.md`.

## Deviations and review fixes

Tier 1 (`cache`):

- Deviation from Decision 3: `Params` is now a plain struct filled by hand, no longer embedding `fx.In`. With the
  selection tags gone, `Store` and `Under` are untagged fields of one type, so `fx.Provide(cache.New)` would fill
  `Under` with `Store` or report a missing dependency; nothing provides `New` through fx any more.
- `Config.Validate` is removed, an exported removal the tasks didn't name: it had nothing left to check, since each
  memory instance checks its own section when it opens.
- Review round 1:
  1. `Caches` no longer holds its mutex across a store's `Open` or `Close` or a cache's drain: it marks itself running
     and snapshots the caches and instances in use under the lock, then opens, stops and closes outside it. A loader
     calling `Caches.Cache` while the app stopped used to hold shutdown to its deadline.
  2. `Caches.Cache` looks a name up before checking it's running, so a misspelled name fails with `ErrUnknownName`
     and the declared names whenever it's asked; `ErrStarted` is only for a declared name not yet handed out.
  3. `Params` drops `fx.In`, as above.
  4. The default cache's constructor and its startup check take an unexported `defaultParams` embedding `fx.In`.
  5. A memory instance's failed budget check names the instance once:
     `opening cache store limiter: memory.limiter.max_bytes: fails gte=0`.
  6. The test that `ProvideStore` and `ProvideStores` both reach the group runs `cache.Module` and resolves every name
     through `Caches.Cache`, rather than reading the group through `fx.Annotate`.
  7. Comment lines over 120 characters rewrapped.
- Review round 2:
  1. `Caches`' stop cancels every cache's loads and refreshes before waiting for any, through a `Cache.cancel` step
     split out of `halt`, so one cache whose loader ignores cancellation no longer leaves the others' work running
     uncancelled until the deadline and their instances closing under it.
  2. The migration from `mode` says plainly that the built-in `memory` instance's budget is fixed at
     `DefaultMaxBytes`, and that a configured `memory.max_bytes`, which fails to decode once `memory` is a map, moves to
     `memory.<name>.max_bytes` with `default: <name>`: in the README's Configuration, `docs/cache.md` and the spec
     delta's migration text.
  3. `ErrUnknownName`'s godoc and README row say the declared names are listed for errors from `Caches` and `Module`;
     a standalone cache from `New` given a `Layered` store without `Under` reports the name beneath only.

Tier 2 (`testing/cachetest`):

- Review round 1, docs only:
  1. The README's "With fx" no longer suggests a test's config can name the fake's instance for a named cache, which
     can't work (apps pass fixed names to `Caches.Cache`, and a memory instance named `cachetest` fails with
     `ErrDuplicateStore`). It says named caches keep their real instance, and shows faking one by leaving its name out
     of the config and registering another `Fake` under it with `cache.ProvideStore`.
  2. `Fake.Option`'s godoc, the `Fake` godoc and the README row say only the default `*Cache` moves onto the fake: the
     instance `Default` named stays reachable by its own name, as do layers over it. The test is renamed
     `TestFakeBacksTheDefaultCacheOnly`.
  3. The README's Configuration says the fake backs the default cache, in place of the instance `Default` names.

Tier 3 (`redis/rediscache`, `cache/cachetiered`):

- Deviation from Decision 2: `rediscache.Params` and `cachetiered.Params` are plain structs filled by hand, no longer
  embedding `fx.In`, as tier 1 did for `cache.Params`. With the instance name an untagged `string` field, `fx.Provide`
  of either `New` would ask the graph for a string; each `Module` now builds its stores from an unexported params
  struct embedding `fx.In`.
- `cachetiered.New`'s name, which Decision 2 gives it without a use, labels its failed-drop warn log `cache.store`, as
  Decision 7 does for cache's own warn logs.
- Decision 6 says a drop carries the resolved instance name, the map key as loaded. It carries the tiered instance's
  `under` as written; every receiver compares it ignoring case, as every other name is matched, so the two are the
  same to a receiver.
- `rediscache.ErrDuplicateKeyPrefix` compares prefixes exactly, since Redis keys are case-sensitive: `Orders` and
  `orders` don't collide.
- Review round 1:
  1. `Store.Subscriber`'s godoc and the README's hand-built usage and row say stores built by hand don't keep
     in-process sibling layers in step, and to list the Module for that. No code change: no realistic caller builds
     two over one instance by hand.
  2. `rediscache.New` and `cachetiered.New` fail with `cache.ErrInvalidName` for an empty or invalid name, so code
     built by hand on 0.2.0 fails rather than naming its client `cache.` and keying problems `redis..`.
     `rediscache.New` now returns an error too; the READMEs' `Params.Name` rows say the name is required, and their
     standalone usage handles the error.
  3. `cache.tiered.drop_failures` carries `cache.store`, the tiered instance's name, so failures from several
     instances count apart (Decision 7).
  4. cache's README and `docs/cache.md` state the one check made on an unused instance's section, rediscache's
     comparison of key prefixes, pointing at its README.

## Outcome

Shipped in three pull requests: #129 (cache 0.3.0), #130 (testing/cachetest 0.3.0), and the tier 3 pull request
(redis/rediscache 0.3.0, cache/cachetiered 0.3.0) carrying this archive. Decisions 1, 3, 4 and 6 and the two
shared-instance caveats are rolled into `docs/cache.md`. The cache spec's Purpose was edited by hand at archive to
describe instances rather than a selected store. Follow-up: httpratelimit, whose operator config names the instance its
counters use.
