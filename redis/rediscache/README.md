# redis/rediscache

A [cache](../../cache/README.md) store that keeps values in Redis, on a single node, a Sentinel setup or a cluster, so a service's processes sharing one Redis share one cache. Each value lives under a key named by a required prefix, a fixed /cache/ segment and the cache key, so services sharing one Redis never read each other's values, and a service's cache keys never meet its [redislock](../redislock/README.md) leases under the same prefix. Values expire by Redis's own key expiry.

## Configuration

The redis section sits in a cache instance's entry, `cache.<name>.redis`, for each instance whose store resolves to redis: set the instance's `store: redis` wherever cache lists more than one store. It's the section below, named in the app's store sections as a Config marked `validate:"-"`. Each instance validates its section when it opens, and only when a cache uses it, reporting each problem under `cache.<name>.redis.`, such as `cache.<name>.redis.key_prefix`: a staged instance never fails startup until a cache uses it, and an instance whose store resolves to another store never has its redis section checked. The one check made on every instance resolving to redis, used or not, is that no two share a non-empty key_prefix, which fails startup with ErrDuplicateKeyPrefix naming both, since their keys and flushes would collide on a shared server.

| Field | Type | Description |
|-------|------|-------------|
| key_prefix | string | Namespaces the service's values: a value lives under the key prefix/cache/key. Required, and limited to letters, digits, -, _ and the dot, so no service's prefix and cache key can make another's key; anything else fails with ErrInvalidKeyPrefix. Give every service sharing a Redis its own; the same prefix as the service's redislock section is fine: a lease lives under prefix:name, and a lock name can't hold the slash, so no lease shares a key with a value or falls in a flush. |
| client | redisclient.Config | The Redis client the store keeps its values through, built at redisclient's default developer settings, so its timeouts and connection lifetimes are redisclient's defaults. See [redis/redisclient](../redisclient/README.md) for its fields; its problems are reported under cache.(instance).redis.client. |

```yaml
cache:
  shared:
    store: redis
    redis:
      key_prefix: billing
      client:
        addrs: [cache-redis:6379]
        password: file:///var/run/secrets/redis/password
  limiter:
    store: redis
    redis:
      key_prefix: billing-limits
      client:
        addrs: [limiter-redis:6379]
```

Upgrading to 0.4.0: cache 0.6.0 keys its config by instance, so move each `cache.redis.<name>` section to `cache.<name>.redis`, declare each instance in code with cache.ProvideInstance, and set `cache.<name>.store: redis` wherever cache lists more than one store. Configs is gone: name the redis section in the app's store sections, beside cache's own, and give cache the whole config through cache.ProvideConfig. Problems are reported under `cache.<name>.redis.` rather than `redis.<name>.`. The client section's connect_timeout, read_timeout, write_timeout, pool.conn_max_lifetime and pool.conn_max_idle_time, which redisclient 0.3.0 moved to its Settings, have no home here: the store's client runs at redisclient's defaults. Remove them from config files, where they now fail at load as unknown keys, and from the environment, where a stale variable is ignored without a word. Instance names, New's included, are lowercase letters, digits, - and _ only, as cache requires.

## Exported Members

| Name | Description |
|------|-------------|
| Config | One instance's redis section: KeyPrefix and Client. |
| Config.Validate | Returns every problem, each under its key: a missing key_prefix, an invalid one with ErrInvalidKeyPrefix, and the client's own problems, so one report lists every problem. |
| Module | Registers the redis store with cache, building one Store, by New, per declared instance whose store resolves to redis, from the instance's redis section. Takes a redisclient.Provider from the graph. An instance no cache uses builds no client and reads no file. Fails startup with ErrDuplicateKeyPrefix when two instances resolving to redis share a non-empty key prefix. |
| Store | The redis store, a cache.ManyStore, so it batches. Building it connects to nothing; it validates the Config and builds its client when it opens. |
| New | Returns a Store over its Params. Fails with cache.ErrInvalidName for an empty Name or one holding anything but lowercase letters, digits, - and _, as cache refuses for an instance. |
| Params | New's input, a plain struct filled by hand: the instance's Name, required, lowercase letters, digits, - and _ only, which names its client and keys its problems, its Config, and the redisclient.Provider the store builds its client through, at redisclient's default developer settings. |
| Store.Open | Validates the Config, builds the client, named cache.(instance) after the instance, at redisclient's default developer settings, and pings Redis within the start context, closing the client and failing startup when Redis doesn't answer. Opening again after Close builds a fresh client. |
| Store.Get, Store.Put, Store.CompareAndSwap, Store.Increment, Store.Forget, Store.Flush, Store.GetMany, Store.PutMany | The cache.ManyStore operations, described under Usage. |
| Store.Close | Closes the client Open built. |
| ErrInvalidKeyPrefix | A key_prefix holding a character other than a letter, a digit, -, _ or the dot. Reported under cache.(instance).redis.key_prefix. |
| ErrDuplicateKeyPrefix | Two instances resolving to redis sharing one non-empty key_prefix, checked over every such instance at startup, used or not. Carries the prefix and both instance names. |

## Usage

### Standalone

Build the store with redisclient's Provider and hand it to cache's New as its Store:

```go
store, err := rediscache.New(rediscache.Params{
	Name:     "shared",
	Config:   cfg.Cache["shared"].Stores.Redis,
	Provider: redisclient.NewProvider(redisclient.ProviderParams{Logger: logger}),
})
if err != nil {
	return err
}

c, err := cache.New(cache.Params{Lifecycle: lc, Store: store})
```

### With fx

List the module beside cache's and redisclient's, whose Provider it builds its clients through, name the redis section in the app's store sections, and declare the instances:

```go
type CacheStores struct {
	Redis rediscache.Config `mapstructure:"redis" validate:"-"`
}

type AppConfig struct {
	Cache cache.Config[CacheStores] `mapstructure:"cache"`
}

fx.Options(
	cache.Module,
	rediscache.Module,
	redisclient.Module,
	cache.ProvideInstance("shared"),
	cache.ProvideInstance("limiter"),
	cache.WithSettings(cache.Settings{Default: "shared"}),
	cache.ProvideConfig(func(c AppConfig) cache.Config[CacheStores] { return c.Cache }),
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
