# Tasks

Three tiers, one pull request each (design Migration Plan): `cache`; then `testing/cachetest` once `cache` is
published; then `redis/rediscache` and `cache/cachetiered` once `cachetest` is published. All four modules are new and
start at 0.1.0, so there are no VERSION bump tasks beyond the README patch in 4.4.

## 1. cache: scaffolding and contract

- [x] 1.1 Create `cache/` with a `go.mod` for `go.saifmahmud.name/pkg/cache` (go directive from `.go-version`,
  requiring fx, otter, `golang.org/x/sync`, `configvalidator`, OpenTelemetry's trace and metric APIs and testify), a `VERSION` containing
  `0.1.0`, a `Makefile` including `make/module.mk`, and `make gowork`. Done when `go build ./...` passes and `go.work`
  lists the module.
- [x] 1.2 `connector.go`, `config.go`, `errors.go`, `module.go`: the `Connector`, `Store`, optional `ManyStore` and
  `Layered` interfaces (design Decisions 3 and 4), `Config` with required `Mode` and the mode-specific `memory` section
  (`validate:"-"`, `max_bytes` at least 0, `DefaultMaxBytes`, checked by `Config.Validate` only in mode `memory`),
  `ProvideConnector` and `ConnectorGroup` with selection copied from lock's plus opening a layered connector's store
  beneath it, and the sentinels `ErrUnknownMode`, `ErrDuplicateConnector`, `ErrInvalidName`, `ErrLayeredUnder`,
  `ErrInvalidKey`, `ErrInvalidLifetime`, `ErrNotInteger`, `ErrOverflow`, `ErrContended` and `ErrNotStarted`. Generate
  gomock mocks of `Store`, `Connector` and `Layered` with a `//go:generate` directive and `make generate`. Test "Stores
  are registered by name and selected by mode", including both layered scenarios, under `fxtest.New`. Done when those
  tests run and pass.

## 2. cache: built-in stores

- [x] 2.1 `memory.go`: `Memory`, an otter cache bounded by `max_bytes`, entries weighing key plus value, an absolute
  deadline per entry that `Increment` keeps and `Put` and `CompareAndSwap` replace, a monotonic clock with no ticks, a
  caller-run executor, and one `Compute` each for `CompareAndSwap` and `Increment` (Decision 8); registered as
  `memory`. Test "The memory store keeps values within a byte budget" and the store contract directly against it,
  including the remaining lifetime `Get` reports, an increment keeping the lifetime, `ErrNotInteger` and `ErrOverflow`,
  and that it leaves no goroutine behind. Done when they run and pass.
- [x] 2.2 `discard.go`: `Discard`, registered as `discard`. Test "The discard store keeps nothing". Done when it runs
  and passes.

## 3. cache: Cache, typed reads and read-through

- [x] 3.1 `cache.go`: `Cache`, `Params` (optional logger, tracer and meter providers), `New`, opening the selected
  connector (and any store beneath it) in `OnStart` and closing it in `OnStop` after loads and refreshes have ended,
  with `ErrNotStarted` outside them; key checks (Decision 2); JSON through `encoding/json` with counters as decimal
  integers; `Get`, `Many`, `Pull` package functions and `Has`, `Put`, `PutMany`, `Add`, `Touch`, `Increment`,
  `IncrementOrAdd`, `Forget`, `Flush` methods built as Decision 3 says, using `ManyStore` when the store has it. Test
  "A value lives for its lifetime", "Keys are checked before any store call", "Values are read back as the type asked
  for", "Add stores only when the key is missing", "Counters change atomically", "Touch renews a lifetime without
  rewriting the value", "Removing values" and "Store errors reach the caller" against `Memory` and the gomock store.
  Done when they run and pass.
- [x] 3.2 `remember.go`: `Remember` with singleflight per key sharing encoded bytes, the load on a detached context
  through `DoChan`, each caller waiting under its own context, the load cancelled when its last waiter leaves, and
  undecodable values counting as missing (Decision 6). Test "Remember computes a missing value" and "Concurrent misses
  share one load", including a cancelled caller, every caller giving up, and two callers asking for different types.
  Done when they run and pass.
- [x] 3.3 `flexible.go`: `Flexible` with the lifetime check, the `#fresh` marker, the `#refreshing` key for the value's
  remaining lifetime, singleflight, and background refreshes detached from the request, bounded by the value's
  remaining lifetime, cancelled and waited for in `OnStop` (Decision 5; the stale window was replaced by the remaining
  lifetime in review round 1). Test "Flexible serves a stale value while refreshing it" and "Background
  refreshes end with the app", including a stale read returning at once while its refresh still completes, and a
  read-through caller joining the refresh and giving up without cancelling it. Done when they run and pass.
- [x] 3.4 `instrument.go`: the `cache.operations` counter by operation and outcome, and the `cache.load` span around
  loaders, through the injected providers only (Decision 11). Test the recorded outcomes and the span with in-memory
  readers. Done when they run and pass.
- [x] 3.5 `cache/README.md` (Configuration, Exported Members, Usage with Standalone and With fx, a "Writing a store"
  section on the contract and `Layered`, the Laravel Go differences, and versioning keys when a cached type changes)
  and its root README row. Done when the README lists every export and the tables carry no backticks.
- [x] 3.6 Verification on `cache`: `make generate` if a mocked interface changed, then `make fix`, `make lint`,
  `make test` and `make vulncheck`, then `make sweep`, repeating until all pass.

- [x] 3.7 Review round 1 fixes, recorded in design.md: a panicking loader returns `ErrLoaderPanic` to every waiter;
  a negative `max_bytes` means the default outside mode `memory`; the flexible refresh claim is bounded by the value's
  remaining lifetime and given up when the refresh ends or a read-through stores; a failed write after a load counts
  on `cache.write_failures`, one outcome per call; a nil-value `CompareAndSwap` ignores its lifetime; the marker is a
  constant; the README examples use built-in modes only. Each with a test, and the 3.6 gates re-run. Done when they
  run and pass.

- [x] 3.8 Review round 2 fixes, recorded in design.md: a lapsed memory write leaves no live entry; each shared load
  runs on the context of the caller that started it; the weigher sums in uint64 for 32-bit targets; `Many` counts one
  outcome per call; the write after a load is detached from the flight's cancellation; the README example compiles.
  Each with a test, the 3.6 gates re-run, and `GOARCH=arm GOOS=linux go vet` clean. Done when they run and pass.

- [x] 3.9 Review round 3 fixes, recorded in design.md: failed refreshes log once per run and not when their own window
  ends them; a value with no lifetime left isn't claimed; a successful refresh gives up its claim once; stopping
  cancels the stop context before clearing it; the memory budget's per-entry overhead is documented; the memory
  connector builds its store on open, through an fx.In params struct; Remember and Flexible are documented as one per
  key; Decision 7 and task 3.3 amended. Tests for the log count, the unclaimed value and the single release, the 3.6
  gates re-run, and `GOARCH=arm GOOS=linux go vet` clean. Done when they run and pass.

- [x] 3.10 Review round 4 fixes, recorded in design.md: a refresh whose write failed gives up its claim and keeps the
  run of refresh failures going; a memory deadline saturates for the longest lifetime; timing margins widened; the
  refresh-logging wording matches the behaviour; a panicking loader's span records the error. Tests for the claim, the
  longest lifetime and the span, the 3.6 gates re-run, and `GOARCH=arm GOOS=linux go vet` clean. Done when they run and
  pass.

## 4. cachetest (after cache is published)

- [x] 4.1 Waits for `cache/v0.1.0` to be published. Create `testing/cachetest/` with a `go.mod` requiring the
  published `cache`, fx and testify, a `VERSION` containing `0.1.0`, a `Makefile` including `make/module.mk`, and
  `make gowork`. Done when `go build ./...` passes and `go.work` lists the module.
- [x] 4.2 `conformance.go`: `Conformance(t, func(t *testing.T) cache.Connector)` with the cases of "The conformance
  suite proves a store's contract" and "The conformance suite proves a store's atomic operations" (Decision 12), fresh
  random keys, polling expiry, bounded calls, the flush case on its own connector, and a `Layered` connector opened
  over a fresh `cache.Memory`. Test it passing against `cache.Memory`, two parallel runs over one memory store, a
  20ms-latency wrapper, and a store whose compare-and-swap ignores the old value failing that case, observed by
  re-running the test binary in a subprocess. Done when they run and pass.
- [x] 4.3 `fake.go`: `Fake`, `New(t)`, `Fail`, and `Fake.Option()` registering it as `cachetest` and decorating
  `cache.Config` to select it, with the one-decoration-per-scope caveat in its godoc. Test "The fake replaces the
  app's store" under `fxtest.New`, and run `Conformance` against the fake. Done when they run and pass.
- [x] 4.4 `testing/cachetest/README.md` and its root README row; add a Test Helpers section to `cache/README.md`
  pointing at both helpers, and bump `cache`'s VERSION as a patch for it. Done when the README lists every export.
- [x] 4.5 Verification on `testing/cachetest` and `cache` (fix, lint, test, vulncheck), then `make sweep`, repeating
  until all pass.
- [x] 4.6 Review round 1 fixes, recorded in design.md: the flush case opens a second store and checks a flush leaves
  its key, with each call of `open` owing a store whose flush removes only its own keys; replaced and incremented
  values must read back while their lifetime runs; store calls hand results back through a channel, so a call left
  behind races nothing; `cache.Memory` reads only canonical decimal integers (`cache` 0.1.1), while the suite keeps the
  integer rows every published store meets, so `cachetest` stays on `cache` v0.1.0; a missing
  key's batched lifetime is zero. Broken stores for each (a flush emptying the shared store, a put deleting, an
  increment reporting missing, calls returning past the bound under `-race`) fail through the subprocess re-run, the
  shared-store test runs over a prefixing wrapper, and the 4.5 gates re-run. Done when they run and pass.

