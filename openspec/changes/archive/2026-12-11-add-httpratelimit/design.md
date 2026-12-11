# Design

## Context

httprouter hands each handler an `*echo.Group` of its own in `Register`, where `g.Use` or per-route middleware applies
to that handler's routes only; there's no app-wide Echo middleware chain, and adding one stays out of scope. cache 0.3.0
hands out a `*Cache` per named instance through `*cache.Caches`, during graph construction. Its store contract has an
atomic single-key `CompareAndSwap` and a `Get` that reports the remaining lifetime, both used internally (`Touch`,
`Pull`, `Flexible`), but `*Cache` exposes no general read-modify-write. See proposal.md for why.

## Goals / Non-Goals

**Goals:**

- Token-bucket limits, set by the operator per named limiter, shared by every replica through a cache instance.
- One cache round trip pair per limited request, and correct behaviour on every store that meets the contract.
- Time measured on the store's own clock.

**Non-Goals:**

- Limiting before routing, or by path pattern: the route chooses its limiter.
- An app-wide Echo middleware chain in httprouter (parked separately).
- A sliding-window or fixed-window mode, per-tenant limits, or quotas over days.
- Limiting outside HTTP; `Limiter.Allow` is exported so a gRPC interceptor can follow, but none ships here.

## Decisions

### 1. Named limiters, attached by handlers

