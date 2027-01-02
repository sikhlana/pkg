# cache

Keeps values by key for a lifetime, encoded as JSON, with typed reads, read-through, stale-while-revalidate and counters. Key checks, encoding, lifetimes, shared loads and telemetry are the core's and the same whatever keeps the values; each instance the developer declares by name sits on a store the operator chooses among those the developer lists, which only keeps bytes by key.

## Configuration

The code declares the instances, with ProvideInstance, and lists the stores they may use: ProvideMemory, ProvideDiscard, or a store module such as [redis/rediscache](../redis/rediscache/README.md). cache registers no store of its own accord. Operator config is keyed by instance under the app's cache section: each entry picks its instance's store and holds a section per store, under the store's name. The app's Config type is cache.Config over its own struct of store sections, one field per store it lists besides memory, tagged with the store's name and marked `validate:"-"`; cache's own memory section is always there.

| Field | Type | Description |
|-------|------|-------------|
| instance | InstanceConfig | A declared instance's entry, keyed by the instance's name. A key naming no declared instance fails startup with ErrUndeclared, naming the key and the declared instances, before anything opens. A declared instance with no entry behaves as one whose entry is empty, so an app with only the memory store listed needs no cache config. |
| instance.store | string | The store the instance uses, among those listed: unset, the only one; with several, it's required, and startup fails with ErrChoiceRequired; naming none of them, with ErrUndeclared; with none listed, with ErrNothingDeclared. Each error names the key and the stores. A store registered to serve only pinned instances, such as tiered, isn't among the choices. An instance pinned to a store takes only that store's name, or none, and any other fails startup with ErrPinnedStore. Every declared instance resolves at startup, used or not. |
| instance.memory.max_size | configsize.Bytes | The byte budget of an instance on the memory store, a size such as 128MiB or 134217728, where MB is 10^6 bytes and MiB 2^20, counting each entry's key and value but not the store's overhead per entry, roughly 100 bytes, so small entries use more memory than the budget says. Zero means DefaultMaxSize, 64 MiB. Checked when the instance opens, where a negative budget fails startup under its key; an instance no cache uses is never checked. |
| instance.(store name) | the store's section | The instance's section for each store the app's struct names, such as instance.redis for rediscache. Only the section of the store the instance resolves to is checked, when it opens, so an instance may keep sections for stores it doesn't choose and environments can differ by store alone. A section under a name the app's struct doesn't name fails at load as an unknown key. |

```go
type CacheStores struct {
	Redis rediscache.Config `mapstructure:"redis" validate:"-"`
}

type AppConfig struct {
	Cache cache.Config[CacheStores] `mapstructure:"cache"`
}
```

```yaml
cache:
  sessions:
    store: redis
    redis:
      key_prefix: app
      client:
        addrs: [redis:6379]
  limiter:            # store is required here: memory and redis are both listed
    store: memory
    memory:
      max_size: 64MiB
```

Names, of instances and stores alike, are lowercase letters, digits, - and _, matched exactly; any other fails startup with ErrInvalidName. An instance declared twice fails startup with ErrDuplicateInstance, and a store registered twice with ErrDuplicateStore. memory is cache's own store's name, which ProvideMemory registers; ProvideStore or ProvidePinnedStore under it fails startup with ErrInvalidBuild. Each field of the app's store sections must be keyed by a registered store's name, matched ignoring case as configloader decodes it, so an untagged field named Redis is the redis store's section, and the fields of a struct squashed into it count as its own, or startup fails with ErrUndeclared, naming the field and the registered stores, and typed as that store's section, or it fails with ErrInvalidBuild, naming both types; a listed store with no field builds its instances from zero sections. Every declared instance's store is built at startup, from its entry's section for that store, opening nothing, so a check across a store's instances, such as rediscache's unique key prefixes, fails startup before anything opens. The default cache's instance is the developer's Settings.Default, not operator config.

Upgrading to 0.8.0: the typed calls are methods on the Cache, and the functions are gone. Take the cache out of the arguments and call the method on it: `cache.Get[T](ctx, c, key)` is now `c.Get[T](ctx, key)`, and `cache.Many`, `cache.Pull`, `cache.Update`, `cache.Remember` and `cache.Flexible` change the same way. An app that uses http/httpratelimit upgrades it to 0.4.0 at the same time, since earlier ones call `cache.Update`.

Upgrading to 0.6.0: the operator's cache config is keyed by instance, and instances are declared in code.