## 5. rediscache (after cachetest is published)

- [x] 5.1 Waits for `testing/cachetest/v0.1.0` to be published. Create `redis/rediscache/` with a `go.mod` requiring
  published `cache`, `redisclient`, `configvalidator`, go-redis and fx, and for tests `cachetest`, `redislock`,
  testify and testcontainers' Redis module; a `VERSION` containing `0.1.0`; a `Makefile`; `make gowork`. Done when
  `go build ./...` passes and `go.work` lists the module.
- [x] 5.2 `config.go`, `errors.go`: `Config` with required `key_prefix` and `client`, `ErrInvalidKeyPrefix`, every
  problem under `redis.`, following redislock's config. Test the config half of "A key prefix keeps services apart"
  and "The Redis client is built when the store opens". Done when they run and pass.
- [x] 5.3 `connector.go`, `module.go`: the store under `<key_prefix>:cache:<key>` (Decision 9; amended in 5.6), with calls returning
  when their context ends as redislock's do, and `Module` registering it as `redis`. Run `cachetest.Conformance`
  against a testcontainers Redis, standalone and Cluster, skipped under `-short`, and test "The redis store is
  registered for cache's mode", "A key prefix keeps services apart" (including a redislock lease under the same prefix
  and name surviving a put and a flush), "Flush deletes only the prefix's keys", "The store meets the cache contract
  on every topology" and "Lifetimes follow Redis's own clock", and that an increment refuses the values outside the
  canonical form ("+5", "007", " 5") with `cache.ErrNotInteger`, which `cachetest.Conformance` leaves to the store's
  own tests. Done when they run and pass.
