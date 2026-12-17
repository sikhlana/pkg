# redis/redislock

A [lock](../../lock/README.md) store that keeps leases in Redis, on a single node, a Sentinel setup or a cluster. Each lock lives under a key named by a required prefix and the lock name, so services sharing one Redis never contend for each other's names, and expires by Redis's own key expiry.

## Configuration

The store's section sits under redis in the app's lock section, beside lock's own mode, and is marked `validate:"-"` there. The store validates it when it opens, and only when mode is redis, reporting each problem under redis., such as redis.key_prefix: a staged section never fails startup until mode selects it.

| Field | Type | Description |
|-------|------|-------------|
| key_prefix | string | Namespaces the service's locks: a lock lives under the key prefix:name. Required, and limited to letters, digits, -, _ and the dot, so no service's prefix and lock name can make another's key; anything else fails with ErrInvalidKeyPrefix. Give every service sharing a Redis its own. |
| client | redisclient.Config | The Redis client the store keeps its leases through, built at redisclient's default developer settings, so its timeouts and connection lifetimes are redisclient's defaults. See [redis/redisclient](../redisclient/README.md) for its fields; its problems are reported under redis.client. |

```yaml
lock:
  mode: redis
  redis:
    key_prefix: billing
    client:
      addrs: [redis:6379]
      password: file:///var/run/secrets/redis/password
```

Upgrading to 0.3.0: the client section's connect_timeout, read_timeout, write_timeout, pool.conn_max_lifetime and pool.conn_max_idle_time, which redisclient 0.3.0 moved to its Settings, have no home here: the store's client runs at redisclient's defaults. Remove them from config files, where they now fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_LOCK_REDIS_CLIENT_READ_TIMEOUT`: a stale variable is ignored without a word. lock 0.4.0 registers no local store, so with redislock the only store listed an unset mode selects redis, and an app that also locks within the process lists `lock.ProvideLocal()` and sets mode.

## Exported Members

| Name | Description |
|------|-------------|
| Config | The store's section: KeyPrefix and Client. |
| Config.Validate | Returns every problem, each under its key: a missing key_prefix, an invalid one with ErrInvalidKeyPrefix, and the client's own problems, so one report lists every problem. |
| Module | Registers the store, built by New, as redis for lock's mode to select, or for an unset mode to resolve to when it's the only store registered. Takes Config and a redisclient.Provider from the graph. |
| Store | The redis store, a lock.Store. Building it connects to nothing; it validates the Config and builds its client when it opens. |
| New | Returns a Store over its Params. |
| Params | New's input: Config and the redisclient.Provider the store builds its client through, at redisclient's default developer settings. |
| Store.Open | Validates the Config, builds the client, named lock, at redisclient's default developer settings, and pings Redis within the start context, closing the client and failing startup when Redis doesn't answer. Opening again after Close builds a fresh client. |
| Store.Acquire, Store.Refresh, Store.Release | The lock.Store operations, each one Lua script on the lock's key. |
| Store.Close | Closes the client Open built. |
| ErrInvalidKeyPrefix | A key_prefix holding a character other than a letter, a digit, -, _ or the dot. Reported under redis.key_prefix. |
| ErrNoAnswer | An acquire, refresh or release whose context reached its deadline before Redis answered, beside go-redis's own error where there is one. A refresh's or release's also matches context.DeadlineExceeded; an acquire's never does, so lock tells a Redis that didn't answer from a busy name. |

## Usage

### Standalone

Build the store with redisclient's Provider and hand it to lock's New as its Store:

```go
l, err := lock.New(lock.Params{
	Lifecycle: lc,
	Store: redislock.New(redislock.Params{
		Config:   cfg.Lock.Redis,
		Provider: redisclient.NewProvider(redisclient.ProviderParams{Logger: logger}),
	}),
})
```

### With fx

List the module beside lock's and redisclient's, whose Provider it builds its client through, and take its Config from the app's lock section:

```go
type LockConfig struct {
	lock.Config `mapstructure:",squash"`

	Redis redislock.Config `mapstructure:"redis" validate:"-"`
}

fx.Options(
	lock.Module,
	redislock.Module,
	redisclient.Module,
	fx.Provide(func(c AppConfig) lock.Config { return c.Lock.Config }),
	fx.Provide(func(c AppConfig) redislock.Config { return c.Lock.Redis }),
)
```

The client is built when the Locker's store opens, as the app starts, with redisclient's tracing when the app has a TracerProvider, and closed when the app stops. An unreachable Redis fails startup within the start timeout.

#### Keys, scripts and topologies

Acquire, refresh and release are each one Lua script, run through EVALSHA with an EVAL fallback, that reads and writes the lock's key alone: acquire sets it when it's absent or already the owner's, refresh resets its expiry and release deletes it only while it holds the owner. Every script touches one key, so a cluster routes it to the node owning that key's slot, and it works the same on a single node, behind Sentinel and on a cluster. A lease's TTL is rounded up to whole milliseconds, Redis's finest expiry, so a lease never ends before its TTL, and expiry follows Redis's clock, never the processes'. Each call returns once its context ends, by deadline or cancellation, even on a single node, where by default the client has no socket timeout, and so does the ping when the store opens, failing startup with an error matching the start context's. A cancelled call's error matches its context's. A call that reaches its deadline without an answer, or with a timeout, fails with ErrNoAnswer, beside go-redis's own error where there is one; an error reply Redis did send, such as OOM or READONLY, comes back as it is, and so does go-redis's own timeout error when the client's read timeout, redisclient's default of 30s on a cluster or a Sentinel-managed primary, ends the call before the context does. A refresh's or release's ErrNoAnswer also matches context.DeadlineExceeded, as other stores' calls do. An acquire's never does, so lock reports a Redis that didn't answer within an Acquire's wait as ErrNotAcquired carrying ErrNoAnswer, not as a bare busy name. A call abandoned either way may still reach Redis afterwards, which lock treats as an unknown outcome: an acquire abandoned when its context is cancelled before any deadline can land after lock's own release, leaving the name held until its TTL ends with no handle believing it holds it. Mutual exclusion is never broken: no second owner can take a name while that lease lasts.

#### Run it on a Redis that never evicts

Redis eviction frees held locks: every volatile-* maxmemory-policy evicts keys with a TTL, which every lock key has, and allkeys-* evicts anything. Run the store on a Redis with maxmemory-policy noeviction, or on one of its own, never on a cache's Redis.

#### Failover

Redis replicates asynchronously. When a primary fails over before a just-taken lock reached its replica, the new primary doesn't have it and a second owner can take the name. The store doesn't guard against that: it's a lease lock on one Redis, not Redlock across several. Size the TTL and protect a resource that must never see two writers with a check of its own, as lock's README says under What a lease guarantees.
