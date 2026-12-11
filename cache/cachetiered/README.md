# cache/cachetiered

A layered [cache](../README.md) store: a bounded in-process copy (L1) in front of another registered store (L2), such as [redis/rediscache](../../redis/rediscache/README.md), so most reads skip the network. Every change broadcasts, through [broadcast](../../broadcast/README.md), a drop of the key it touched to the service's other replicas, which drop their copies.

## Configuration

The store's section sits under tiered in the app's cache section, beside cache's own mode and L2's section, and is marked `validate:"-"` there. It's read only when mode is tiered.

| Field | Type | Description |
|-------|------|-------------|
| under | string | The mode of the registered store L1 sits in front of, its L2, such as redis. Unset or unknown, it fails startup with cache.ErrUnknownMode, and a layered one, such as tiered itself, with cache.ErrLayeredUnder. |
| max_bytes | int64 | Bounds the keys and values L1 keeps, in bytes, as cache's memory section does. Zero or less means cache.DefaultMaxBytes, 64 MiB. |
| max_ttl | duration | Caps how long L1 keeps a copy, and so how long a copy whose drop was lost stays stale. Zero or less means DefaultMaxTTL, 30s. |

```yaml
cache:
  mode: tiered
  tiered:
    under: redis
    max_bytes: 33554432
    max_ttl: 10s
  redis:
    key_prefix: billing
    client:
      addrs: [cache-redis:6379]
```

## Exported Members

| Name | Description |
|------|-------------|
| Config | The store's section: Under, MaxBytes and MaxTTL. |
| DefaultMaxTTL | The copy cap when MaxTTL is zero or less: 30s. |
| Topic | The broadcast topic drops travel on, cachetiered. broadcast's backends already keep one service's topics apart from another's. |
| Module | Registers the store, built by New, as tiered for cache's mode to select, and its drop subscriber with broadcast. Takes Config and a broadcast.Sender from the graph. Registered but not selected, it opens nothing and drops nothing. |
| Store | The tiered store, a cache.Layered and cache.ManyStore one: L1 over L2. Building it opens nothing. Safe for concurrent use. |
| New | Returns a Store over its Params. Fails when the failed-drop counter can't be created. |
| Params | New's input: Config, the broadcast.Sender drops go through, and an optional MeterProvider and Logger. |
| Store.Under | Returns Config.Under, the mode of the store beneath, which cache opens first. |
| Store.OpenOver | Opens the store with an empty L1 over the store cache opened beneath it, and makes it the store drops from other replicas reach. Opening again after Close starts over with an empty L1. |
| Store.Open | Fails with ErrOpenedAlone: cache opens a layered store with OpenOver. |
| Store.Get, Store.GetMany, Store.Put, Store.PutMany, Store.CompareAndSwap, Store.Increment, Store.Forget, Store.Flush | The cache.ManyStore operations: reads check L1, then L2, copying an L2 hit into L1; changes reach L2 before L1 and broadcast a drop, batching on L2 when L2 does. |
| Store.Close | Stops drops from other replicas reaching the store and waits for its own drops in flight. It never closes L2, which cache owns. |
| Store.Subscriber | The subscriber of Topic that drops the open store's copies of the keys other replicas changed, skipping the process's own broadcasts. Module registers it; an app building the store by hand registers it with broadcast itself. |
| ErrOpenedAlone | Returned by Store.Open: the tiered store only opens over another store. |

## Usage

### Standalone

Build the store over a broadcast.Sender, hand it to cache's New as its Store with L2's store as Under, and register its subscriber with broadcast's Receiver:

```go
tiered, err := cachetiered.New(cachetiered.Params{
	Config: cachetiered.Config{Under: "redis"},
	Sender: broadcaster,
	Logger: logger,
})
if err != nil {
	return err
}

c, err := cache.New(cache.Params{
	Lifecycle: lc,
	Store:     tiered,
	Under: rediscache.New(rediscache.Params{
		Config:   cfg.Cache.Redis,
		Provider: redisclient.NewProvider(redisclient.ProviderParams{Logger: logger}),
	}),
})

// Pass tiered.Subscriber() among the subscribers of broadcast's Receiver.
```

### With fx

List the module beside cache's, L2's, and broadcast's Module, and list broadcast's ProvideRunner in every command that caches, so drops from the other replicas reach it:

```go
type CacheConfig struct {
	cache.Config `mapstructure:",squash"`

	Tiered cachetiered.Config `mapstructure:"tiered" validate:"-"`
	Redis  rediscache.Config  `mapstructure:"redis" validate:"-"`
}

fx.Options(
	cache.Module,
	cachetiered.Module,
	rediscache.Module,
	redisclient.Module,
	broadcast.Module,
	broadcast.ProvideRunner(),
	fx.Provide(func(c AppConfig) cache.Config { return c.Cache.Config }),
	fx.Provide(func(c AppConfig) cachetiered.Config { return c.Cache.Tiered }),
	fx.Provide(func(c AppConfig) rediscache.Config { return c.Cache.Redis }),
)
```

The module registers its subscriber whenever it's listed, so broadcast's Module must be listed too, even while mode selects another store; the subscriber drops nothing until a tiered store opens.

#### Reads, writes and drops

- A read checks L1, then L2, and copies an L2 hit into L1 for the shorter of max_ttl and the lifetime the value has left in L2, so a copy never outlives its value; a copy reports the lifetime its value has left, as L2 would.
- A write or a removal reaches L2 first, then drops the key's copy from L1, and then broadcasts a drop of its key; a batch broadcasts one drop of all its keys. The next read copies the value back from L2, so two writers in one process can never leave L1 holding the value whose L2 write came first. A write L2 fails drops the copies too, since L2 may or may not hold it.
- Compare-and-swap, behind Add, Touch and Pull, and increment run on L2 alone, so they stay atomic across replicas, and drop the key's copy. Each broadcasts a drop only when it may have written: a swap that swapped, an increment that found its counter, or an error that leaves the outcome unknown. A swap that didn't swap, an increment of a missing key, and one refused with cache.ErrNotInteger or cache.ErrOverflow change nothing and broadcast nothing.
- A flush flushes L2, clears L1 and broadcasts a drop of every key.
- A drop is broadcast on a context of its own, bounded by 5s, so a request whose context ends once L2 accepted its change still tells the other replicas.
- A replica skips its own broadcasts, having brought its L1 in step already.

#### How stale a copy can be

broadcast delivers at most once. A drop lost in transit, or a broadcast that fails after L2 accepted the change, leaves the other replicas' copies stale for up to max_ttl. A failed broadcast never fails the change, since L2 has it: it's counted on cache.tiered.drop_failures, when the app has a MeterProvider, and logged at warn once per run of failures. Keep max_ttl as short as the service's tolerance for stale reads; the 30s default suits values that may lag a change by that much.

#### What each write costs

Every write, removal, and swap or increment that writes costs one broadcast publish on top of L2's own call. A rate limiter counting every request pays that per request for no benefit, since its counters never come from L1: point it at L2's mode directly, with a cache of its own, rather than at tiered.
