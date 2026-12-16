# cache

Keeps values by key for a lifetime, encoded as JSON, with typed reads, read-through, stale-while-revalidate and counters. Key checks, encoding, lifetimes, shared loads and telemetry are the core's and the same whatever keeps the values; each store instance the operator declares by name only keeps bytes by key.

## Configuration

cache's keys sit in the app's cache section, beside one section per store driver the app registers. Each driver's section declares instances by name, `<driver>.<name>`, and the app's caches are over those instances. memory and discard are built-in instances that need no section; the built-in memory instance's budget is fixed at DefaultMaxSize, 64 MiB.

Upgrading from mode: set default where mode was. `default: memory` and `default: discard` behave as those modes did, except that a configured `memory.max_bytes` no longer exists: it fails to decode once memory is a map of instances. Move it to `memory.<name>.max_size` and set `default: <name>`.

Upgrading to 0.5.0: `memory.<name>.max_bytes` is now `memory.<name>.max_size`, and takes a size such as 128MiB as well as a number of bytes. Rename the key in the config file, where the old one fails startup unless the app allows unknown keys, and its environment variable, such as `MY_SVC_CACHE_MEMORY_LIMITER_MAX_BYTES` to `MY_SVC_CACHE_MEMORY_LIMITER_MAX_SIZE`: a stale variable is ignored without a word, and the instance keeps the budget its file entry, or the app's defaults, gives it.

| Field | Type | Description |
|-------|------|-------------|
| default | string | The name of the instance the app's default cache uses: memory, discard, or one declared under a driver's section. Required: an unset or unknown default fails startup with ErrUnknownName, naming the declared instances, even when nothing uses the default cache. |
| `memory.<name>.max_size` | configsize.Bytes | A further memory instance's byte budget, a size such as 128MiB or 134217728, where MB is 10^6 bytes and MiB 2^20, counting each entry's key and value but not the store's overhead per entry, roughly 100 bytes, so small entries use more memory than the budget says. Zero means DefaultMaxSize, 64 MiB. Checked when the instance opens, where a negative budget fails startup under `memory.<name>.max_size`; an instance no cache uses is never checked. |

Instance names are unique across drivers, the built-in memory and discard included, and are matched ignoring case: the config loader lowercases section keys, so `default: Limiter` finds the instance loaded as limiter. A name holds only letters, digits, -, _ and the dot, though a config section can't give one a dot, since the loader reads it as nesting. A name declared twice fails startup with ErrDuplicateStore, and one with any other character with ErrInvalidName.

The app's cache section embeds Config, squashed, and holds each other driver's map of instances under the driver's name, marked `validate:"-"`. An instance validates its own section when it opens, so an instance no cache uses is never checked, with one exception: rediscache compares key_prefix across every declared redis instance at startup, used or not ([its README](../redis/rediscache/README.md) says why). Two drivers come as modules of their own: [redis/rediscache](../redis/rediscache/README.md), declared under redis, keeps values in Redis shared by a service's processes, and [cache/cachetiered](cachetiered/README.md), declared under tiered, puts an in-process copy in front of another declared instance and keeps replicas' copies in step through broadcast.

```go
type CacheConfig struct {
	cache.Config `mapstructure:",squash"`
}
```

```yaml
cache:
  default: memory
  memory:
    limiter:
      max_size: 128MiB
```

## Exported Members