1. Declare each instance with `cache.ProvideInstance(name)`, and list `cache.ProvideMemory()` or `cache.ProvideDiscard()` where the built-in memory or discard instance was used: Module no longer registers them, and an app with no store listed fails startup with ErrNothingDeclared.
2. Move each `cache.<driver>.<name>` section to `cache.<name>.<driver>`, `cache.memory.<name>.max_size` to `cache.<name>.memory.max_size`, and set `cache.<name>.store` wherever more than one store is listed. A tiered instance is declared through tieredcache's own declaration, with under and max_ttl in its settings.
3. Move `cache.default` into `cache.Settings.Default`, through `cache.WithSettings`; unset, it's the only declared instance. A leftover `default` key fails at load; remove it from the environment too, such as `MY_SVC_CACHE_DEFAULT`.
4. Change the app's cache section to `cache.Config[S]` over a struct of store sections, and hand it over with `cache.ProvideConfig`.
5. Rename any instance whose name holds a capital or a dot. Match ErrUndeclared where code matched ErrUnknownName, and ErrDuplicateInstance where it matched ErrDuplicateStore for an instance name. Dashboards and alerts that filter on cache.store filter on cache.instance.
6. A store module registers a factory with `cache.ProvideStore` or `cache.ProvidePinnedStore`: ProvideStores and StoreGroup are gone. NewCaches still builds Caches without fx, over NamedStores, its names checked by the same rule.

An app whose commands build different graphs from one shared config file declares, in each graph, every instance the shared config names, or a command whose graph lacks one fails startup.

## Exported Members

