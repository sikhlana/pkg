# cache/cachetiered

A layered [cache](../README.md) store: a bounded in-process copy (L1) in front of another declared instance (L2), such as a [redis/rediscache](../../redis/rediscache/README.md) instance, so most reads skip the network. Every change broadcasts, through [broadcast](../../broadcast/README.md), a drop of the key it touched, naming the instance beneath, to the service's other replicas, whose layers over that instance drop their copies.

## Configuration

A tiered instance is declared in code with cachetiered.ProvideInstance, pinned to the tiered store, with the instance beneath and the copy cap in its InstanceSettings, which set how stale a copy can get. Its entry under the cache section, `cache.<name>`, needs no store key: one naming tiered is accepted, and one naming any other store fails startup with cache.ErrPinnedStore, naming the instance, the store given and tiered. Its tiered section, `cache.<name>.tiered`, holds max_size alone, named in the app's store sections as a Config marked `validate:"-"`; any other key in it, such as under or max_ttl, fails at load as unknown. An instance is read only when a cache uses it, directly or as the default. The tiered store serves only the instances pinned to it, so listing the module leaves how every other instance's store resolves alone.

| Field | Type | Description |
|-------|------|-------------|
| max_size | configsize.Bytes | Bounds the keys and values L1 keeps, a size such as 32MiB or 33554432, where MB is 10^6 bytes and MiB 2^20, as cache's memory section does. Zero or less means cache.DefaultMaxSize, 64 MiB. |

```yaml
cache:
  app:                 # declared in code as tiered over shared
    tiered:
      max_size: 32MiB
  shared:
    store: redis
    redis:
      key_prefix: billing
      client:
        addrs: [cache-redis:6379]
```

Upgrading to 0.5.0: cache 0.6.0 keys its config by instance, and a tiered instance's under and max_ttl are developer settings. Declare each tiered instance in code with cachetiered.ProvideInstance(name, cachetiered.InstanceSettings{Under, MaxTTL}), taking under and max_ttl from the old `cache.tiered.<name>` entry, and move its max_size to `cache.<name>.tiered.max_size`. Configs is gone: name the tiered section in the app's store sections, beside cache's own, and give cache the whole config through cache.ProvideConfig. cache now matches under, the instance beneath, exactly, and instance names, New's included, are lowercase letters, digits, - and _ only. A tiered instance must be declared through cachetiered.ProvideInstance: one pinned to tiered through cache.ProvideInstance fails startup. broadcast 0.5.0 registers no backend, so list one beside broadcast's Module, such as redisbroadcast's. Remove under and max_ttl from config files, where they now fail at load as unknown keys, and from the environment, where a stale variable is ignored without a word. The drop-failure count and warn log label the instance cache.instance, renamed from cache.store, so dashboards and alerts that filter on cache.store filter on cache.instance.

## Exported Members

| Name | Description |
|------|-------------|
| Config | One tiered instance's section, its MaxSize. |
| InstanceSettings | A tiered instance's developer settings: Under, the declared instance beneath, and MaxTTL, the copy cap. cache matches Under exactly, while drops from other replicas match it ignoring case, so a drop from a replica on an earlier version still lands. Unset, undeclared or itself layered, Under fails startup with cache.ErrUndeclared or cache.ErrLayeredUnder once a cache uses the instance. |
| ProvideInstance | Declares a cache instance pinned to the tiered store with its InstanceSettings. An invalid name fails startup with cache.ErrInvalidName, and a name declared twice, here or through cache.ProvideInstance, with cache.ErrDuplicateInstance. An instance pinned to the tiered store through cache.ProvideInstance instead has no settings and fails startup with cache.ErrUndeclared, naming ProvideInstance. |
| DefaultMaxTTL | The copy cap when MaxTTL is zero or less: 30s. |
| Topic | The broadcast topic drops travel on, cachetiered. broadcast's backends already keep one service's topics apart from another's. |
| Module | Registers the tiered store with cache as a store serving only the instances ProvideInstance pins to it, building one Store, by New, per such instance, and one drop subscriber with broadcast, which hands a drop to every open tiered instance over the instance it names, or to every one when it names none. Takes a broadcast.Sender from the graph. An instance no cache uses opens nothing and drops nothing. |
| Store | The tiered store, a cache.Layered and cache.ManyStore one: L1 over L2. Building it opens nothing. Safe for concurrent use. |
| New | Returns a Store over its Params. Fails with cache.ErrInvalidName for an empty Name or one holding anything but lowercase letters, digits, - and _, as cache refuses for an instance, and when the failed-drop counter can't be created. |
| Params | New's input, a plain struct filled by hand: the instance's Name, required, lowercase letters, digits, - and _ only, which its failed-drop count and warn log carry as cache.instance, its Config, its Settings, the broadcast.Sender drops go through, and an optional MeterProvider and Logger. |
| Store.Under | Returns InstanceSettings.Under, the name of the instance beneath, which cache opens first. |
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
	Name:     "app",
	Settings: cachetiered.InstanceSettings{Under: "shared", MaxTTL: 10 * time.Second},
	Sender:   broadcaster,
	Logger:   logger,
})
if err != nil {
	return err
}

