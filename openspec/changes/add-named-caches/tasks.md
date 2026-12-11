# Tasks

Three tiers, one pull request each (design Migration Plan): `cache`; then `testing/cachetest` once cache 0.3.0 is
published; then `redis/rediscache` and `cache/cachetiered` once cachetest 0.3.0 is published.

## 1. cache: instances and Caches

- [x] 1.1 `config.go`: `Config.Mode` becomes `Default` (`default`, required) and `Memory` a `map[string]MemoryConfig`
  (`validate:"-"`); `Config.Validate` stops checking memory sections (design Decision 1). Update `config_test.go`.
  Done when its tests run and pass.
- [x] 1.2 `store.go`, `errors.go`: export `NamedStore`; add `ProvideStores` registering a constructor's
  `[]NamedStore` into `StoreGroup` with `,flatten` on its result tag only, and make `ProvideStore` register a
  one-element slice (Decision 2); add
  `ErrUnknownName` and `ErrStarted`, remove `ErrUnknownMode` (Decision 5). Test that `ProvideStores` and
  `ProvideStore` members both reach the group. Done when the tests run and pass.
- [x] 1.3 `memory.go`, `module.go`: keep `memory` (default budget) and `discard` as fixed registrations, and register
  one memory instance per `Config.Memory` entry through `ProvideStores`, each wrapped in an unexported store that keeps
  its name, checks its budget in `Open` and reports a negative one under `memory.<name>.max_bytes`, leaving `Memory`
  unchanged (Decision 1). Test the modified "The memory store keeps values within a byte budget" and "The discard store
  keeps nothing" requirements, two declared memory instances with different budgets, an unused instance with a negative
  budget failing nothing, and a declared entry named `memory` failing with `ErrDuplicateStore`. Done when they run and
  pass.
- [x] 1.4 `cache.go`: split `Cache`'s opened state, stop context and tracked work from store ownership into unexported
  start and stop steps; keep `New`'s hook opening its store (and the one beneath), starting the cache, and stopping it
  before closing them; drop the selection tags from `Params.Store` and `Params.Under` (Decision 3). Done when the
  existing `cache` tests pass apart from the config and error renames.
- [x] 1.5 `caches.go`: `Caches`, `CachesParams` (Lifecycle, `Stores []NamedStore` from `StoreGroup`, optional Logger,
  TracerProvider and MeterProvider) and `NewCaches`, checking names across drivers and registering one hook that opens
  the instances in use once, plain before layered, starts every cache, and on stop stops every cache before closing
  layers then plain instances, closing in reverse what opened when one fails (Decisions 3 and 4). `Caches.Cache`
  builds and remembers a cache under a mutex, failing with `ErrUnknownName`, `ErrLayeredUnder` and, for a new name
  after start, `ErrStarted`. Test "Stores are declared as named instances", "Caches are handed out by instance name",
  "A named cache opens and closes with the app", "A shared instance opens and closes once" and "A layer sits on a
  declared instance" with gomock stores recording open and close order, under the race detector, plus names matching
  ignoring case and asking again after a stop, then restarting (Decision 4). Done when they run
  and pass.
- [x] 1.6 `module.go`: provide `*Caches` from `NewCaches` and the `*Cache` as `Caches.Cache(cfg.Default)`, with an
  invoke checking `default` through an unexported lookup that registers no cache (Decision 4). Test "The default names
  the app's default cache" under `fxtest.New`, including an unused default never opened, that an app injecting only
  `*Cache` behaves as before, and that a consumer constructor asking for another name gets a cache opened before a later
  hook runs. Done when they run and pass.
- [x] 1.7 `instrument.go`: a cache from `Caches` adds `cache.store` to `cache.operations`, `cache.write_failures` and
  its warn logs; a cache from `New` adds nothing (Decision 7). Test "Counts and logs carry the instance's name" with an
  in-memory reader and a recording logger. Done when it runs and passes.