| Name | Description |
|------|-------------|
| Config | cache's operator config, generic over the app's struct of store sections: each declared instance's InstanceConfig, by instance name. |
| InstanceConfig | An instance's entry: Store, the store it uses, Memory, its memory section, and Stores, the app's store sections, squashed beside them. |
| MemoryConfig | An instance's memory section: MaxSize. |
| DefaultMaxSize | A memory instance's byte budget when max_size is zero: 64 MiB, a configsize.Bytes. |
| Module | Provides Caches over the declared instances, each on the store its entry resolves to, the DefaultInstance Settings.Default resolves to, and the Cache over it. Registers no store. Checks the cache section's keys, the app's store sections and every instance's store, and builds every instance's store, at startup, opening nothing. |
| Settings | cache's developer settings: Default, the instance the app's default cache uses, resolved like a mode among the declared instances. |
| Settings.Default | The default cache's instance: unset, the only declared one; with several, required (ErrChoiceRequired); naming none of them, ErrUndeclared; with none declared, ErrNothingDeclared. Resolved even when nothing uses the default cache. |
| WithSettings | Supplies the app's Settings to Module. |
| AsSettings | Annotates a Settings value for fx.Supply, or a constructor returning one first for fx.Provide, to provide the app's Settings. Panics on anything else. |
| ProvideInstance | Declares a cache instance by name, so operator config may configure it and Caches hands out a cache over it. Fails startup with ErrInvalidName for a name breaking the rule, and ErrDuplicateInstance for a name declared twice. |
| InstanceOption | Sets how ProvideInstance declares an instance. |
| PinStore | Pins an instance to a store, which it then uses whatever else is listed, with no store key needed; another store in its entry fails startup with ErrPinnedStore, an unregistered pinned store with ErrUndeclared, and an invalid store name, an empty one included, with ErrInvalidName. |
| ProvideConfig | Gives Module the app's Config from a constructor taking anything fx can supply. A constructor returning anything else, or a Config whose store sections aren't a struct, fails startup with ErrInvalidBuild, and so does one whose inputs the app doesn't provide, with fx's error. Without it, every entry is empty. |
| DefaultInstance | The resolved default, which the default Cache is built over: the default's Name, and a nil Store, meaning the declared instance's own. A test double may decorate it, building a new value or changing the one it's given: a non-nil Store makes the default cache a replacement on that store, labelled with Name, which needn't be declared, while named caches and the default's resolution stay as they were; a Name alone, Store nil, makes that declared instance the default. |
| DefaultInstance.Name | The default instance's name. |
| DefaultInstance.Store | A replacement's store, or nil for the declared instance Name names. |
| Caches | Hands out a Cache per declared instance, by name, and owns the instances: each one in use opens once when the app starts, plain before layered, and closes once when it stops, after every cache over it has stopped. Safe for concurrent use. |
| Caches.Cache | Returns the cache over the instance of a name, matched exactly, the same one for every call with the name. Fails with ErrInvalidName for a name breaking the rule, before checking its declaration, ErrUndeclared for an undeclared one, ErrLayeredUnder, or ErrStarted for a new name while the app runs. |
| NewCaches | Returns Caches over the given instances, each with its store, opening nothing until the lifecycle starts, for an app without fx; Module builds its own from the declared instances and listed stores. Fails with ErrInvalidName for a name breaking the rule, and ErrDuplicateInstance for a name given twice. |
| CachesParams | NewCaches' input: the Lifecycle, the Stores as NamedStores, and optional Logger, TracerProvider and MeterProvider. |
| NamedStore | A declared instance's Name and the Store it's on, built but not opened, for NewCaches. |
| Cache | Keeps values by key on one store, opened and closed by Caches or by New's lifecycle hook. Safe for concurrent use. |
| New | Returns a standalone Cache that opens the store, over the one beneath it when the store is Layered, when the app starts, and closes them when the app stops. |
| Params | New's input, a plain struct filled by hand rather than an fx parameter object: Lifecycle, the Store, the Under store beneath a Layered one, and optional Logger, TracerProvider and MeterProvider. |
| Cache.Get | Returns a key's value decoded as a type, reporting false with a nil error when the key holds none. A value that doesn't decode is an error, not a miss. |
| Cache.Many | Returns the values of several keys decoded as a type, by key, missing keys left out; in one call when the store is a ManyStore. Counts one outcome per call: hit when any key held a value. |
| Cache.Pull | Returns a key's value decoded as a type and removes it in one compare-and-swap. Fails with ErrContended when concurrent writes keep winning. |
| Cache.Update | Changes a key's value from its current value, its remaining lifetime and whether it holds one, in one compare-and-swap, writing only when the function asks, and reports whether it wrote. Reads beneath a Layered store. Fails with ErrContended when concurrent writes keep winning. |
| Cache.Remember | Returns a key's value, or calls a loader and stores its result for a lifetime. Concurrent misses in the process share one load, on a context detached from every caller and cancelled once all have left. |
| Cache.Flexible | Returns a key's value, serving it stale after a fresh window while one replica refreshes it in the background, and reading through once its lifetime ends. Fails with ErrInvalidLifetime unless the fresh window is above zero and below the lifetime. |
| Cache.Has | Reports whether a key holds a value. |
| Cache.Put | Stores a value under a key for a lifetime; a lifetime of zero or less removes the key. |
| Cache.PutMany | Stores several values for one lifetime, as Put does, in one call when the store is a ManyStore. |
| Cache.Add | Stores a value only when the key holds none, in one atomic step, and reports whether it did. |
| Cache.Touch | Gives a key a new lifetime, keeping its value, and reports whether it held one. Fails with ErrContended when concurrent writes keep winning. |
| Cache.Increment | Adds an amount, which may be negative, to a counter in one atomic step, keeping its lifetime. Reports a missing key as missing, creating nothing. |
| Cache.IncrementOrAdd | Increments a counter, or creates it at the amount for a lifetime when the key holds none. |
| Cache.Forget | Removes a key. |
| Cache.Flush | Removes every value the store keeps for this service, and no one else's. |
| ProvideStore | Registers a store by name, which an instance not pinned elsewhere may choose. Its constructor, taking anything fx can supply, returns a factory that builds one instance's store from the instance's name and its section, of the store's own section type; the factory runs at startup for every instance resolving to the store. Fails startup with ErrInvalidName, ErrDuplicateStore, or ErrInvalidBuild for a constructor of another shape or the name memory, which ProvideMemory keeps for cache's own store. Takes fx annotations for the constructor's inputs; one that converts or tags the result fails startup. |
| ProvidePinnedStore | Registers a store as ProvideStore does, to serve only the instances pinned to it, such as a layer's; it isn't among a plain instance's choices. |
| ProvideMemory | Registers the memory store, building each instance on it as a Memory over its memory section. |
| ProvideDiscard | Registers the discard store, giving each instance on it a Discard. Its section is an empty struct. |
| Layered | A store that sits on another declared instance, which is opened first, passed to OpenOver, and closed after the layer. The store beneath holds the same keys, values and lifetimes as the layer reports. |
| Layered.Under | Returns the name of the instance beneath, matched exactly. |
| Layered.OpenOver | Opens the layer over the store beneath, in place of Open. An error fails startup. |
| Store | Keeps bytes by key, each with a lifetime on the store's own clock. Building one opens nothing. Its methods are called concurrently, with valid keys and positive lifetimes only. |
| Store.Open | Opens the store, proving it reachable within the start context. An error fails startup. |
| Store.Get | Returns a key's value and the lifetime it has left, or nil when it holds none. |
| Store.Put | Stores a value under a key for a lifetime. |
| Store.CompareAndSwap | Replaces a key's value only when it holds the old one, in one atomic step. A nil old matches only a missing key; a nil value deletes the key, ignoring the lifetime. |
| Store.Increment | Adds an amount to a decimal integer value in one atomic step, keeping its lifetime. Reports a missing key as missing; fails with ErrNotInteger or ErrOverflow, changing nothing. |
| Store.Forget | Removes a key. |
| Store.Flush | Removes every key the store keeps for this service, and no one else's. |
| Store.Close | Releases what Open, or OpenOver, acquired. |
| ManyStore | A Store that reads and writes several keys in one call, used by the Cache when the store has it. |
| ManyStore.GetMany | Returns an Entry per key, in order, with a nil value for a missing key. |
| ManyStore.PutMany | Stores several values for one lifetime. |
| Entry | A value GetMany read, with the lifetime it has left: Value and TTL. |
| Memory | The store ProvideMemory builds for each instance on the memory store: values in the process's memory within a byte budget, excluding roughly 100 bytes of overhead an entry, running nothing in the background. Builds its entries on first use. |
| NewMemory | Returns an empty Memory bounded by a MemoryConfig's budget. |
| Memory.Open | Does nothing. |
| Memory.Get | Returns a key's value and its remaining lifetime, as Store.Get does. |
| Memory.Put | Stores a copy of a value, as Store.Put does. |
| Memory.CompareAndSwap | Swaps a key's value, as Store.CompareAndSwap does. |
| Memory.Increment | Increments a counter, keeping its deadline, as Store.Increment does. |
| Memory.Forget | Removes a key. |
| Memory.Flush | Removes every key. |
| Memory.Close | Empties the Memory. A write racing the stop may survive into the next start. |
| Discard | The store ProvideDiscard gives each instance on the discard store: it keeps nothing. Every read misses and every write succeeds, so Add and IncrementOrAdd report success. |
| Discard.Open | Does nothing. |
| Discard.Get | Reports the key missing. |
| Discard.Put | Keeps nothing. |
| Discard.CompareAndSwap | Keeps nothing and reports success. |
| Discard.Increment | Reports the key missing. |
| Discard.Forget | Does nothing. |
| Discard.Flush | Does nothing. |
| Discard.Close | Does nothing. |
| ErrInvalidName | A store, instance or pinned store name that's empty or holds a character other than a lowercase letter, a digit, - or _, failing startup, or given to Caches.Cache. fxwiring's sentinel, re-exported. |
| ErrUndeclared | A cache key naming no declared instance, an instance's store naming no store it may choose, a Settings.Default naming no declared instance, a store section naming no registered store, a pinned store nobody registered, or a name no instance is declared under, from Caches.Cache or a Layered instance's Under. Carries the key or name and the declared names, sorted; a standalone Cache from New given a Layered store and no Under returns it at start with the name beneath only. fxwiring's sentinel, re-exported. |
| ErrChoiceRequired | An unset store with several stores to choose from, or an unset Settings.Default with several instances declared. fxwiring's sentinel, re-exported. |
| ErrNothingDeclared | An instance with no store to choose from, or no instance declared. fxwiring's sentinel, re-exported. |
| ErrInvalidBuild | A store constructor not returning a factory of an instance's store, a ProvideConfig constructor not returning a Config, or a store section of another type than its store's. Names the types. fxwiring's sentinel, re-exported. |
| ErrDuplicateInstance | An instance declared twice. Carries the name. |
| ErrPinnedStore | A pinned instance whose entry names another store. Carries the instance, the store given and the pinned store. |
| ErrStarted | Caches.Cache for a name not asked for before the app started, until it stops. |
| ErrDuplicateStore | Two stores registered under one name. Carries the name. |
| ErrLayeredUnder | A Layered instance beneath another Layered instance. Carries both names. |
| ErrInvalidKey | A key that is empty, longer than 1024 bytes, or holds the hash sign. The store isn't called. Carries the key. |
| ErrInvalidLifetime | A Flexible fresh window that isn't above zero and below the lifetime. The store isn't called. |
| ErrNotInteger | An increment of a value that isn't a decimal integer in canonical form: an optional minus sign, then 0 alone or digits not starting with 0, with no plus sign and no spaces, as Redis reads them. The value is unchanged. |
| ErrOverflow | An increment whose result wouldn't fit an int64. The value is unchanged. |
| ErrContended | A Touch, Pull, Update or IncrementOrAdd that kept losing to concurrent writes. |
| ErrLoaderPanic | A Remember or Flexible loader that panicked, returned to every caller waiting on it, with nothing stored. Carries the panic's value and stack. |
| ErrNotStarted | A cache operation while the store isn't open, before the app has started or once it has begun to stop. |

