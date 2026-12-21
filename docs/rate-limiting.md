# Rate limiting

Why [http/httpratelimit](../http/httpratelimit/README.md) and `cache.Update` make the promises they do.

## The route picks the limiter, the operator sets the numbers

Which routes share a limit is the developer's call: a login form and a password reset may share one, an export has its own. How strict each limit is depends on the deployment's capacity and the abuse it sees, which is the operator's. So the code declares each limiter by name with `DeclareLimiter`, a handler asks for one by that name in its constructor and attaches it to its routes as Echo middleware, on its own group, and the operator sets each declared name's `every` and `burst` under `ratelimit.limiters`. Names match exactly, and a handler asking for a name nothing declared fails with `ErrUndeclared`. A declared limiter the operator didn't configure runs on `ratelimit.default` rather than failing startup, so adding a limiter never needs a config change in every environment first, and each such name is logged once. An entry naming no declared limiter fails startup with `ErrUndeclared`, naming the declared ones, so a misspelt entry can't leave a route on the default unnoticed; an entry for a declared limiter no handler asks for is logged at warn when the app starts.

Limiting before routing, by path pattern in operator config, was the alternative. It would have needed a matcher of its own and left the operator guessing which patterns a route's path takes; the route already knows which limit it means.

## A token bucket, kept as one lifetime on the store's clock

A token bucket allows a burst and then a steady rate, without a fixed window's spike at the boundary, where a client can send twice the limit in a moment. A literal bucket is two values, tokens and the time they were counted, which must change together; the generic cell rate algorithm keeps the same behaviour in one value, the theoretical arrival time. Here even that is a lifetime, not a timestamp: a bucket is one cache entry whose remaining lifetime is the arrival time minus now. A request is allowed while that lifetime is within the tolerance, `(burst - 1) * every`, and extends it by `every`. The store measures lifetimes on its own clock, so replicas never compare wall clocks, and the entry expires exactly when the bucket is full again, so an idle key costs nothing. golang.org/x/time/rate, the Go team's in-process token bucket, can't share state between replicas, so it serves as the oracle the tests replay random timelines against, keeping the burst semantics the same as Go's own.

The entry's value is a random number drawn on every write, so a compare-and-swap fails whenever another write landed in between, even one that only moved the lifetime, and even across the key expiring and being recreated.

## cache.Update: a read-modify-write that sees the lifetime

The bucket changes through `cache.Update`, which hands a function the value, the lifetime it has left and whether the key holds one, and stores what the function returns only if the key is unchanged, retrying when a concurrent write won. It's built on the store contract's compare-and-swap, so every store that meets the contract supports it and none had to change. On a layered store it reads beneath the layer and writes through it: a layer's local copy may be stale until its drop arrives, and a stale value would make every swap lose.

## Contention refuses; a failing cache doesn't

Each round of swaps on one key has one winner, so a request loses at most one round per other request in flight on that key, and with up to 32 at once every request is decided by its limit. Past that, after eight calls with a short random wait between them, the request is refused as over its limit: letting it through would let a flood of concurrent requests on one key walk past the limit. Contention only happens while tokens remain, since a refusal writes nothing, so a flood on an empty bucket costs one read per request and the limiter never multiplies the load on the store.

A cache that fails is different: the request goes through, the failure is counted and logged. A broken cache shouldn't take the service down, and an error is not a reason to refuse.

## Retry-After travels with the refusal

A refusal's `Retry-After` is carried by `LimitedError` itself, through httpproblem's `Headerer`, rather than set on the response by the middleware, so a handler that checks a limiter with `Allow` and returns a `*LimitedError` answers the same 429 as the middleware does. It's whole seconds rounded up and never below one, since `Retry-After: 0` tells a client to retry at once. The `X-RateLimit-*` headers stay with the middleware, because allowed responses carry them too.