| Name | Description |
|------|-------------|
| Config | cache's operator config: Default, the instance the app's default cache uses, and Memory, the declared memory instances by name. |
| MemoryConfig | A memory instance's section: MaxSize. |
| DefaultMaxSize | A memory instance's byte budget when max_size is zero: 64 MiB, a configsize.Bytes. |
| Module | Provides Caches over the declared instances and the Cache over the instance Config.Default names, and registers a Memory with the default budget as memory, Discard as discard, and a Memory per entry of Config.Memory. Takes Config from the graph. Fails startup with ErrUnknownName, ErrDuplicateStore, ErrInvalidName or ErrLayeredUnder for a default that names no single instance, or a layered one with no plain instance beneath it, opening nothing. |
| Caches | Hands out a Cache per declared instance, by name, and owns the instances: each one in use opens once when the app starts, plain before layered, and closes once when it stops, after every cache over it has stopped. Safe for concurrent use. |
| Caches.Cache | Returns the cache over the instance of a name, ignoring case, the same one for every call with the name. Fails with ErrUnknownName, ErrLayeredUnder, or ErrStarted for a new name while the app runs. |
| NewCaches | Returns Caches over the registered instances, opening nothing until the app starts. Fails with ErrInvalidName or ErrDuplicateStore. |
| CachesParams | NewCaches' input: Lifecycle, the Stores registered in StoreGroup, and optional Logger, TracerProvider and MeterProvider. |
| Cache | Keeps values by key on one store, opened and closed by Caches or by New's lifecycle hook. Safe for concurrent use. |
| New | Returns a standalone Cache that opens the store, over the one beneath it when the store is Layered, when the app starts, and closes them when the app stops. |
| Params | New's input, a plain struct filled by hand rather than an fx parameter object: Lifecycle, the Store, the Under store beneath a Layered one, and optional Logger, TracerProvider and MeterProvider. |
| Get | Returns a key's value decoded as a type, reporting false with a nil error when the key holds none. A value that doesn't decode is an error, not a miss. |
| Many | Returns the values of several keys decoded as a type, by key, missing keys left out; in one call when the store is a ManyStore. Counts one outcome per call: hit when any key held a value. |
| Pull | Returns a key's value decoded as a type and removes it in one compare-and-swap. Fails with ErrContended when concurrent writes keep winning. |
| Update | Changes a key's value from its current value, its remaining lifetime and whether it holds one, in one compare-and-swap, writing only when the function asks, and reports whether it wrote. Reads beneath a Layered store. Fails with ErrContended when concurrent writes keep winning. |
| Remember | Returns a key's value, or calls a loader and stores its result for a lifetime. Concurrent misses in the process share one load, on a context detached from every caller and cancelled once all have left. |
| Flexible | Returns a key's value, serving it stale after a fresh window while one replica refreshes it in the background, and reading through once its lifetime ends. Fails with ErrInvalidLifetime unless the fresh window is above zero and below the lifetime. |
| Cache.Has | Reports whether a key holds a value. |
| Cache.Put | Stores a value under a key for a lifetime; a lifetime of zero or less removes the key. |
| Cache.PutMany | Stores several values for one lifetime, as Put does, in one call when the store is a ManyStore. |
| Cache.Add | Stores a value only when the key holds none, in one atomic step, and reports whether it did. |
| Cache.Touch | Gives a key a new lifetime, keeping its value, and reports whether it held one. Fails with ErrContended when concurrent writes keep winning. |
| Cache.Increment | Adds an amount, which may be negative, to a counter in one atomic step, keeping its lifetime. Reports a missing key as missing, creating nothing. |
| Cache.IncrementOrAdd | Increments a counter, or creates it at the amount for a lifetime when the key holds none. |
| Cache.Forget | Removes a key. |
| Cache.Flush | Removes every value the store keeps for this service, and no one else's. |
| ProvideStore | Registers the one store a constructor builds from the graph under a fixed instance name. Takes fx annotations for the constructor's inputs; one that converts or tags the result fails startup. |
| ProvideStores | Registers the stores a constructor builds from the graph as a slice of NamedStore, one per declared instance. Takes fx annotations for the constructor's inputs; one that tags the result fails startup. |
| NamedStore | A member of StoreGroup: a store instance and the Name it's declared under. |
| StoreGroup | The fx group tag stores are registered in, as NamedStores. |
| Layered | A store that sits on another declared instance, which is opened first, passed to OpenOver, and closed after the layer. The store beneath holds the same keys, values and lifetimes as the layer reports. |
| Layered.Under | Returns the name of the instance beneath, matched ignoring case. |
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
| Memory | The store Module registers as memory, and as each declared memory instance: values in the process's memory within a byte budget, excluding roughly 100 bytes of overhead an entry, running nothing in the background. Builds its entries on first use. |
| NewMemory | Returns an empty Memory bounded by a MemoryConfig's budget. |
| Memory.Open | Does nothing. |
| Memory.Get | Returns a key's value and its remaining lifetime, as Store.Get does. |
| Memory.Put | Stores a copy of a value, as Store.Put does. |
| Memory.CompareAndSwap | Swaps a key's value, as Store.CompareAndSwap does. |
| Memory.Increment | Increments a counter, keeping its deadline, as Store.Increment does. |
| Memory.Forget | Removes a key. |
| Memory.Flush | Removes every key. |
| Memory.Close | Empties the Memory. A write racing the stop may survive into the next start. |
| Discard | The store Module registers as discard: it keeps nothing. Every read misses and every write succeeds, so Add and IncrementOrAdd report success. |
| Discard.Open | Does nothing. |
| Discard.Get | Reports the key missing. |
| Discard.Put | Keeps nothing. |
| Discard.CompareAndSwap | Keeps nothing and reports success. |
| Discard.Increment | Reports the key missing. |
| Discard.Forget | Does nothing. |
| Discard.Flush | Does nothing. |
| Discard.Close | Does nothing. |
| ErrUnknownName | A name, empty included, that matches no declared instance, from default, a Layered instance's Under or Caches.Cache. Carries the name, and, from Caches and Module, the declared names, sorted; a standalone Cache from New given a Layered store and no Under returns it at start with the name beneath only. |
| ErrStarted | Caches.Cache for a name not asked for before the app started, until it stops. |
| ErrDuplicateStore | Two instances declared under one name, ignoring case, across every driver. Carries the name. |
| ErrInvalidName | An instance name that is empty or holds a character other than a letter, a digit, -, _ or the dot. Carries the name. |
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