## Usage

### Standalone

Build a store and hand it to New:

```go
c, err := cache.New(cache.Params{Lifecycle: lc, Store: cache.NewMemory(cache.MemoryConfig{})})
if err != nil {
	return err
}

if err := lc.Start(ctx); err != nil {
	return err
}

r, err := c.Remember(ctx, "report:monthly:v1", 10*time.Minute, buildReport)
if err == nil {
	fmt.Println(r.Total)
}

return errors.Join(err, lc.Stop(context.WithoutCancel(ctx)))
```

`lc` is an `fx.Lifecycle` you start and stop yourself: starting it opens the store, and stopping it waits for loads and refreshes, then closes the store. In a test, pass `fxtest.NewLifecycle(t)`.

Build Caches over named instances with NewCaches, for a consumer that asks for its cache by name, such as httpratelimit:

```go
caches, err := cache.NewCaches(cache.CachesParams{
	Lifecycle: lc,
	Stores: []cache.NamedStore{
		{Name: "sessions", Store: sessionsStore},
		{Name: "limiter", Store: cache.NewMemory(cache.MemoryConfig{})},
	},
})
if err != nil {
	return err
}

sessions, err := caches.Cache("sessions")
```

Ask for each cache before starting the lifecycle, so its instance opens with it.

### With fx

