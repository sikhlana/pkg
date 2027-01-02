# http/httpratelimit

Rate limits for [http/httprouter](../httprouter/README.md) routes: a handler takes a named limiter in its constructor and attaches it to the routes it guards as Echo middleware, with a key function saying whose requests share a bucket. The developer declares each limiter by name. Each limiter is a token bucket per key, with limits the operator sets by name, kept in a [cache](../../cache/README.md) instance the developer names, so every replica shares them.

## Configuration

The ratelimit section of the app's config. configloader validates it when it loads it.

| Field | Type | Description |
|-------|------|-------------|
| default | LimitConfig | The limit of a declared limiter a handler asks for that has no entry in limiters. Each such name is logged at info once, before the app starts. |
| limiters | map of LimitConfig | Each declared limiter's limit, by name, matched exactly. An entry naming no limiter DeclareLimiter declared fails startup with ErrUndeclared, naming the entry and the declared limiters, before anything starts. An entry no handler asks for is logged at warn when the app starts, naming it. |

Each LimitConfig is a token bucket:

| Field | Type | Description |
|-------|------|-------------|
| every | duration | The interval one token takes to refill, as x/time/rate's rate.Every: every: 12s allows one request per 12 seconds once the burst is spent. Zero means DefaultEvery, 1s. A negative value fails validation under its key, such as limiters.login.every. |
| burst | int | The bucket's size: how many requests one key may send at once, and the most a quiet key saves up. Zero means DefaultBurst, 60. A negative value fails validation under its key. A burst times every longer than a time.Duration holds, about 292 years, fails validation with ErrLimitTooLong under the entry, such as limiters.login. |

Each field resolves on its own, so an entry setting only burst keeps the default every of 1s, not the one under default.

```yaml
ratelimit:
  default: { every: 1s, burst: 60 }
  limiters:
    login: { every: 12s, burst: 5 }
    exports: { every: 1m, burst: 2 }
```

The cache instance the buckets live in isn't operator config: Settings.Store names it, and a store key here fails at load as unknown.

**Pick a shared instance.** A memory instance keeps buckets in each replica's own process, so N replicas allow N times the rate. Have Settings.Store name an instance every replica shares, such as one on rediscache's store, and a plain one rather than a tiered one: limits stay correct on a tiered instance, since reads come from the instance beneath, but every allowed request then broadcasts a drop to every replica.

**A hot key.** Concurrent requests on one key retry their compare-and-swap, with a short random wait between rounds, and up to 32 requests in flight on one key at once are each decided by the limit alone. Past that, a key flooded concurrently may see refusals while tokens remain: a flood never gets past the limit, and the store sees no more than one read per request once the bucket is empty.

Upgrading to 0.4.0: upgrade [cache](../../cache/README.md) to 0.8.0 with it, since neither works with the other's earlier versions. The limiter changes a bucket through cache's Update, and `cache` 0.8.0 replaced the function `cache.Update` with a method: an app that has it beside an earlier httpratelimit fails to compile, naming `cache.Update`. An app that calls cache's typed functions itself changes those calls too, as cache's README says. Config, limits and the buckets already stored stay as they are.