`Module` provides `*Limiters`. A handler's constructor calls `Limiters.Limiter(name)` and keeps the `*Limiter`; its
`Register` attaches `limiter.Middleware(key)` to the routes it guards, per route or with `g.Use`. Resolving the limiter
in the constructor resolves the cache instance and the limits while the graph is built, so a bad `store` fails startup,
and the cache opens with the app (cache's construction-time rule). A route may stack limiters (per IP and per user);
each counts apart.

Names follow cache's rules: letters, digits, `-`, `_` and `.`, matched ignoring case, since configloader lowercases
map keys; an invalid name fails with `ErrInvalidName`.

Alternatives: an httpserver middleware before routing with path-pattern rules (rejected by Saif: the route should pick
its limiter, not a pattern); per-route limits in code (rejected: limits are the operator's).

### 2. Token bucket as GCRA, on the store's clock

Each key's bucket is one cache entry. Its remaining lifetime `L` is the generic cell rate algorithm's theoretical
arrival time minus now, read from the store, which measures it on its own clock; a missing key is `L = 0`, a full
bucket. With `T = every` and tolerance `tau = (burst - 1) * T`:

- allowed when `L <= tau`; the entry is then written with lifetime `max(L, 0) + T`;
- refused otherwise, writing nothing, with `Retry-After = L - tau`, rounded up to whole seconds;
- remaining tokens after an allowed request: `floor((burst * T - L') / T)` for the new lifetime `L'`.

A fresh key with `burst: 5` gets 5 at once (`L` goes 0, T, 2T, 3T, 4T, all `<= 4T`), the sixth is refused until `T`
has passed. The entry expires exactly when the bucket is full again, so idle keys cost nothing. Because the state is a
lifetime, not a timestamp, replicas never compare wall clocks; a store keeps lifetimes to the millisecond (its
contract), which bounds the precision.

The entry's value is a random 64-bit number, drawn afresh on every write, so the compare-and-swap fails whenever a
concurrent write landed, even one that only moved the lifetime, and even across the key expiring and being recreated,
where a counter starting again from the same value could let a stale swap win.

Alternatives: a literal bucket (two values that must change together, impossible in one compare-and-swap); storing an
absolute timestamp (exposes clock skew between replicas); a fixed window (rejected by Saif in favour of a token bucket).

### 3. `cache.Update`

```go
func Update[T any](ctx context.Context, c *Cache, key string,
	fn func(current T, ttl time.Duration, found bool) (next T, nextTTL time.Duration, write bool),
) (bool, error)
```

It reads the key's bytes and remaining lifetime, from the store beneath when the cache's store is `Layered`, decodes
them (a value that doesn't decode is an error, as in `Get`),
calls `fn`, and when `fn` asks to write, encodes `next` and compare-and-swaps it against the bytes it read, with
`nextTTL`; a non-positive `nextTTL` removes the key, as every write does. A lost swap reads again and calls `fn` again,
up to the cache's existing retry bound, then fails with `ErrContended`. It reports whether it wrote. It's built on the
internal swap loop `Touch` and `Pull` share, extended to pass the lifetime and to swap from a missing key, and counted
as operation `update`, with outcome `stored` when it wrote, `not_stored` when `fn` declined, and `error`. The `Store`
contract doesn't change, so no store module changes; `Layered`'s gains one statement (below), which cachetiered
already meets; `ErrContended`'s godoc and the retry bound's comment gain
`Update`.

Reading beneath a layer matters because a layer may answer from a stale copy: cachetiered's L1 copy of a key another
replica just wrote keeps the old bytes until the broadcast drop arrives (its reported lifetime is the one left on the
L2 deadline kept with the copy, so the lifetime itself isn't the problem). Reading those old bytes, every swap
against L2 would lose, since the bytes differ, until the drop lands, turning a hot key's updates into `ErrContended`.
`Update` reads the value and lifetime from the store beneath, the source of truth, and still swaps through the layer,
which sends the swap to L2 and drops its copies. The `Layered` contract gains the statement that the store beneath
holds the same keys, values and lifetimes as the layer reports. That tightens the contract for third-party layers: a
layer whose store beneath holds something other than what it reports (a transform, a different key space) no longer
meets it, since `Update` would decide from what's beneath. cachetiered already meets it.

`fn` may run several times; the README says to keep it free of side effects, capturing its decision in variables it
overwrites.

Alternatives: exposing `CompareAndSwap` on `*Cache` (callers would compare re-encoded values, fragile; and they'd
rebuild the retry loop); a Lua script (stores are abstract); `IncrementOrAdd` (can't express `max(L, 0) + T` gated on
`L <= tau`).

### 4. Contention

`Update` retries 3 times. httpratelimit calls it again on `ErrContended`, waiting a random 1 to 4 milliseconds between
calls (a `select` on the request's context and a timer, so a request whose client has gone stops at once, returning the
context's error, counted as outcome `error`, with nothing let through), up to 8 calls in all (32 reads), then refuses
the request as limited, counted as outcome `contended`, with `Retry-After` of `every` rounded up to whole seconds and
remaining 0. Letting it through instead would let a flood on one key bypass the limit; a store error is different, and
lets the request through (Decision 6).

Each round of swaps on a key has one winner, so a request loses at most one round per other request in flight on that
key: with up to 32 requests on one key at the same instant, every one is decided by its limit, and the jitter spreads
larger bursts out. Past that, a hot key may see refusals while tokens remain; the README says so. Contention only
happens while tokens remain: a refusal writes nothing, so once a bucket is empty a flood costs one read per request,
and the limiter never amplifies a flood against the store.

### 5. Keys

The cache key is `ratelimit:<limiter>:`, with the limiter's name lowercased, followed by the first 32 hex characters of
the SHA-256 of the key the function returned: fixed length, never holding `#`, within the 1024-byte limit, whatever the
function returns. SHA-256 of a short string costs well under a microsecond per request. `ByClientIP` resolves
`clientip.FromRequest`, unmaps an IPv4-mapped IPv6 address (`::ffff:203.0.113.7` to `203.0.113.7`, so IPv4 clients
behind a proxy that maps them aren't all grouped into `::ffff:0:0/64`), groups an IPv6 address to its /64
(`2001:db8::/64`), keeps IPv4 as it is, and passes an unparsable address through, so one IPv6 client can't rotate
addresses inside its own block.

The key function keeps Saif's signature, `func(ctx context.Context, r *http.Request) string`, rather than
`*echo.Context`: it stays usable outside Echo (`Limiter.Allow` for a later gRPC interceptor), and auth middleware that
keys per user puts the user in the request context. That's why `ByClientIP` uses httpserver's `clientip` package
rather than Echo's `RealIP`, which httprouter wires to the same resolver.

### 6. Responses and failures

The middleware sets `X-RateLimit-Limit` (burst) and `X-RateLimit-Remaining` on every response it decides from a bucket:
remaining is the whole tokens left, 0 on a refusal. A limiter that decides nothing, for an unlimited request (empty
key) or one let through on a cache error, sets neither and leaves any an outer limiter set, so the client still sees a
real limit. When limiters are stacked on one route, each that decides from a bucket sets the headers as it runs, so the
innermost of those, the last to run before the handler, sets the ones sent; a refusal by an outer limiter sends its
own. On a
refusal it also sets `Retry-After` and returns a `*LimitedError` that matches `ErrLimited` and carries status 429, title
"Too Many Requests" and a detail naming no internals. httprouter's error handler renders it through httpproblem, which
reads those methods by interface, so httpratelimit doesn't import httpproblem.

A cache error lets the request through without headers, counted as outcome `error` and logged at warn once per run of
failures (an atomic flag cleared on the next success). The IETF `RateLimit` header draft is still changing; the
`X-RateLimit-*` pair is what Laravel and GitHub send.

### 7. Config and defaults

```go
type Config struct {
	Store    string                  `mapstructure:"store"`
	Default  LimitConfig             `mapstructure:"default"`
	Limiters map[string]LimitConfig  `mapstructure:"limiters"`
}

type LimitConfig struct {
	Every time.Duration `mapstructure:"every" validate:"gte=0"`
	Burst int           `mapstructure:"burst" validate:"gte=0"`
}
```

Zero means unset: `DefaultEvery` (1s) and `DefaultBurst` (60), resolved per field, so an entry setting only `burst`
keeps the default `every`. A name a handler asks for without an entry uses `default`, logged once at Info per name when
first asked for, which is during graph construction, before the app starts. When the app starts, each
`ratelimit.limiters` entry no handler asked for is logged at Warn, naming it, so a misspelt entry (`lgoin`) that
leaves login on the default is caught. `every` maps onto `rate.Every`; the README says so for operators
who know x/time/rate. `LimitConfig.Validate` fails with `ErrLimitTooLong` when the resolved `burst` times `every`
doesn't fit a `time.Duration`, which would wrap the tolerance negative and refuse every request.

The store: an empty `store` uses the instance `cache.Config.Default` names, through `Caches.Cache`, so the module never
injects the default `*cache.Cache` and an unused default instance stays unopened.

### 8. x/time/rate as the oracle

The GCRA maths is a pure function of `L`, `T`, `burst` and a request. A property test replays random request timelines
through it and through a `rate.Limiter` with `rate.Every(T)` and the same burst, asserting identical decisions, so the
burst semantics match the Go standard's token bucket. Request times are generated on a whole-millisecond grid offset
from the refill boundaries, since `rate.Limiter` counts tokens as floats and may decide an exact tie differently. It's a
test dependency only.

### 9. Telemetry

`httpratelimit.decisions` counts each decision by `limiter` and `outcome` (allowed, limited, contended, unlimited,
error), through an injected meter provider only; no per-request logs.

## Risks / Trade-offs

- [Two cache round trips per limited request (read, then swap)] → Measured on the hot path; still one network pair
  per request, and `Update` skips the swap for a refusal.
- [A tiered instance broadcasts a drop per write] → `Update` reads beneath the layer, so decisions are correct; the
  README still advises a plain shared instance to avoid the broadcast per allowed request.
- [A memory instance counts per replica] → Documented: N replicas allow N times the rate.
- [Precision is bounded by millisecond lifetimes and by the store's round trip] → An allowed write lands one round
  trip after its read, so the bucket's time moves back by that round trip too: always stricter, never more lenient.
  Both only matter for a sub-second `every`; the README says so.

## Migration Plan

Two tiers, one PR each:

1. `cache` 0.4.0: `Update`, tests, README.
2. `http/httpratelimit` 0.1.0, once cache 0.4.0 is published: the module, its README, the root README row and
   `make gowork`.

The change archives on tier 2's branch. Nothing to migrate: the module is new.

## Rationale to roll up

At archive, fold Decisions 2 (GCRA on the store's clock), 4 (contention refuses) and 1 (route-chosen limiters, operator
limits) into a new `docs/rate-limiting.md`, linked from the root README's docs list.

## Review fixes

Round 1 of the implementation review, on tier 1:

1. `Update` on a missing key whose function asked to remove it sent `CompareAndSwap(nil, nil)`, which stores report as
   swapped, so it returned true and counted `stored` with nothing changed. The function's answer now counts as
   declining: no store call, false, `not_stored`. Test and spec scenario "Removing a missing key writes nothing".
2. `Layered`'s new statement had no requirement. Added "A layer reports what the store beneath holds" to the cache
   delta, and recorded above that it tightens the contract for third-party layers.
3. `Update` and the swap loop moved from `cache.go` to `update.go`, beside `update_test.go`.
4. The rationale for reading beneath a layer claimed cachetiered caps a copy's reported lifetime; it reports the
   lifetime left on the L2 deadline. The rationale, the requirement, the godoc and the README now rest on stale copies,
   with a test where the layer holds an old value over a newer one beneath and `Update` sees the newer and its swap
   wins. The capping-layer test stays, as a check that the lifetime is read beneath too.
5. Test for a next value encoding/json can't encode: `Update` errors, the key keeps its value, counted `error`.

Requested after tier 1 merged, on tier 2:

6. The httpratelimit scenario "A refusal on a tiered instance stays refused" and task 2.4 rested on a layer capping its
   copies' lifetime, which cachetiered doesn't do (finding 4). Both now rest on a stale copy: the layer holds an older
   bucket than the instance beneath, the bucket is exhausted beneath, and two more requests are refused. The test uses
   a layer serving a stale copy over a memory instance.

Round 1 of the implementation review, on tier 2:

7. A limiter that decides nothing (empty key or cache error) under a stacked outer limiter left the outer limiter's
   headers in place, contradicting "carries neither". The behaviour stays, since the client still sees a real limit;
   the spec requirement (with a scenario), Decision 6, the README and the middleware's godoc now say a limiter that
   decides nothing sets no headers and leaves any an outer limiter set. Test
   `TestInnerLimiterDecidingNothingKeepsTheOuterHeaders`.
8. The README's per-account example keyed on a form value, empty for JSON bodies and parsing the body before the
   handler. It now keys on a user ID the app's auth middleware put on the request context, and says an empty key
   means the request isn't limited.
9. `burst` times `every` could overflow `time.Duration` (every 1h, burst 10,000,000), wrapping the tolerance negative
   so every request was refused; confirmed with a failing test. `LimitConfig.Validate` now fails with the new
   `ErrLimitTooLong`, reported under the entry's key (`default`, `limiters.<name>`); spec, Decision 7 and the README
   say so.
   Fixes 7 and 9 pushed two requirements past the strict length limit, so validation and headers each became a
   requirement of their own: "A limit that can't be kept fails startup" and "Rate-limit headers come from the deciding
   bucket".
10. Tests asserting exact counts on the 1s default `every` could flake when a race-instrumented run stalls past a
    refill; they now use a one-minute `every`.
11. Each allowed write lands one store round trip after its read, moving the bucket's time back by it, always
    stricter. No code change; Risks and the README now say precision is bounded by the round trip as well as by
    millisecond lifetimes, which only matters for a sub-second `every`.

## Outcome

Shipped in two pull requests: #132 (cache 0.4.0, `cache.Update`) and the tier 2 pull request (http/httpratelimit
0.1.0) carrying this archive. Decisions 1, 2, 3 and 4 are rolled into the new `docs/rate-limiting.md`, linked from the
root README. Follow-ups, none started: a gRPC interceptor over `Limiter.Allow`.