List the Module, the stores the operator may choose among, the instances, and hand over the app's Config:

```go
fx.Options(
	cache.Module,
	cache.ProvideMemory(),
	rediscache.Module,
	redisclient.Module,
	cache.ProvideInstance("sessions"),
	cache.ProvideInstance("limiter"),
	cache.WithSettings(cache.Settings{Default: "sessions"}),
	cache.ProvideConfig(func(c AppConfig) cache.Config[CacheStores] { return c.Cache }),
)
```

With one instance declared, Settings.Default can stay unset; with only the memory store listed, the instances need no config, and ProvideConfig can go.

Inject the Cache and call its methods. Get, Many and Pull take the type to decode as, and Remember, Flexible and Update infer it from the function they're given:

```go
func (s *Reports) Monthly(ctx context.Context, tenant string) (Report, error) {
	return s.cache.Remember(ctx, "report:monthly:v1:"+tenant, 10*time.Minute, func(ctx context.Context) (Report, error) {
		return s.build(ctx, tenant)
	})
}
```

The Cache is the one over the instance Settings.Default resolves to, which opens when the app starts, once something injects the Cache, so an unreachable store fails startup. An operation before the app starts, or once it has begun to stop, fails with ErrNotStarted.

#### Named caches

A consumer that keeps its values apart from the app's, on another instance, asks Caches for the cache over that instance's name in its own constructor. Asking while the graph is built means the cache opens when the app starts, before the consumer's own hooks run; asking for a new name while the app runs fails with ErrStarted. The name is one the code declares with ProvideInstance, usually beside the consumer:

```go
func NewLimiter(caches *cache.Caches) (*Limiter, error) {
	c, err := caches.Cache("limiter")
	if err != nil {
		return nil, err
	}

	return &Limiter{cache: c}, nil
}
```

Every request for one name returns the same Cache, and the one for the default's name is the app's default cache. A name breaking the name rule fails with ErrInvalidName before its declaration is checked; an undeclared one fails with ErrUndeclared, naming the declared instances. An instance no cache asks for is never opened. An instance shared by several caches, directly or beneath a layer, opens once, before any layer over it, and closes once, after every cache over it has stopped. Two caveats come with sharing: a plain cache over an instance a layer also sits on bypasses the layer, so its writes don't drop the layer's copies and the same key read through both goes stale, so read a key through one cache; and Flush on a shared instance removes every cache's keys in it.