Upgrading to 0.3.0: code declares every limiter with `httpratelimit.DeclareLimiter(name)`, and `store` has moved from the config to `Settings.Store`, given through `httpratelimit.WithSettings`; unset, the buckets live in the app's default cache, as before. Declare each limiter a handler asks for or the config names, and move the store into the settings: a `store` key now fails startup as an unknown key unless the app allows unknown keys, and a stale environment variable such as `MY_SVC_RATELIMIT_STORE` is ignored without a word, leaving the buckets in the default cache. Limiter names now match exactly and follow the name rule, lowercase letters, digits, `-` and `_`: a limiter asked for as `Login`, or one named with a dot, fails with ErrInvalidName, and one no code declared with ErrUndeclared. An entry naming no declared limiter fails startup. New takes the Settings beside Params, whose CacheConfig is gone: it takes the default cache itself, Cache, and the declared limiters, Declared. An app whose commands build different graphs from one config file declares, in each graph, every limiter the file names.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides Limiters through New, from Config, the Settings WithSettings or AsSettings give, the limiters DeclareLimiter declares, and cache's Caches and default Cache in the graph, with an optional slog.Logger and metric.MeterProvider. List cache.Module beside it. While the app is built, before anything starts, it fails with ErrUndeclared for an entry in limiters naming no declared limiter, and for a Settings.Store naming no declared cache instance, whether or not a handler asks for a limiter; checking a set Store asks cache for its cache, so that instance opens with the app. |
| DeclareLimiter | Declares a limiter by name, so the Config may hold its entry and handlers may ask for it. An invalid name fails startup with ErrInvalidName; a name declared twice counts once. |
| Settings | The developer's settings. The zero Settings keeps the buckets in the app's default cache. |
| Settings.Store | The declared cache instance the buckets live in, matched exactly. Empty means the app's default cache. Under fx, one naming no declared instance fails startup with ErrUndeclared, naming the declared instances; without fx, asking for a limiter does. |
| WithSettings | Supplies the app's Settings to Module. |
| AsSettings | Annotates a Settings value for fx.Supply, or a constructor returning one first for fx.Provide, to provide the app's Settings. Panics on anything else, such as a constructor returning a pointer. |
| New | Returns the Limiters of the declared limiters over a Config, keeping their buckets in the cache instance Settings.Store names, or in the default cache when it's empty. When the app starts it logs, at warn, each entry of limiters no handler asked for. |
| Params | New's input: Lifecycle, Config, Declared (the limiters handlers may ask for, a name given twice counting once), the cache's Caches, required when Settings.Store is set, Cache, the app's default cache, required when it's empty, and an optional Logger and MeterProvider. Without fx, pass caches.Cache(name) as Cache for the instance meant. |
| Limiters | Hands out a Limiter per declared name. Safe for concurrent use. |
| Limiters.Limiter | Returns the limiter declared under a name, matched exactly, the same one for every call with the name. Ask for it in a handler's constructor, so the cache instance opens when the app starts. Checks the name's form first, failing with ErrInvalidName, then fails with ErrUndeclared for a name no limiter was declared under, naming the declared ones, and with cache's ErrUndeclared or ErrStarted for the instance Settings.Store names. |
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
| ErrInvalidName | A limiter name that is empty or holds a character other than a lowercase letter, a digit, - or _, given to DeclareLimiter, failing startup, or asked for. Carries the name. fxwiring's, so it also matches another module's invalid name. |
| ErrUndeclared | An entry in limiters naming no declared limiter, failing startup, or a limiter asked for under a name no limiter was declared under, naming the declared ones. fxwiring's, so it also matches cache's error for a Settings.Store naming no declared instance. |

## Usage

### Standalone

Build Limiters over the cache the buckets live in, declaring the limiters, and start the lifecycle both use:

```go
caches, err := cache.NewCaches(cache.CachesParams{
	Lifecycle: lc,
	Stores:    []cache.NamedStore{{Name: "limiter", Store: store}},
})
if err != nil {
	return err
}

buckets, err := caches.Cache("limiter")
if err != nil {
	return err
}

limiters, err := httpratelimit.New(httpratelimit.Settings{}, httpratelimit.Params{
	Lifecycle: lc,
	Config:    httpratelimit.Config{Limiters: map[string]httpratelimit.LimitConfig{"login": {Every: 12 * time.Second, Burst: 5}}},
	Declared:  []string{"login"},
	Cache:     buckets,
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

List the Module beside cache's, declare every limiter a handler asks for, name the cache instance the buckets live in, and take Config from the app's config. Here the limiter instance, on rediscache's store, holds the buckets, apart from the app's default cache; see [cache](../../cache/README.md) for declaring instances and giving their config:

```go
fx.Options(
	cache.Module, cache.ProvideMemory(), rediscache.Module, redisclient.Module,
	cache.ProvideInstance("sessions"),
	cache.ProvideInstance("limiter"),
	cache.WithSettings(cache.Settings{Default: "sessions"}),
	cache.ProvideConfig(func(c AppConfig) cache.Config[CacheStores] { return c.Cache }),
	httpratelimit.Module,
	httpratelimit.WithSettings(httpratelimit.Settings{Store: "limiter"}),
	httpratelimit.DeclareLimiter("exports"),
	httpratelimit.DeclareLimiter("exports-user"),
	fx.Provide(func(c AppConfig) httpratelimit.Config { return c.RateLimit }),
)
```

With Settings.Store unset, the buckets live in the app's default cache as cache.Module provides it, so a test double replacing it, such as testing/cachetest's, holds them. New takes that default cache either way, so wherever a handler takes the Limiters the default instance opens with the app, even when Settings.Store names another. A set Settings.Store is checked while the app is built, in every command listing the Module, and its instance opens with the app.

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
