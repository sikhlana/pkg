# http/httpratelimit

Rate limits for [http/httprouter](../httprouter/README.md) routes: a handler takes a named limiter in its constructor and attaches it to the routes it guards as Echo middleware, with a key function saying whose requests share a bucket. Each limiter is a token bucket per key, with limits the operator sets by name, kept in a [cache](../../cache/README.md) instance the operator names, so every replica shares them.

## Configuration

The ratelimit section of the app's config. configloader validates it when it loads it.

| Field | Type | Description |
|-------|------|-------------|
| store | string | The cache instance the buckets live in. Empty means the instance the cache section's default names. An instance no cache declares fails startup with cache.ErrUnknownName. |
| default | LimitConfig | The limit of a limiter a handler asks for that has no entry in limiters. Each such name is logged at info once, before the app starts. |
| limiters | map of LimitConfig | Each limiter's limit, by name, matched ignoring case. An entry no handler asks for is logged at warn when the app starts, naming it, so a misspelt entry is caught. |

Each LimitConfig is a token bucket:

| Field | Type | Description |
|-------|------|-------------|
| every | duration | The interval one token takes to refill, as x/time/rate's rate.Every: every: 12s allows one request per 12 seconds once the burst is spent. Zero means DefaultEvery, 1s. A negative value fails validation under its key, such as limiters.login.every. |
| burst | int | The bucket's size: how many requests one key may send at once, and the most a quiet key saves up. Zero means DefaultBurst, 60. A negative value fails validation under its key. A burst times every longer than a time.Duration holds, about 292 years, fails validation with ErrLimitTooLong under the entry, such as limiters.login. |

Each field resolves on its own, so an entry setting only burst keeps the default every of 1s, not the one under default.

```yaml
ratelimit:
  store: limiter
  default: { every: 1s, burst: 60 }
  limiters:
    login: { every: 12s, burst: 5 }
    exports: { every: 1m, burst: 2 }
```

**Pick a shared instance.** A memory instance keeps buckets in each replica's own process, so N replicas allow N times the rate. Use an instance every replica shares, such as a rediscache one, and a plain one rather than a tiered one: limits stay correct on a tiered instance, since reads come from the instance beneath, but every allowed request then broadcasts a drop to every replica.

**A hot key.** Concurrent requests on one key retry their compare-and-swap, with a short random wait between rounds, and up to 32 requests in flight on one key at once are each decided by the limit alone. Past that, a key flooded concurrently may see refusals while tokens remain: a flood never gets past the limit, and the store sees no more than one read per request once the bucket is empty.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides Limiters through New, from Config and cache's Caches and Config in the graph, with an optional slog.Logger and metric.MeterProvider. List cache.Module beside it. |
| New | Returns the Limiters over a Config, keeping their buckets in the cache instance store names, or cache's default when it's empty. When the app starts it logs, at warn, each entry of limiters no handler asked for. |
| Params | New's input: Lifecycle, Config, the cache's Caches, CacheConfig naming the default instance, and an optional Logger and MeterProvider. |
| Limiters | Hands out a Limiter per name. Safe for concurrent use. |
| Limiters.Limiter | Returns the limiter of a name, ignoring case, the same one for every call with the name. Ask for it in a handler's constructor, so the cache instance opens when the app starts. Fails with ErrInvalidName, and with cache.ErrUnknownName or cache.ErrStarted for the instance. |
| Limiter | One named token bucket per key, in a cache instance. Safe for concurrent use. |
| Limiter.Middleware | Returns Echo middleware taking a token from the bucket of the key a KeyFunc returns: an allowed request goes on with X-RateLimit-Limit and X-RateLimit-Remaining, a refused one gets both and a LimitedError, whose Header carries Retry-After; the middleware doesn't set it. An empty key, or a cache failure, lets the request through setting no headers, leaving any an outer limiter set; an ended request context returns its error. |
| Limiter.Allow | Takes a token from a key's bucket in one atomic cache update and returns the Decision, for limiting outside Echo. An empty key is allowed without touching the cache. Fails on a cache failure, logged at warn once per run of failures, and with the context's error once it ends. |
| Decision | How a limiter decided a request. |
| Decision.Allowed | Whether the request may go ahead. |
| Decision.Limit | The bucket's size, the limiter's burst, or 0 for a request no bucket decided (an empty key). |
| Decision.Remaining | The whole tokens left after the request, 0 on a refusal. |
| Decision.RetryAfter | How long until a refused request would be allowed, 0 for an allowed one. |
| KeyFunc | Returns the key whose bucket a request takes a token from, from the request's context and the request. An empty key leaves the request unlimited. |
| ByClientIP | A KeyFunc keying by client IP, resolved through the server's trusted proxies by httpserver's clientip package: an IPv4-mapped address counts as its IPv4 address and an IPv6 address as its /64. A remote address clientip can't resolve, such as a Unix socket's, gives an empty key. |
| LimitedError | The error the middleware returns for a refused request. Matches ErrLimited and renders through httpproblem as a 429 titled Too Many Requests, with a detail naming nothing internal and Retry-After from its Header, wherever a router renders it. |
| LimitedError.RetryAfter | How long until the request would be allowed. |
| LimitedError.Error | Returns ErrLimited's message. |
| LimitedError.Unwrap | Returns ErrLimited. |
| LimitedError.StatusCode | Returns 429. |
| LimitedError.Title | Returns Too Many Requests. |
| LimitedError.Detail | Says the request was refused and to retry after Retry-After. |
| LimitedError.Header | Returns Retry-After: RetryAfter in whole seconds, rounded up, and at least 1, so a zero or negative RetryAfter doesn't tell a client to retry at once. httpproblem's writer sets it on the response, as an httpproblem.Headerer. |
| DefaultEvery | A limit's interval when every is zero: 1s. |
| DefaultBurst | A limit's bucket size when burst is zero: 60. |
| Config | The operator config; see Configuration. |
| LimitConfig | One limiter's token bucket; see Configuration. |
| LimitConfig.Validate | Fails with ErrLimitTooLong when the resolved burst times every doesn't fit a time.Duration. configloader calls it. |
| ErrLimited | Matches the LimitedError of a refused request. |
| ErrLimitTooLong | A limit whose burst times every, the time an empty bucket takes to refill, doesn't fit a time.Duration. Fails validation under the limit's entry. |
| ErrInvalidName | A limiter name that is empty or holds a character other than a letter, a digit, -, _ or the dot. Carries the name. |

