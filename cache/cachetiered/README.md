# cache/cachetiered

A layered [cache](../README.md) store: a bounded in-process copy (L1) in front of another declared instance (L2), such as a [redis/rediscache](../../redis/rediscache/README.md) instance, so most reads skip the network. Every change broadcasts, through [broadcast](../../broadcast/README.md), a drop of the key it touched, naming the instance beneath, to the service's other replicas, whose layers over that instance drop their copies.

## Configuration

The tiered section sits in the app's cache section, beside cache's own default and L2's section, and declares instances by name: each entry, `tiered.<name>`, is a store of its own, with the fields below. The section is marked `validate:"-"` there. An instance is read only when a cache uses it, directly or as the default.

Upgrading from mode: move the old `tiered` section under an instance name, `tiered.<name>`, set its under to the name of the instance beneath (`redis.<name>`'s name), and set cache's `default: <name>` where mode was tiered.

Upgrading to 0.4.0: `tiered.<name>.max_bytes` is now `tiered.<name>.max_size`, and takes a size such as 32MiB as well as a number of bytes. Rename the key in the config file, where the old one fails startup unless the app allows unknown keys, and its environment variable, such as `MY_SVC_CACHE_TIERED_APP_MAX_BYTES` to `MY_SVC_CACHE_TIERED_APP_MAX_SIZE`: a stale variable is ignored without a word, so L1 takes the max_size the file entry or the app's defaults give it, or 64 MiB when neither does.

| Field | Type | Description |
|-------|------|-------------|
| under | string | The name of the declared instance L1 sits in front of, its L2, such as a redis instance, matched ignoring case. Unset or unknown, it fails startup with cache.ErrUnknownName, and a layered one, such as another tiered instance, with cache.ErrLayeredUnder, once a cache uses this instance. |
| max_size | configsize.Bytes | Bounds the keys and values L1 keeps, a size such as 32MiB or 33554432, where MB is 10^6 bytes and MiB 2^20, as cache's memory section does. Zero or less means cache.DefaultMaxSize, 64 MiB. |
| max_ttl | duration | Caps how long L1 keeps a copy, and so how long a copy whose drop was lost stays stale. Zero or less means DefaultMaxTTL, 30s. |

```yaml
cache:
  default: app
  tiered:
    app:
      under: shared
      max_size: 32MiB
      max_ttl: 10s
  redis:
    shared:
      key_prefix: billing
      client:
        addrs: [cache-redis:6379]
```

## Exported Members

| Name | Description |
|------|-------------|
| Config | One instance's section: Under, MaxSize and MaxTTL. |
| Configs | The tiered section: one Config per instance, by instance name. The app provides it from its cache config. |
| DefaultMaxTTL | The copy cap when MaxTTL is zero or less: 30s. |
| Topic | The broadcast topic drops travel on, cachetiered. broadcast's backends already keep one service's topics apart from another's. |
| Module | Registers one store, built by New, per entry of Configs, under the entry's name, for cache's caches to use by name, and one drop subscriber with broadcast, which hands a drop to every open tiered instance over the instance it names, or to every one when it names none. Takes Configs and a broadcast.Sender from the graph. An instance no cache uses opens nothing and drops nothing. |
| Store | The tiered store, a cache.Layered and cache.ManyStore one: L1 over L2. Building it opens nothing. Safe for concurrent use. |
| New | Returns a Store over its Params. Fails with cache.ErrInvalidName for an empty or invalid Name, and when the failed-drop counter can't be created. |
| Params | New's input, a plain struct filled by hand: the instance's Name, required, letters, digits, -, _ and the dot only, which its failed-drop count and warn log carry as cache.store, its Config, the broadcast.Sender drops go through, and an optional MeterProvider and Logger. |
| Store.Under | Returns Config.Under, the name of the instance beneath, which cache opens first. |
| Store.OpenOver | Opens the store with an empty L1 over the instance cache opened beneath it, and makes it one of the layers drops naming that instance, or none, reach. Opening again after Close starts over with an empty L1. |
| Store.Open | Fails with ErrOpenedAlone: cache opens a layered store with OpenOver. |
| Store.Get, Store.GetMany, Store.Put, Store.PutMany, Store.CompareAndSwap, Store.Increment, Store.Forget, Store.Flush | The cache.ManyStore operations: reads check L1, then L2, copying an L2 hit into L1; changes reach L2 before L1 and broadcast a drop, batching on L2 when L2 does. |
| Store.Close | Stops drops from other replicas reaching the store and waits for its own drops in flight. It never closes L2, which cache owns. |
| Store.Subscriber | The subscriber of Topic that drops the open store's copies of the keys other replicas changed, skipping the process's own broadcasts, when a drop names the store's instance beneath, ignoring case, or none. Module registers one subscriber for every instance; an app building the store by hand registers this one with broadcast itself, and two stores built by hand over one instance in a process don't drop each other's copies. |
| ErrOpenedAlone | Returned by Store.Open: the tiered store only opens over another store. |

## Usage

### Standalone

Build the store over a broadcast.Sender, hand it to cache's New as its Store with L2's store as Under, and register its subscriber with broadcast's Receiver:

```go
tiered, err := cachetiered.New(cachetiered.Params{
	Name:   "app",
	Config: cachetiered.Config{Under: "shared"},
	Sender: broadcaster,
	Logger: logger,
})
if err != nil {
	return err
}

shared, err := rediscache.New(rediscache.Params{
	Name:     "shared",
	Config:   cfg.Cache.Redis["shared"],
	Provider: redisclient.NewProvider(redisclient.ProviderParams{Logger: logger}),
})
if err != nil {
	return err
}

c, err := cache.New(cache.Params{Lifecycle: lc, Store: tiered, Under: shared})

// Pass tiered.Subscriber() among the subscribers of broadcast's Receiver.
```

A store built by hand keeps only its own copies in step with other replicas: two built by hand over the same instance in one process don't drop each other's copies. List the Module for sibling layers that stay in step.

### With fx

List the module beside cache's, L2's, and broadcast's Module, and list broadcast's ProvideRunner in every command that caches, so drops from the other replicas reach it:

```go
type CacheConfig struct {
	cache.Config `mapstructure:",squash"`

	Tiered cachetiered.Configs `mapstructure:"tiered" validate:"-"`
	Redis  rediscache.Configs  `mapstructure:"redis" validate:"-"`
}

fx.Options(
	cache.Module,
	cachetiered.Module,
	rediscache.Module,
	redisclient.Module,
	broadcast.Module,
	broadcast.ProvideRunner(),
	fx.Provide(func(c AppConfig) cache.Config { return c.Cache.Config }),
	fx.Provide(func(c AppConfig) cachetiered.Configs { return c.Cache.Tiered }),
	fx.Provide(func(c AppConfig) rediscache.Configs { return c.Cache.Redis }),
)
```

The module registers its subscriber whenever it's listed, so broadcast's Module must be listed too, even while no cache uses a tiered instance; the subscriber drops nothing until a tiered instance opens.

#### Reads, writes and drops

- A read checks L1, then L2, and copies an L2 hit into L1 for the shorter of max_ttl and the lifetime the value has left in L2, so a copy never outlives its value; a copy reports the lifetime its value has left, as L2 would.
- A write or a removal reaches L2 first, then drops the key's copy from L1, and then broadcasts a drop of its key; a batch broadcasts one drop of all its keys. The next read copies the value back from L2, so two writers in one process can never leave L1 holding the value whose L2 write came first. A write L2 fails drops the copies too, since L2 may or may not hold it.
- Compare-and-swap, behind Add, Touch and Pull, and increment run on L2 alone, so they stay atomic across replicas, and drop the key's copy. Each broadcasts a drop only when it may have written: a swap that swapped, an increment that found its counter, or an error that leaves the outcome unknown. A swap that didn't swap, an increment of a missing key, and one refused with cache.ErrNotInteger or cache.ErrOverflow change nothing and broadcast nothing.
- A flush flushes L2, clears L1 and broadcasts a drop of every key.
- A drop is broadcast on a context of its own, bounded by 5s, so a request whose context ends once L2 accepted its change still tells the other replicas.
- A drop names the instance beneath the tiered instance that changed the key, and reaches every tiered instance over that instance on every replica, so two layers over one instance, such as different L1 budgets over one Redis, stay in step, while layers over other instances keep their copies. A drop naming no instance, from a replica running an earlier version during a rolling deploy, reaches every tiered instance; the extra drops only cost a reload from L2.
- A replica skips its own broadcasts, having brought its L1, and its sibling layers' over the same instance, in step already.

#### How stale a copy can be

broadcast delivers at most once. A drop lost in transit, or a broadcast that fails after L2 accepted the change, leaves the other replicas' copies stale for up to max_ttl. A failed broadcast never fails the change, since L2 has it: it's counted on cache.tiered.drop_failures, when the app has a MeterProvider, and logged at warn once per run of failures, both labelled with the tiered instance's name as cache.store, so failures from several instances count apart. Keep max_ttl as short as the service's tolerance for stale reads; the 30s default suits values that may lag a change by that much.

#### What each write costs

Every write, removal, and swap or increment that writes costs one broadcast publish on top of L2's own call. A rate limiter counting every request pays that per request for no benefit, since its counters never come from L1: point it at L2's instance directly, with a cache of its own, rather than at a tiered instance.
