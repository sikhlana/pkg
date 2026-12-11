# redis/rediscache

A [cache](../../cache/README.md) store that keeps values in Redis, on a single node, a Sentinel setup or a cluster, so a service's processes sharing one Redis share one cache. Each value lives under a key named by a required prefix, a fixed /cache/ segment and the cache key, so services sharing one Redis never read each other's values, and a service's cache keys never meet its [redislock](../redislock/README.md) leases under the same prefix. Values expire by Redis's own key expiry.

## Configuration

The store's section sits under redis in the app's cache section, beside cache's own mode, and is marked `validate:"-"` there. The store validates it when it opens, and only when mode is redis, reporting each problem under redis., such as redis.key_prefix: a staged section never fails startup until mode selects it.

| Field | Type | Description |
|-------|------|-------------|
| key_prefix | string | Namespaces the service's values: a value lives under the key prefix/cache/key. Required, and limited to letters, digits, -, _ and the dot, so no service's prefix and cache key can make another's key; anything else fails with ErrInvalidKeyPrefix. Give every service sharing a Redis its own; the same prefix as the service's redislock section is fine: a lease lives under prefix:name, and a lock name can't hold the slash, so no lease shares a key with a value or falls in a flush. |
| client | redisclient.Config | The Redis client the store keeps its values through. See [redis/redisclient](../redisclient/README.md) for its fields; its problems are reported under redis.client. |

```yaml
cache:
  mode: redis
  redis:
    key_prefix: billing
    client:
      addrs: [cache-redis:6379]
      password: file:///var/run/secrets/redis/password
```

## Exported Members

| Name | Description |
|------|-------------|
| Config | The store's section: KeyPrefix and Client. |
| Config.Validate | Returns every problem, each under its key: a missing key_prefix, an invalid one with ErrInvalidKeyPrefix, and the client's own problems. When the store opens, a failed validate tag in the client's settings never hides the prefix's problem: one report lists every problem. |
| Module | Registers the store, built by New, as redis for cache's mode to select. Takes Config and a redisclient.Provider from the graph. Built but not selected, it builds no client and reads no file. |
| Store | The redis store, a cache.ManyStore, so it batches. Building it connects to nothing; it validates the Config and builds its client when it opens. |
| New | Returns a Store over its Params. |
| Params | New's input: Config and the redisclient.Provider the store builds its client through. |
| Store.Open | Validates the Config, builds the client, named cache, and pings Redis within the start context, closing the client and failing startup when Redis doesn't answer. Opening again after Close builds a fresh client. |
| Store.Get, Store.Put, Store.CompareAndSwap, Store.Increment, Store.Forget, Store.Flush, Store.GetMany, Store.PutMany | The cache.ManyStore operations, described under Usage. |
| Store.Close | Closes the client Open built. |
| ErrInvalidKeyPrefix | A key_prefix holding a character other than a letter, a digit, -, _ or the dot. Reported under redis.key_prefix. |

## Usage

### Standalone

Build the store with redisclient's Provider and hand it to cache's New as its Store:

```go
c, err := cache.New(cache.Params{
	Lifecycle: lc,
	Store: rediscache.New(rediscache.Params{
		Config:   cfg.Cache.Redis,
		Provider: redisclient.NewProvider(redisclient.ProviderParams{Logger: logger}),
	}),
})
```

### With fx

List the module beside cache's and redisclient's, whose Provider it builds its client through, and take its Config from the app's cache section:

```go
type CacheConfig struct {
	cache.Config `mapstructure:",squash"`

	Redis rediscache.Config `mapstructure:"redis" validate:"-"`
}

fx.Options(
	cache.Module,
	rediscache.Module,
	redisclient.Module,
	fx.Provide(func(c AppConfig) cache.Config { return c.Cache.Config }),
	fx.Provide(func(c AppConfig) rediscache.Config { return c.Cache.Redis }),
)
```

The client is built when the Cache's store opens, as the app starts, with redisclient's tracing when the app has a TracerProvider, and closed when the app stops. An unreachable Redis fails startup within the start timeout.

#### Keys, commands and topologies

Each operation touches one key, so a cluster routes it to the node owning that key's slot, and it works the same on a single node, behind Sentinel and on a cluster:

- a read is one Lua script returning the value and its remaining lifetime together; a key in its last millisecond, whose PTTL reads 0, reads as missing, as cache's memory store reports a value with no lifetime left, and a key with no expiry, written outside the cache, reports the largest lifetime;
- a write is SET with an expiry, and a removal UNLINK;
- compare-and-swap, behind Add, Touch and Pull, is one Lua script, and so is increment, which runs only when the key exists and keeps its expiry, as INCRBY does;
- batched reads pipeline the read script per key, and batched writes pipeline SET; go-redis splits a pipeline by slot on a cluster.

Lifetimes are rounded up to whole milliseconds, Redis's finest expiry, so a value never expires before its lifetime, and expiry follows Redis's clock, never the processes'. Redis reads integers in canonical form only, an optional - then digits not starting with 0, so an increment of a value such as +5, 007 or " 5" fails with cache.ErrNotInteger, and one whose result wouldn't fit an int64 with cache.ErrOverflow, changing nothing.

Each call returns once its context ends, even on a single node, where by default the client has no socket timeout, with an error matching its context's: at the deadline when the context has one, and on cancellation when it has none. A call on a context with both ends at the deadline, even if it's cancelled earlier, since it runs on the caller's goroutine bounded by go-redis, which spares the hot path a goroutine per call. An error reply Redis did send, such as OOM or READONLY, comes back as it is. A write abandoned on cancellation may still reach Redis afterwards. The ping when the store opens returns the same way, failing startup with an error matching the start context's.

#### Flush

Flush deletes the service's cache keys only: it SCANs every primary, each of a cluster's, for prefix/cache/* and UNLINKs what it finds in batches. Other services' keys and the service's own locks stay, where FLUSHDB would free every lease sharing the Redis. It never blocks Redis, but it walks the whole keyspace of every primary, so it's slow on a large one: keep it for operators, not request paths.

#### Give the cache a Redis of its own

Every cache key has a lifetime, so a Redis kept for the cache can run maxmemory-policy volatile-lru: when it fills, Redis evicts the least recently used values and the cache loads them again. Never put the cache on the Redis holding redislock's leases: that one must never evict ([redislock's README](../redislock/README.md) says why), and the cache's values would crowd it. On a Redis with noeviction, a full Redis fails every Put, Add and counter write, while Remember and Flexible still return loaded values uncached and count the failed writes.