#### Keys and values

A key is a non-empty string of at most 1024 bytes without the hash sign, which the core reserves for the keys it derives; any other fails with ErrInvalidKey without reaching the store. Tenant identity, where a service has tenants, goes into the keys the app builds. Values are encoded with encoding/json and decoded into the type a read asks for. Decoding is lenient: unknown fields are ignored and missing ones left zero, so a struct that changed shape between deploys reads half-filled rather than failing. Put a schema version in the key (report:monthly:v2) when a cached type changes incompatibly, so old values are never read as the new type.

Every value has a lifetime: a write with a lifetime of zero or less stores nothing and removes the key. Counters are kept as decimal integers, so Get with int64 reads them.

#### Read-through

Remember returns the stored value, or calls the loader and stores its result. A stored value that doesn't decode as the type asked for counts as missing. Concurrent misses of one key in the process share one load, whose bytes each caller decodes for itself. The load runs on a context detached from every caller, keeping the values of the caller that started it: a caller that gives up returns its context's error while the load goes on for the rest, and the load's context is cancelled once every caller has left, or when the app stops. A loader that panics fails every caller waiting on it with ErrLoaderPanic, carrying the panic's value and stack, and stores nothing.

Flexible takes a fresh window and a longer lifetime. Within the window it returns the stored value. After it, it returns the value at once and the one replica that claims the refresh for the value's remaining lifetime calls the loader in the background, replacing the value when it succeeds and keeping it when it fails; a failed refresh is logged at warn once per run of refresh failures, and not when the refresh's own window ended it. The refresh isn't cancelled by the end of the request that started it, ends with the value's lifetime, and is cancelled and waited for when the app stops. The claim is given up when the refresh ends, however it ends, and when a read-through stores a new value, so a failed refresh is tried again by the next stale read. Both windows run on the store's own clock, so replicas never compare wall clocks. Flexible keeps a marker under the key's #fresh key and the refresh claim under its #refreshing key.

Read a key with Remember or with Flexible, never both: concurrent misses of one key share one load whichever started it, so the starter decides the lifetime stored and whether the freshness marker is written.

#### Read-modify-write

Update hands its function the key's current value, the lifetime it has left and whether it holds one, and stores the value and lifetime the function returns only if the key is unchanged since it was read; a returned lifetime of zero or less removes the key, and a function that declines to write leaves it untouched. Update reports whether it wrote: removing a key that holds nothing isn't a write. When a concurrent write wins, Update reads again and calls the function again, so the function may run several times: keep it free of side effects, capturing its decision in variables it overwrites on each call:

```go
var allowed bool

_, err := c.Update(ctx, "quota:"+tenant, func(used int, ttl time.Duration, found bool) (int, time.Duration, bool) {
	allowed = used < limit
	if !found {
		ttl = time.Hour
	}

	return used + 1, ttl, allowed
})
```

On a Layered store, Update reads the value and lifetime from the store beneath and writes through the layer, so a copy the layer keeps, which may be stale until its drop arrives, never decides what the function sees, and a stale copy can't make every swap lose until the drop lands.

#### Errors

Every store error reaches the caller, read-through included; nothing turns an error into a miss. One exception: when a read-through's loader succeeds but storing its result fails, the caller gets the loaded value with a nil error, and the failure is counted on cache.write_failures and logged at warn once per run of such failures. Touch, Pull and Update read the value and swap it in one compare-and-swap, retrying from the read up to three times when a concurrent write wins, then failing with ErrContended.

#### Instrumentation

With a trace.TracerProvider or metric.MeterProvider in the graph, cache.operations counts each operation by operation (get, many, pull, update, remember, flexible, has, put, put_many, add, touch, increment, increment_or_add, forget or flush) and outcome (hit, miss, stored, not_stored or error), one per call (a Many call is a hit when any of its keys held a value) and with no key; cache.write_failures counts loaded values the store failed to keep, by operation; and a cache.load span wraps each loader call, carrying the key as cache.key. A cache from Caches adds its instance name as cache.instance to both counters and to its warn logs, so caches over different instances are told apart; a standalone cache from New adds nothing. Store calls aren't traced by the core: a store's client traces its own. Input the core rejects reaches no store and isn't counted. Without them nothing is recorded, and OpenTelemetry's globals are never read.