- [x] 1.8 `make -C cache generate` if a mocked interface changed (`Store` and `Layered` shouldn't). Done when
  `git status` shows no unexpected mock changes.
- [x] 1.9 `cache/README.md`: the Configuration table and YAML for `default`, the built-in `memory` and `discard`,
  `memory.<name>`, and names loading lowercased without dots, Exported Members rows
  for every added, renamed and removed symbol, a "Named caches" usage section with a consumer constructor asking for a
  cache, `Module` and "Writing a store" updated for instances, `ProvideStores` and `ErrUnknownName`, and the
  instrumentation paragraph naming `cache.store`. `docs/cache.md`: instances and named caches with Decisions 1, 3 and
  4 and the shared-instance caveats. The root README's cache row where it says the store is selected by name. Done
  when every exported symbol has a row and the tables have even columns.
- [x] 1.10 Bump `cache/VERSION` from 0.2.0 to 0.3.0 (minor: breaking changes before 1.0).
- [x] 1.11 Verification on `cache`: `make -C cache fix`, `make -C cache lint`, `make -C cache test` (race),
  `make -C cache vulncheck`. Done when all four pass.
- [x] 1.12 `make sweep` across every module. It fails only in cachetest, rediscache and cachetiered until their tiers;
  any other failure is fixed and both verification steps repeated. Done when those are the only failures.

- [x] 1.13 Review round 1 on `cache`: fix findings 1 to 7 (locking in `Caches`' hooks, lookup before `ErrStarted`,
  `Params` without `fx.In`, `defaultParams`, the memory budget error naming the instance once, the group test through
  `cache.Module`, comment width), each with a test where it's a behaviour, recorded in design.md; and round 2's nits
  (cancel every cache before draining any, with a test; the `mode` migration for a configured memory budget;
  `ErrUnknownName`'s doc narrowed to `Caches` and `Module`). Done when the tests run and pass and 1.11 and 1.12 pass
  again.

## 2. testing/cachetest: follow default (waits for cache 0.3.0 to be published)

- [x] 2.1 Raise `testing/cachetest/go.mod` to cache v0.3.0 and make `Fake.Option` decorate `Config.Default`. Test the
  modified "The fake replaces the app's store" requirement. Update its README's `Fake.Option` row. Done when the tests
  run and pass with `GOWORK=off`. Review round 1's doc fixes (named caches keep their real instance, only the default
  cache moves onto the fake) are recorded in design.md.
- [x] 2.2 Bump `testing/cachetest/VERSION` from 0.2.0 to 0.3.0 (minor: the raised cache requirement).
- [x] 2.3 Verification on `testing/cachetest`: `make fix`, `make lint`, `make test`, `make vulncheck`. Done when all
  four pass.
- [x] 2.4 `make sweep`. It fails only in rediscache and cachetiered until tier 3. Done when those are the only
  failures.

## 3. redis/rediscache and cache/cachetiered: per-instance stores (waits for cachetest 0.3.0 to be published)

- [ ] 3.1 `rediscache`: raise `go.mod` to cache v0.3.0 and cachetest v0.3.0; add `Configs`; `New` takes the instance
  name in `Params` and builds its client named `cache.<name>`, keying its section's problems under `redis.<name>.`;
  the Module registers one store per `Configs` entry through `cache.ProvideStores` and fails with a new
  `ErrDuplicateKeyPrefix`, naming both instances, for a repeated non-empty prefix across every declared instance
  (Decisions 2, 5 and 8). Test "Each redis
  instance is a store", "Key prefixes are unique across instances" and the modified prefix and client requirements,
  keeping the Conformance run. Done when they run and pass.
- [ ] 3.2 `rediscache/README.md`: Configuration and YAML for `redis.<name>`, Exported Members for `Configs`,
  `ErrDuplicateKeyPrefix` and `New`'s name, and the root README row. Bump `redis/rediscache/VERSION` from 0.2.0 to
  0.3.0 (minor: breaking changes before 1.0). Done when every exported symbol has a row.
- [ ] 3.3 `cachetiered`: raise `go.mod` to cache v0.3.0 and cachetest v0.3.0; add `Configs`; `New` takes the instance
  name in `Params`; the Module registers one store per entry through `cache.ProvideStores`; `under` names an instance;
  drops carry an optional `under` field, and the one subscriber hands a drop to every open tiered instance over that
  instance, or to every open instance when it names none; a local change also drops sibling layers' copies over the
  same instance; a hand-built `Store.Subscriber` applies drops naming its own `under`, or none (Decisions 2 and 6).
  Update `module_test.go` for `ErrUnknownName`. Test the modified "The tiered store sits in front of another
  registered store", "Drops reach every layer over the changed instance" and "A drop naming no instance reaches every
  layer". Done when they run and pass.
- [ ] 3.4 `cachetiered/README.md`: Configuration and YAML for `tiered.<name>`, `under` naming an instance and failing
  with `cache.ErrUnknownName`, Exported Members for `Configs` and `New`'s name, and the root README row. Bump
  `cache/cachetiered/VERSION` from 0.2.0 to 0.3.0 (minor: breaking changes before 1.0). Done when every exported
  symbol has a row.
- [ ] 3.5 Verification on `redis/rediscache` and `cache/cachetiered`: `make fix`, `make lint`, `make test`,
  `make vulncheck` on each. Done when all pass on both.
- [ ] 3.6 `make sweep` across every module. If it fails, fix and repeat 3.5 and 3.6 until it passes.

## Workflow follow-up

- Archive the change on tier 3's branch, recording deviations and review fixes in design.md and rolling the flagged
  rationale into `docs/cache.md`.
