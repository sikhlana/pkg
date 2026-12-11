# Proposal

## Why

Services built on httprouter have no rate limiting: a login endpoint can be brute-forced and an expensive export
hammered, with nothing between the client and the handler. Limits are an operator's call, since they depend on the
deployment's capacity and abuse patterns, while which routes share a limit is the developer's. The cache's named
instances (add-named-caches) give the operator a way to say where the counts live, shared across replicas.

## What Changes

- New module `http/httpratelimit`: handlers ask for a named limiter in their constructor and attach it to their routes
  as Echo middleware, with a key function `func(ctx context.Context, r *http.Request) string` saying whose requests
  share a bucket. An empty key leaves the request unlimited.
- Each limiter is a token bucket, set by the operator: `every` (one token per interval) and `burst` (the bucket's
  size), under `ratelimit.limiters.<name>`, falling back to `ratelimit.default` (every 1s, burst 60) for a name the
  operator didn't configure, each such name logged once before the app starts:

  ```yaml
  ratelimit:
    store: limiter
    default: { every: 1s, burst: 60 }
    limiters:
      login: { every: 12s, burst: 5 }
  ```

- The operator names the cache instance the buckets live in with `ratelimit.store`, empty meaning the default cache. A
  request over its limit is answered 429 as a problem, with `Retry-After`; every limited response carries
  `X-RateLimit-Limit` and `X-RateLimit-Remaining`. A cache error lets the request through and is counted.
- A key helper resolves the client IP through httpserver's trusted proxies, grouping IPv6 addresses by their /64.
- `cache` gains `Update`, a typed read-modify-write over the store's compare-and-swap that sees and sets a value's
  remaining lifetime, retried on conflict and failing with `ErrContended`, so the bucket's state changes atomically on
  any store without changing the `Store` contract; `Layered`'s gains one statement, which cachetiered already meets. On
  a layered instance it reads beneath the layer, so a copy the layer keeps for less time can't loosen a limit.

## Capabilities

### New Capabilities

- `httpratelimit`: named token-bucket limiters configured by the operator, attached to routes as middleware, keyed by a
  developer's function, counted in a named cache instance.

### Modified Capabilities

- `cache`: values can be updated atomically from their current value and remaining lifetime.

## Impact

- `cache`: exported API grows (`Update`), internals unchanged otherwise; minor bump to 0.4.0. README updated.
- `http/httpratelimit`: new module at 0.1.0. Exposure: a singleton `*Limiters` provided by `Module`, from which
  handlers take `*Limiter` values by name. It has a `Module` and a `Config`, and no runner. It depends on `cache`,
  `http/httpserver` (for its `clientip` package), Echo v5, OpenTelemetry's metric API, and, in tests only,
  `golang.org/x/time/rate`. Root README row and `go.work` registration.
- No other module changes. httprouter is untouched: handlers already attach Echo middleware to their own routes.