#### The memory and discard stores

The memory store, listed with ProvideMemory, keeps values in the process within a byte budget, each entry weighing its key plus its value. The budget excludes the store's own overhead, roughly 100 bytes an entry, so a budget filled with small entries uses several times its size: size it for the values, with headroom for their count. The memory store builds its entries on first use, so an instance no cache uses costs nothing, and closing it empties it, though a write racing the stop may survive into the next start. When the budget is full, otter's eviction policy decides what goes. It runs nothing in the background: expired entries are cleared by later writes. It caches within one process only, so on a deployment with several replicas list a shared store too and choose it per instance. Each instance on the memory store has a budget of its own, from its memory section. The discard store, listed with ProvideDiscard, keeps nothing, for turning caching off by changing an instance's store.

#### Writing a store

A store keeps bytes only: keys, encoding, lifetimes, typed reads, read-through and telemetry are the core's. The core never passes a lifetime of zero or less with a value to store (a compare-and-swap to a nil value deletes, ignoring the lifetime), and builds Add, IncrementOrAdd, Touch, Pull and Update from CompareAndSwap and Increment, so a store implements those two atomically and the rest plainly. Get returns the lifetime a value has left, so a layer copying it never keeps it longer than the store would. Implement ManyStore as well when the backend can batch. A store registers by name with ProvideStore, or ProvidePinnedStore for one serving only the instances pinned to it, with a constructor returning a factory: a func taking an instance's name and its section, of the store's own section type, which the app's struct of store sections names under the store's name, and returning the instance's store:

```go
var Module = fx.Module("rediscache",
	cache.ProvideStore("redis", func(p storeParams) func(string, Config) (cache.Store, error) {
		return func(name string, cfg Config) (cache.Store, error) {
			return New(Params{Name: name, Config: cfg, Provider: p.Provider})
		}
	}),
)
```

The factory runs at startup for every declared instance resolving to the store, used or not, with the zero section when the instance's entry has none, so building a store is cheap and a check across the store's instances can fail startup: the factory keeps its inputs, and Open, called once at each start on an instance some cache uses, validates its own section, builds what it needs and proves the store reachable within the start context; Close releases what Open acquired. A failed Open, or OpenOver, releases what it acquired, since the core doesn't call Close after it. Open may be called again after Close, when the app starts again, and must reopen cleanly. The core starts no new operation once its stop begins, but one already in flight may reach the store during or after Close, and must then never panic or race: an error or a harmless success are both fine.

A store that sits in front of another implements Layered. Under names the instance beneath; the core opens that one first, from the same registrations, and passes it to OpenOver, never calling the layered store's Open. The core owns the instance beneath and closes it after the layer, so the layer's Close never closes it. An undeclared instance beneath fails with ErrUndeclared, and a layered one with ErrLayeredUnder. A layer is usually pinned: its module declares its instances with ProvideInstance and PinStore, and registers its store with ProvidePinnedStore.

Prove the store honours this contract with [testing/cachetest](../testing/cachetest/README.md)'s Conformance, run from the store's own tests: it opens the store for each case, over a fresh memory store when it's layered, and fails the test naming any case it breaks.

#### Differences from Laravel Go

The API follows [Laravel Go's cache](https://laravel.com/go/docs/cache), adapted to this repo's rules:

| Laravel Go | here |
|------------|------|
| cache.Get with the app found through the context | Cache.Get on an injected Cache, since there's no global state |
| Store with lock methods | Store without them: locks live in [lock](../lock/README.md) |
| concurrent Remember misses each load | one load per key per process |
| a debug log line per key read or written | a counter per operation and outcome, and no per-key logs |
| an unbounded memory store | a memory store bounded by bytes |
| RememberForever, tags, Memo, a failover store | left out: every value has a lifetime |

## Test Helpers

[testing/cachetest](../testing/cachetest/README.md) holds two helpers. Conformance runs the store contract against a store, for store authors. Fake is a store that keeps values within the process until a test makes it fail; its Option replaces the DefaultInstance with an undeclared instance of its own on the fake, so it backs the app's default cache, whichever instance that is, while named caches keep their real instances:

```go
fake := cachetest.New(t)

app := fxtest.New(t, appModules, fake.Option(), fx.Populate(&reports))
app.RequireStart()
t.Cleanup(app.RequireStop)

fake.Fail(errors.New("down")) // every store call fails until fake.Fail(nil)
```