shared, err := rediscache.New(rediscache.Params{
	Name:     "shared",
	Config:   cfg.Cache["shared"].Stores.Redis,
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

List the module beside cache's, L2's, and broadcast's Module with a broadcast backend, such as [redis/redisbroadcast](../../redis/redisbroadcast/README.md) so drops reach the other replicas, or broadcast.ProvideLocal() for a service that runs one replica, declare the tiered instance with its settings, and list broadcast's ProvideRunner in every command that caches, so drops from the other replicas reach it:

```go
type CacheStores struct {
	Tiered cachetiered.Config `mapstructure:"tiered" validate:"-"`
	Redis  rediscache.Config  `mapstructure:"redis" validate:"-"`
}

type AppConfig struct {
	Cache cache.Config[CacheStores] `mapstructure:"cache"`
}

fx.Options(
	cache.Module,
	cachetiered.Module,
	rediscache.Module,
	redisclient.Module,
	broadcast.Module,
	redisbroadcast.Module,
	broadcast.ProvideRunner(),
	cache.ProvideInstance("shared"),
	cachetiered.ProvideInstance("app", cachetiered.InstanceSettings{Under: "shared", MaxTTL: 10 * time.Second}),
	cache.WithSettings(cache.Settings{Default: "app"}),
	cache.ProvideConfig(func(c AppConfig) cache.Config[CacheStores] { return c.Cache }),
	// broadcast's and redisbroadcast's Configs come from the app's broadcast section, as redisbroadcast's README shows.
)
```

The module registers its subscriber whenever it's listed, so broadcast's Module and a broadcast backend must be listed too, even while no cache uses a tiered instance: broadcast 0.5.0 registers no backend itself, and with none listed startup fails with broadcast.ErrNothingDeclared. The subscriber drops nothing until a tiered instance opens.

#### Reads, writes and drops

- A read checks L1, then L2, and copies an L2 hit into L1 for the shorter of MaxTTL and the lifetime the value has left in L2, so a copy never outlives its value; a copy reports the lifetime its value has left, as L2 would.
- A write or a removal reaches L2 first, then drops the key's copy from L1, and then broadcasts a drop of its key; a batch broadcasts one drop of all its keys. The next read copies the value back from L2, so two writers in one process can never leave L1 holding the value whose L2 write came first. A write L2 fails drops the copies too, since L2 may or may not hold it.
- Compare-and-swap, behind Add, Touch and Pull, and increment run on L2 alone, so they stay atomic across replicas, and drop the key's copy. Each broadcasts a drop only when it may have written: a swap that swapped, an increment that found its counter, or an error that leaves the outcome unknown. A swap that didn't swap, an increment of a missing key, and one refused with cache.ErrNotInteger or cache.ErrOverflow change nothing and broadcast nothing.
- A flush flushes L2, clears L1 and broadcasts a drop of every key.
- A drop is broadcast on a context of its own, bounded by 5s, so a request whose context ends once L2 accepted its change still tells the other replicas.
- A drop names the instance beneath the tiered instance that changed the key, and reaches every tiered instance over that instance on every replica, so two layers over one instance, such as different L1 budgets over one Redis, stay in step, while layers over other instances keep their copies. A drop naming no instance, from a replica running an earlier version during a rolling deploy, reaches every tiered instance; the extra drops only cost a reload from L2.
- A replica skips its own broadcasts, having brought its L1, and its sibling layers' over the same instance, in step already.

#### How stale a copy can be

broadcast delivers at most once. A drop lost in transit, or a broadcast that fails after L2 accepted the change, leaves the other replicas' copies stale for up to MaxTTL. A failed broadcast never fails the change, since L2 has it: it's counted on cache.tiered.drop_failures, when the app has a MeterProvider, and logged at warn once per run of failures, both labelled with the tiered instance's name as cache.instance, so failures from several instances count apart. Keep MaxTTL as short as the service's tolerance for stale reads; the 30s default suits values that may lag a change by that much.

#### What each write costs

Every write, removal, and swap or increment that writes costs one broadcast publish on top of L2's own call. A rate limiter counting every request pays that per request for no benefit, since its counters never come from L1: point it at L2's instance directly, with a cache of its own, rather than at a tiered instance.