## Usage

### Standalone

Build Limiters over a cache.Caches and start the lifecycle both use:

```go
caches, err := cache.NewCaches(cache.CachesParams{
	Lifecycle: lc,
	Stores:    []cache.NamedStore{{Name: "limiter", Store: store}},
})
if err != nil {
	return err
}

limiters, err := httpratelimit.New(httpratelimit.Params{
	Lifecycle: lc,
	Config:    httpratelimit.Config{Store: "limiter", Limiters: map[string]httpratelimit.LimitConfig{"login": {Every: 12 * time.Second, Burst: 5}}},
	Caches:    caches,
})
if err != nil {
	return err
}

login, err := limiters.Limiter("login")
if err != nil {
	return err
}

if err := lc.Start(ctx); err != nil {
	return err
}

e.POST("/login", handleLogin, login.Middleware(httpratelimit.ByClientIP))
```

Ask for every limiter before starting the lifecycle: the cache instance is handed out then, and opens when it starts.

### With fx

List the Module beside cache's, and take Config from the app's config:

```go
fx.Options(
	cache.Module,
	httpratelimit.Module,
	fx.Provide(func(c AppConfig) cache.Config { return c.Cache.Config }),
	fx.Provide(func(c AppConfig) httpratelimit.Config { return c.RateLimit }),
)
```

A handler asks for its limiters in its constructor and attaches them in Register, per route or for every route with g.Use. Stacked limiters each count apart, so an export route can limit per client IP and per signed-in user:

```go
type ExportsParams struct {
	fx.In

	Limiters *httpratelimit.Limiters
}

func NewExports(p ExportsParams) (*Exports, error) {
	perIP, err := p.Limiters.Limiter("exports")
	if err != nil {
		return nil, err
	}

	perUser, err := p.Limiters.Limiter("exports-user")
	if err != nil {
		return nil, err
	}

	return &Exports{perIP: perIP, perUser: perUser}, nil
}

func (e *Exports) Register(g *echo.Group) {
	g.POST("/exports", e.create, e.perIP.Middleware(httpratelimit.ByClientIP), e.perUser.Middleware(byUser))
	g.GET("/exports/:id", e.show)
}

func byUser(ctx context.Context, _ *http.Request) string {
	return auth.UserID(ctx)
}
```

byUser reads the user ID the app's auth middleware put on the request's context, before the limiter runs; auth stands for the app's own package. A key function never reads the body: the handler hasn't parsed it yet, and a JSON body has no form values. An empty key means the request isn't limited, so an anonymous request passes the per-user limiter and is limited per client IP alone.

Each limiter that decides from a bucket sets X-RateLimit-Limit and X-RateLimit-Remaining as it runs, so the innermost of those, the last before the handler, sets the ones sent; a refusal sends the refusing limiter's. A limiter that decides nothing, for an empty key or on a cache failure, sets neither and leaves any an outer limiter set. A refusal returns a LimitedError, which httprouter's error handler renders as a 429 problem with Retry-After. The header comes from the error, not the middleware, so a handler checking a limiter with Allow and returning a LimitedError gets it too; an app rendering errors without httpproblem's writer drops it.

A cache failure never refuses a request: the request goes through with no headers of this limiter's, counted as an error and logged at warn once per run of failures. Time is measured on the store's own clock, so replicas never compare wall clocks. Precision is bounded by the store's millisecond lifetimes and by its round trip, since an allowed write lands one round trip after its read and moves the bucket's time back by it, always stricter, never more lenient; both only matter for a sub-second every. A bucket's entry expires when it's full again, so a quiet key costs nothing.

#### Instrumentation

With a metric.MeterProvider in the graph, httpratelimit.decisions counts each decision by limiter and outcome: allowed, limited, contended (refused after persistent contention on the key), unlimited (an empty key) or error. Nothing is logged per request, and OpenTelemetry's globals are never read.