r, err := cache.Remember(ctx, c, "report:monthly:v1", 10*time.Minute, buildReport)
if err == nil {
	fmt.Println(r.Total)
}

return errors.Join(err, lc.Stop(context.WithoutCancel(ctx)))
```

`lc` is an `fx.Lifecycle` you start and stop yourself: starting it opens the store, and stopping it waits for loads and refreshes, then closes the store. In a test, pass `fxtest.NewLifecycle(t)`.

### With fx

List the Module, and the Module of each other driver the operator may declare instances of besides memory, and take Config from the app's config:

```go
fx.Options(
	cache.Module,
	fx.Provide(func(c AppConfig) cache.Config { return c.Cache.Config }),
)
```

Inject the Cache. Typed reads and read-through are package functions, since Go methods can't take type parameters:

```go
func (s *Reports) Monthly(ctx context.Context, tenant string) (Report, error) {
	return cache.Remember(ctx, s.cache, "report:monthly:v1:"+tenant, 10*time.Minute, func(ctx context.Context) (Report, error) {
		return s.build(ctx, tenant)
	})
}
```

The Cache is the one over the instance default names, which opens when the app starts, once something injects the Cache, so an unreachable store fails startup. An operation before the app starts, or once it has begun to stop, fails with ErrNotStarted.

#### Named caches

A consumer that keeps its values apart from the app's, on another instance, asks Caches for the cache over that instance's name in its own constructor. Asking while the graph is built means the cache opens when the app starts, before the consumer's own hooks run; asking for a new name while the app runs fails with ErrStarted. The name usually comes from the consumer's own config:

```go
func NewLimiter(caches *cache.Caches, cfg LimiterConfig) (*Limiter, error) {
	c, err := caches.Cache(cfg.Store)
	if err != nil {
		return nil, err
	}

	return &Limiter{cache: c}, nil
}
```

Every request for one name returns the same Cache, and the one for default's name is the app's default cache. An instance no cache asks for is never opened. An instance shared by several caches, directly or beneath a layer, opens once, before any layer over it, and closes once, after every cache over it has stopped. Two caveats come with sharing: a plain cache over an instance a layer also sits on bypasses the layer, so its writes don't drop the layer's copies and the same key read through both goes stale, so read a key through one cache; and Flush on a shared instance removes every cache's keys in it.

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

_, err := cache.Update(ctx, c, "quota:"+tenant, func(used int, ttl time.Duration, found bool) (int, time.Duration, bool) {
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

With a trace.TracerProvider or metric.MeterProvider in the graph, cache.operations counts each operation by operation (get, many, pull, update, remember, flexible, has, put, put_many, add, touch, increment, increment_or_add, forget or flush) and outcome (hit, miss, stored, not_stored or error), one per call (a Many call is a hit when any of its keys held a value) and with no key; cache.write_failures counts loaded values the store failed to keep, by operation; and a cache.load span wraps each loader call, carrying the key as cache.key. A cache from Caches adds its instance name as cache.store to both counters and to its warn logs, so caches over different instances are told apart; a standalone cache from New adds nothing. Store calls aren't traced by the core: a store's client traces its own. Input the core rejects reaches no store and isn't counted. Without them nothing is recorded, and OpenTelemetry's globals are never read.

#### Built-in stores

The memory store keeps values in the process within a byte budget, each entry weighing its key plus its value. The budget excludes the store's own overhead, roughly 100 bytes an entry, so a budget filled with small entries uses several times its size: size it for the values, with headroom for their count. The memory store builds its entries on first use, so an instance no cache uses costs nothing, and closing it empties it, though a write racing the stop may survive into the next start. When the budget is full, otter's eviction policy decides what goes. It runs nothing in the background: expired entries are cleared by later writes. It caches within one process only, which is one reason default has no default. Declare further memory instances under `memory.<name>` for budgets of their own. The discard store keeps nothing, for turning caching off without changing code.

#### Writing a store

A store keeps bytes only: keys, encoding, lifetimes, typed reads, read-through and telemetry are the core's. The core never passes a lifetime of zero or less with a value to store (a compare-and-swap to a nil value deletes, ignoring the lifetime), and builds Add, IncrementOrAdd, Touch, Pull and Update from CompareAndSwap and Increment, so a store implements those two atomically and the rest plainly. Get returns the lifetime a value has left, so a layer copying it never keeps it longer than the store would. Implement ManyStore as well when the backend can batch. A driver whose instances the operator declares registers one store per entry of its section with ProvideStores, each a NamedStore under the entry's name; a single fixed-name store registers with ProvideStore. Every registered store is built, so building one is cheap: its constructor only keeps its inputs, and Open, called once at each start on an instance some cache uses, validates its own section, reporting each problem under `<driver>.<name>.`, builds what it needs and proves the store reachable within the start context; Close releases what Open acquired. A failed Open, or OpenOver, releases what it acquired, since the core doesn't call Close after it. Open may be called again after Close, when the app starts again, and must reopen cleanly. The core starts no new operation once its stop begins, but one already in flight may reach the store during or after Close, and must then never panic or race: an error or a harmless success are both fine.

A store that sits in front of another implements Layered. Under names the instance beneath; the core opens that one first, from the same registrations, and passes it to OpenOver, never calling the layered store's Open. The core owns the instance beneath and closes it after the layer, so the layer's Close never closes it. An unknown instance beneath fails with ErrUnknownName, and a layered one with ErrLayeredUnder.

Prove the store honours this contract with [testing/cachetest](../testing/cachetest/README.md)'s Conformance, run from the store's own tests: it opens the store for each case, over a fresh memory store when it's layered, and fails the test naming any case it breaks.

#### Differences from Laravel Go

The API follows [Laravel Go's cache](https://laravel.com/go/docs/cache), adapted to this repo's rules:

| Laravel Go | here |
|------------|------|
| cache.Get with the app found through the context | cache.Get with an injected Cache, since there's no global state |
| Store with lock methods | Store without them: locks live in [lock](../lock/README.md) |
| concurrent Remember misses each load | one load per key per process |
| a debug log line per key read or written | a counter per operation and outcome, and no per-key logs |
| an unbounded memory store | a memory store bounded by bytes |
| RememberForever, tags, Memo, a failover store | left out: every value has a lifetime |

## Test Helpers

[testing/cachetest](../testing/cachetest/README.md) holds two helpers. Conformance runs the store contract against a store, for store authors. Fake is a store that keeps values within the process until a test makes it fail; its Option registers it with ProvideStore and decorates Config's default to name it, so it replaces whichever instance the app's default cache uses:

```go
fake := cachetest.New(t)

app := fxtest.New(t, appModules, fake.Option(), fx.Populate(&reports))
app.RequireStart()
t.Cleanup(app.RequireStop)

fake.Fail(errors.New("down")) // every store call fails until fake.Fail(nil)
```
