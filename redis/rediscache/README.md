# redis/rediscache

A [cache](../../cache/README.md) store that keeps values in Redis, on a single node, a Sentinel setup or a cluster, so a service's processes sharing one Redis share one cache. Each value lives under a key named by a required prefix, a fixed /cache/ segment and the cache key, so services sharing one Redis never read each other's values, and a service's cache keys never meet its [redislock](../redislock/README.md) leases under the same prefix. Values expire by Redis's own key expiry.

## Configuration

The redis section sits in the app's cache section, beside cache's own default, and declares instances by name: each entry, `redis.<name>`, is a store of its own with its own Redis client, and is the section below. The section is marked `validate:"-"` there. Each instance validates its entry when it opens, and only when a cache uses it, reporting each problem under `redis.<name>.`, such as `redis.<name>.key_prefix`: a staged instance never fails startup until a cache uses it. The one check made on every instance, used or not, is that no two share a non-empty key_prefix, which fails startup with ErrDuplicateKeyPrefix naming both, since their keys and flushes would collide on a shared server.

Upgrading from mode: move the old `redis` section under an instance name, `redis.<name>`, and set cache's `default: <name>` where mode was redis.

| Field | Type | Description |
|-------|------|-------------|
| key_prefix | string | Namespaces the service's values: a value lives under the key prefix/cache/key. Required, and limited to letters, digits, -, _ and the dot, so no service's prefix and cache key can make another's key; anything else fails with ErrInvalidKeyPrefix. Give every service sharing a Redis its own; the same prefix as the service's redislock section is fine: a lease lives under prefix:name, and a lock name can't hold the slash, so no lease shares a key with a value or falls in a flush. |
| client | redisclient.Config | The Redis client the store keeps its values through. See [redis/redisclient](../redisclient/README.md) for its fields; its problems are reported under `redis.<name>.client`. |

```yaml
cache:
  default: shared
  redis:
    shared:
      key_prefix: billing
      client:
        addrs: [cache-redis:6379]
        password: file:///var/run/secrets/redis/password
    limiter:
      key_prefix: billing-limits
      client:
        addrs: [limiter-redis:6379]
```

## Exported Members

| Name | Description |
|------|-------------|
| Config | One instance's section: KeyPrefix and Client. |
| Configs | The redis section: one Config per instance, by instance name. The app provides it from its cache config. |
| Config.Validate | Returns every problem, each under its key: a missing key_prefix, an invalid one with ErrInvalidKeyPrefix, and the client's own problems. When the store opens, a failed validate tag in the client's settings never hides the prefix's problem: one report lists every problem. |
| Module | Registers one store, built by New, per entry of Configs, under the entry's name, for cache's caches to use by name. Takes Configs and a redisclient.Provider from the graph. An instance no cache uses builds no client and reads no file. Fails startup with ErrDuplicateKeyPrefix when two instances share a non-empty key prefix. |
| Store | The redis store, a cache.ManyStore, so it batches. Building it connects to nothing; it validates the Config and builds its client when it opens. |
| New | Returns a Store over its Params. Fails with cache.ErrInvalidName for an empty or invalid Name. |
| Params | New's input, a plain struct filled by hand: the instance's Name, required, letters, digits, -, _ and the dot only, which names its client and keys its problems, its Config, and the redisclient.Provider the store builds its client through. |
| Store.Open | Validates the Config, builds the client, named `cache.<name>` after the instance, and pings Redis within the start context, closing the client and failing startup when Redis doesn't answer. Opening again after Close builds a fresh client. |
| Store.Get, Store.Put, Store.CompareAndSwap, Store.Increment, Store.Forget, Store.Flush, Store.GetMany, Store.PutMany | The cache.ManyStore operations, described under Usage. |
| Store.Close | Closes the client Open built. |
| ErrInvalidKeyPrefix | A key_prefix holding a character other than a letter, a digit, -, _ or the dot. Reported under `redis.<name>.key_prefix`. |
| ErrDuplicateKeyPrefix | Two instances sharing one non-empty key_prefix, checked over every instance at startup, used or not. Carries the prefix and both instance names. |

## Usage

### Standalone

Build the store with redisclient's Provider and hand it to cache's New as its Store:

```go
store, err := rediscache.New(rediscache.Params{
	Name:     "shared",
	Config:   cfg.Cache.Redis["shared"],
	Provider: redisclient.NewProvider(redisclient.ProviderParams{Logger: logger}),
})
if err != nil {
	return err
}

c, err := cache.New(cache.Params{Lifecycle: lc, Store: store})
```

### With fx

List the module beside cache's and redisclient's, whose Provider it builds its clients through, and take its Configs from the app's cache section:

```go
type CacheConfig struct {
	cache.Config `mapstructure:",squash"`

	Redis rediscache.Configs `mapstructure:"redis" validate:"-"`
}

fx.Options(
	cache.Module,
	rediscache.Module,
	redisclient.Module,
	fx.Provide(func(c AppConfig) cache.Config { return c.Cache.Config }),
	fx.Provide(func(c AppConfig) rediscache.Configs { return c.Cache.Redis }),
)
```

An instance's client, named `cache.<name>` so its logs, spans and pool metrics tell instances apart, is built when a cache over the instance opens, as the app starts, with redisclient's tracing when the app has a TracerProvider, and closed when the app stops. An unreachable Redis fails startup within the start timeout.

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