- [x] 5.4 `redis/rediscache/README.md`, including the flush cost and a Redis of the cache's own with
  `maxmemory-policy volatile-lru`, never the Redis holding redislock's leases, and its root README row. Done when the
  README lists every export and the tables carry no backticks.
- [x] 5.5 Verification on `redis/rediscache` (fix, lint, test, vulncheck), then `make sweep`, repeating until all pass.
- [x] 5.6 Review round 1 fixes, recorded in design.md: keys under `<key_prefix>/cache/<key>`, so a redislock lease
  named `cache:<key>` survives a put and a flush of `<key>` (Decision 9 amended, README updated); a pipeline's
  transport error stamped on every command fails `GetMany` as a single call's error does; a key in its last
  millisecond reads as missing. Each with a test, and the 5.5 gates re-run. Done when they run and pass.

## 6. cachetiered (after cachetest is published)

- [x] 6.1 Waits for `testing/cachetest/v0.1.0` to be published. Create `cache/cachetiered/` with a `go.mod` requiring
  published `cache`, `broadcast` and fx, and for tests `cachetest`, `broadcasttest` and testify; a `VERSION`
  containing `0.1.0`; a `Makefile`; `make gowork`. Done when `go build ./...` passes and `go.work` lists the module.
- [x] 6.2 `config.go`, `connector.go`, `module.go`: `Config` (`under`, `max_bytes`, `max_ttl` with `DefaultMaxTTL`),
  the `cachetiered` topic constant, the layered connector with a `cache.Memory` L1 copying for the shorter of
  `max_ttl` and the remaining lifetime, the drop subscriber with `SkipSelf` doing nothing until a tiered store opens,
  the `cache.tiered.drop_failures` counter and its warning through optional `MeterProvider` and `Logger` in `Params`,
  and `Module` registering it as `tiered` (Decision 10). Run
  `cachetest.Conformance` over a memory L2, and test "The tiered store sits in front of another registered store"
  (including registered but not selected), "L1 copies never outlive their value", "Changes drop stale copies on every
  replica" (including a failed broadcast) and "Counters and compare-and-swap go to L2" with two apps linked through
  broadcasttest's hub. Done when they run and pass.
