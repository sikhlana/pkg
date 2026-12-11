# Tasks

Two tiers, one pull request each (design Migration Plan): `cache`; then `http/httpratelimit` once cache 0.4.0 is
published. httpratelimit is new and starts at 0.1.0.

## 1. cache: Update

- [ ] 1.1 `cache.go`, `store.go`, `errors.go`: extend the internal swap loop to pass the remaining lifetime and to swap
  from a missing key, and add `Update[T]` on it, reading from the store beneath when the store is `Layered` and swapping
  through the layer, decoding the current value as `Get` does, writing only when the function asks, failing with
  `ErrContended` after the existing retry bound, and counted as operation `update` with outcomes `stored`, `not_stored`
  and `error` (design Decision 3). Add `Update` to `ErrContended`'s godoc and the retry bound's comment, and the "store
  beneath holds the same keys, values and lifetimes" statement to `Layered`'s godoc. Keep `Touch` and `Pull` behaving as
  before. Test "Update changes a value atomically" and "Update reads beneath a layer" (concurrent updates under the race
  detector, the remaining lifetime seen and replaced, declining to write, a missing key, an undecodable value,
  `ErrContended` with a gomock store that always loses, a non-positive lifetime removing the key, and a gomock layer
  capping its copies over a memory instance). Done when they run and pass, and the existing `Touch` and `Pull` tests
  still pass.
- [ ] 1.2 `cache/README.md`: the `Update` row, a usage paragraph on read-modify-write (the function may run several
  times, so it keeps no side effects), `update` in the instrumentation operations list, and the `Layered` row's new
  statement that the store beneath holds the same keys, values and lifetimes. Done when the row is there and the tables
  have even columns.
- [ ] 1.3 Bump `cache/VERSION` to 0.4.0 (minor: a new export). If add-named-caches' tier 3 has merged, the base is
  0.3.1; either way the result is 0.4.0.
- [ ] 1.4 Verification on `cache`: `make -C cache fix`, `make -C cache lint`, `make -C cache test` (race),
  `make -C cache vulncheck`. Done when all four pass.
- [ ] 1.5 `make sweep` across every module. If it fails, fix and repeat 1.4 and 1.5 until it passes.

## 2. http/httpratelimit (waits for cache 0.4.0 to be published)

- [ ] 2.1 Create `http/httpratelimit/` with a `go.mod` for `go.saifmahmud.name/pkg/http/httpratelimit` (go directive
  from `.go-version`, requiring cache v0.4.0, http/httpserver, testing/cachetest v0.3.0 (tests; cache 0.4.0 only adds to
  its API), Echo v5 at httprouter's version, fx, OpenTelemetry's metric API, testify, and `golang.org/x/time` for
  tests), a `VERSION` of 0.1.0, a `Makefile` including `make/module.mk`, and run `make gowork`. Done when `go build
  ./...` passes and `go.work` lists the module.
- [ ] 2.2 `config.go`, `errors.go`: `Config`, `LimitConfig`, `DefaultEvery`, `DefaultBurst` and the per-field resolvers
  (Decision 7); `ErrLimited`, `ErrInvalidName`. Test defaults per field, an entry setting one field, and negative values
  failing validation under `default.every` and `limiters.<name>.burst`. Done when they run and pass.
- [ ] 2.3 `gcra.go`: the pure decision function of the remaining lifetime, `every` and `burst`, returning allowed, the
  next lifetime, the remaining tokens and the retry delay (Decision 2). Test "A limiter is a token bucket per key" on
  it, and the x/time/rate oracle property test replaying random timelines against `rate.Limiter` (Decision 8). Done when
  they run and pass.
- [ ] 2.4 `limiter.go`: `Limiters`, `Params` (Config, `*cache.Caches`, `cache.Config`, Lifecycle, optional Logger and
  MeterProvider), `New`, `Limiters.Limiter` resolving the name (ignoring case, falling back to `default` with one Info
  log per name), the cache instance (empty `store` meaning `cache.Config.Default`), an OnStart hook warning for each
  `ratelimit.limiters` entry no handler asked for, and `Limiter.Allow` over `cache.Update` with a random 64-bit value
  per write, the lowercased name in the key, the hashing and the jittered contention retries, stopping when the
  request's context ends, with their `Retry-After` (Decisions 1, 2, 4, 5, 7). Test "The operator sets each limiter by
  name" (including the unused-entry warning), "Buckets live in the cache instance the operator names" (two `Limiters`
  over one memory instance standing in for two replicas, a layer capping its copies at 1 second over a memory instance
  with the tiered scenario's timings, priming the
  layer's copy with a read through it, an unknown store failing with `cache.ErrUnknownName`) and "Persistent contention
  on one key is refused" (the 200-request flood and the 20 concurrent requests within the burst, under the race
  detector). Done when they run and pass.
- [ ] 2.5 `middleware.go`, `key.go`: `KeyFunc`, `ByClientIP` with IPv4-mapped addresses unmapped and the IPv6 /64
  grouping, `Limiter.Middleware` returning an `echo.MiddlewareFunc` that sets the headers, returns `*LimitedError` on
  refusal, skips the cache for an empty key and lets a request through on a cache error with the warn-once log, with no
  rate-limit headers on either, and the innermost of stacked limiters setting the headers sent (Decisions 5 and 6). Test
  "The middleware refuses a request over its limit" through a real Echo instance and httpproblem rendering, "The key
  function decides who shares a bucket" and "A cache failure lets the request through" with `cachetest`'s fake failing.
  Done when they run and pass.
- [ ] 2.6 `instrument.go`: `httpratelimit.decisions` by limiter and outcome through the injected meter provider only
  (Decision 9). Test "Decisions are counted by limiter" with an in-memory reader. Done when it runs and passes.
- [ ] 2.7 `module.go`: `Module` providing `*Limiters`. Test under `fxtest.New` with `cache.Module`, a handler
  constructor asking for a limiter before start, and the cache instance opening with the app. Done when it runs and
  passes.
- [ ] 2.8 `http/httpratelimit/README.md` (Configuration with YAML, `every` as `rate.Every`, the per-replica caveat for
  memory instances and the advice to use a plain shared instance rather than a tiered one; Exported Members; Usage with
  Standalone and With fx, a handler attaching a limiter per route and stacking two), and the root README Modules row.
  Done when every exported symbol has a row and the tables have even columns.
- [ ] 2.9 Verification on `http/httpratelimit`: `make fix`, `make lint`, `make test` (race), `make vulncheck`. Done when
  all four pass.
- [ ] 2.10 `make sweep` across every module. If it fails, fix and repeat 2.9 and 2.10 until it passes.

## Workflow follow-up

- Archive the change on tier 2's branch, recording deviations and review fixes in design.md and writing
  `docs/rate-limiting.md` from the flagged rationale, linked from the root README.