- [x] 6.3 `cache/cachetiered/README.md`, including the stale-copy limit, the per-write broadcast cost, that a rate
  limiter should point at L2's mode, and that the app lists broadcast's `Module` and `ProvideRunner`, and its root
  README row. Done when the README lists every export and the tables carry no backticks.
- [x] 6.4 Verification on `cache/cachetiered` (fix, lint, test, vulncheck), then `make sweep`, repeating until all
  pass.
- [x] 6.5 Review round 1 fixes, recorded in design.md with the four implementation calls: writes drop the L1 copy
  after L2 rather than writing it (Decision 10 amended); drops broadcast on a detached context bounded by 5s; swaps and
  increments broadcast only when they may have written (spec and README aligned); the registered-but-not-selected test
  observable; fx tests in `module_test.go`; cache's README linking both modules, with `cache` at 0.1.2. Each with a
  test, and the 6.4 gates re-run on `cache/cachetiered` and `cache`. Done when they run and pass.
- [x] 6.6 Review round 2 fixes, recorded in design.md: rediscache's `GetMany` fails the pipeline when any command's
  error isn't a Redis reply, not only Exec's; cachetiered's `PutMany` broadcasts nothing given no values; `copy`'s godoc
  matches writes that only drop; the rediscache spec's lease scenario uses a lease named `cache:warm`; rediscache's
  classification tests in `connector_test.go`. Tests for the first two, and the 5.5 and 6.4 gates re-run. Done when
  they run and pass.
- [x] 6.7 Review round 3 fixes, recorded in design.md: cachetiered sends drops on goroutines of their own that the
  store's `Close` waits for; L1 copies guarded by a generation per stripe of keys, a flush bumping all; rediscache
  calls on a context with a deadline run on the caller's goroutine (Decisions 9 and 10 amended); the "tier 3" typo and
  task 5.3's namespace note. Tests for a hung broadcast not holding up a write and an unrelated change keeping a
  concurrent read's copy, and the 5.5 and 6.4 gates re-run. Done when they run and pass.
