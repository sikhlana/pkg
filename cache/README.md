# cache

Keeps values by key for a lifetime, encoded as JSON, with typed reads, read-through, stale-while-revalidate and counters. Key checks, encoding, lifetimes, shared loads and telemetry are the core's and the same whatever keeps the values; a store the operator selects by name only keeps bytes by key.

## Configuration

cache's keys sit in the app's cache section, beside one section per store the app registers.

| Field | Type | Description |
|-------|------|-------------|
| mode | string | The name of the store that keeps the values: memory, discard, or one registered with ProvideStore. Required: an unset or unknown mode fails startup, naming the registered stores. |
| memory.max_bytes | int64 | The memory store's byte budget, counting each entry's key and value but not the store's overhead per entry, roughly 100 bytes, so small entries use more memory than the budget says. Zero means DefaultMaxBytes, 64 MiB. Checked only when mode is memory, where a negative budget fails validation; in any other mode it's ignored. |

The app's cache section embeds Config, squashed, and holds each other store's section under the store's name, marked `validate:"-"`. A store validates its own section when it opens, so a section the mode doesn't select is never checked. Two stores come as modules of their own: [redis/rediscache](../redis/rediscache/README.md), registered as redis, keeps values in Redis shared by a service's processes, and [cache/cachetiered](cachetiered/README.md), registered as tiered, puts an in-process copy in front of another registered store and keeps replicas' copies in step through broadcast.

```go
type CacheConfig struct {
	cache.Config `mapstructure:",squash"`
}
```

```yaml
cache:
  mode: memory
  memory:
    max_bytes: 134217728
```

## Exported Members

| Name | Description |
|------|-------------|
| Config | cache's operator config: mode, and the memory store's section. |
| Config.Validate | Checks the memory section, reporting each problem under memory., such as memory.max_bytes, only when mode is memory. |
| MemoryConfig | The memory store's section: MaxBytes. |
| DefaultMaxBytes | The memory store's byte budget when max_bytes is zero: 64 MiB. |
| Module | Provides one Cache over the store Config.Mode selects, and registers a Memory within the memory section's budget as memory, and Discard as discard. Takes Config from the graph. Fails startup with ErrUnknownMode, ErrDuplicateStore or ErrLayeredUnder for a mode that selects no single store, or a layered one with no plain store beneath it, opening nothing. |
| Cache | Keeps values by key on the selected store, which it opens when the app starts and closes when the app stops. Safe for concurrent use. |
| New | Returns a Cache that opens the store, over the one beneath it when the store is Layered, when the app starts, and closes them when the app stops. |
| Params | New's input: Lifecycle, the selected Store, the Under store beneath a Layered one, and optional Logger, TracerProvider and MeterProvider. |
| Get | Returns a key's value decoded as a type, reporting false with a nil error when the key holds none. A value that doesn't decode is an error, not a miss. |
| Many | Returns the values of several keys decoded as a type, by key, missing keys left out; in one call when the store is a ManyStore. Counts one outcome per call: hit when any key held a value. |
| Pull | Returns a key's value decoded as a type and removes it in one compare-and-swap. Fails with ErrContended when concurrent writes keep winning. |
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
| ProvideStore | Registers the store a constructor builds from the graph under a name, for mode to select. Takes fx annotations for the constructor's inputs; one that converts or tags the result fails startup. |
| StoreGroup | The fx group tag stores are registered in. |
| Layered | A store that sits on another registered store, which the Cache opens first, passes to OpenOver, and closes after the layer. |
| Layered.Under | Returns the name of the store beneath. |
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
| Memory | The store Module registers as memory: values in the process's memory within a byte budget, excluding roughly 100 bytes of overhead an entry, running nothing in the background. Builds its entries on first use. |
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
| ErrUnknownMode | mode names no registered store, or is empty, or a Layered store's Under names none. Carries the mode and the registered names. |
| ErrDuplicateStore | Two stores registered under one name. Carries the name. |
| ErrInvalidName | A store name that is empty or holds a character other than a letter, a digit, -, _ or the dot. Carries the name. |
| ErrLayeredUnder | A Layered store beneath another Layered store. Carries both names. |
| ErrInvalidKey | A key that is empty, longer than 1024 bytes, or holds the hash sign. The store isn't called. Carries the key. |
| ErrInvalidLifetime | A Flexible fresh window that isn't above zero and below the lifetime. The store isn't called. |
| ErrNotInteger | An increment of a value that isn't a decimal integer in canonical form: an optional minus sign, then 0 alone or digits not starting with 0, with no plus sign and no spaces, as Redis reads them. The value is unchanged. |
| ErrOverflow | An increment whose result wouldn't fit an int64. The value is unchanged. |
| ErrContended | A Touch, Pull or IncrementOrAdd that kept losing to concurrent writes. |
| ErrLoaderPanic | A Remember or Flexible loader that panicked, returned to every caller waiting on it, with nothing stored. Carries the panic's value and stack. |
| ErrNotStarted | A cache operation while the store isn't open, before the app has started or once it has begun to stop. |

## Usage

### Standalone

Build the store the operator's mode names, and hand it to New:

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

List the Module, and the Module of any other store the operator may select besides memory and discard, and take Config from the app's config:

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

The selected store opens when the app starts, once something injects the Cache, so an unreachable store fails startup. An operation before the app starts, or once it has begun to stop, fails with ErrNotStarted.

#### Keys and values

A key is a non-empty string of at most 1024 bytes without the hash sign, which the core reserves for the keys it derives; any other fails with ErrInvalidKey without reaching the store. Tenant identity, where a service has tenants, goes into the keys the app builds. Values are encoded with encoding/json and decoded into the type a read asks for. Decoding is lenient: unknown fields are ignored and missing ones left zero, so a struct that changed shape between deploys reads half-filled rather than failing. Put a schema version in the key (report:monthly:v2) when a cached type changes incompatibly, so old values are never read as the new type.

Every value has a lifetime: a write with a lifetime of zero or less stores nothing and removes the key. Counters are kept as decimal integers, so Get with int64 reads them.

#### Read-through

Remember returns the stored value, or calls the loader and stores its result. A stored value that doesn't decode as the type asked for counts as missing. Concurrent misses of one key in the process share one load, whose bytes each caller decodes for itself. The load runs on a context detached from every caller, keeping the values of the caller that started it: a caller that gives up returns its context's error while the load goes on for the rest, and the load's context is cancelled once every caller has left, or when the app stops. A loader that panics fails every caller waiting on it with ErrLoaderPanic, carrying the panic's value and stack, and stores nothing.

Flexible takes a fresh window and a longer lifetime. Within the window it returns the stored value. After it, it returns the value at once and the one replica that claims the refresh for the value's remaining lifetime calls the loader in the background, replacing the value when it succeeds and keeping it when it fails; a failed refresh is logged at warn once per run of refresh failures, and not when the refresh's own window ended it. The refresh isn't cancelled by the end of the request that started it, ends with the value's lifetime, and is cancelled and waited for when the app stops. The claim is given up when the refresh ends, however it ends, and when a read-through stores a new value, so a failed refresh is tried again by the next stale read. Both windows run on the store's own clock, so replicas never compare wall clocks. Flexible keeps a marker under the key's #fresh key and the refresh claim under its #refreshing key.

Read a key with Remember or with Flexible, never both: concurrent misses of one key share one load whichever started it, so the starter decides the lifetime stored and whether the freshness marker is written.

#### Errors

Every store error reaches the caller, read-through included; nothing turns an error into a miss. One exception: when a read-through's loader succeeds but storing its result fails, the caller gets the loaded value with a nil error, and the failure is counted on cache.write_failures and logged at warn once per run of such failures. Touch and Pull read the value and swap it in one compare-and-swap, retrying from the read up to three times when a concurrent write wins, then failing with ErrContended.

#### Instrumentation

With a trace.TracerProvider or metric.MeterProvider in the graph, cache.operations counts each operation by operation (get, many, pull, remember, flexible, has, put, put_many, add, touch, increment, increment_or_add, forget or flush) and outcome (hit, miss, stored, not_stored or error), one per call (a Many call is a hit when any of its keys held a value) and with no key; cache.write_failures counts loaded values the store failed to keep, by operation; and a cache.load span wraps each loader call, carrying the key as cache.key. Store calls aren't traced by the core: a store's client traces its own. Input the core rejects reaches no store and isn't counted. Without them nothing is recorded, and OpenTelemetry's globals are never read.

#### Built-in stores

The memory store keeps values in the process within a byte budget, each entry weighing its key plus its value. The budget excludes the store's own overhead, roughly 100 bytes an entry, so a budget filled with small entries uses several times its size: size it for the values, with headroom for their count. The memory store builds its entries on first use, so it costs nothing in any other mode, and closing it empties it, though a write racing the stop may survive into the next start. When the budget is full, otter's eviction policy decides what goes. It runs nothing in the background: expired entries are cleared by later writes. It caches within one process only, which is one reason mode has no default. The discard store keeps nothing, for turning caching off without changing code.

#### Writing a store

A store keeps bytes only: keys, encoding, lifetimes, typed reads, read-through and telemetry are the core's. The core never passes a lifetime of zero or less with a value to store (a compare-and-swap to a nil value deletes, ignoring the lifetime), and builds Add, IncrementOrAdd, Touch and Pull from CompareAndSwap and Increment, so a store implements those two atomically and the rest plainly. Get returns the lifetime a value has left, so a layer copying it never keeps it longer than the store would. Implement ManyStore as well when the backend can batch. Register the store under a name for mode to select. Every registered store is built, so building one is cheap: its constructor only keeps its inputs, and Open, called at each start on the selected store, validates its own section, reporting each problem under the store's name, builds what it needs and proves the store reachable within the start context; Close releases what Open acquired. A failed Open, or OpenOver, releases what it acquired, since the core doesn't call Close after it. Open may be called again after Close, when the app starts again, and must reopen cleanly. The core starts no new operation once its stop begins, but one already in flight may reach the store during or after Close, and must then never panic or race: an error or a harmless success are both fine.

A store that sits in front of another implements Layered. Under names the store beneath; the core opens that one first, from the same registrations, and passes it to OpenOver, never calling the layered store's Open. The core owns the store beneath and closes it after the layer, so the layer's Close never closes it. An unknown store beneath fails startup with ErrUnknownMode, and a layered one with ErrLayeredUnder.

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

[testing/cachetest](../testing/cachetest/README.md) holds two helpers. Conformance runs the store contract against a store, for store authors. Fake is a store that keeps values within the process until a test makes it fail; its Option registers it with ProvideStore and decorates Config to select it, so it replaces whichever store the app's mode selects:

```go
fake := cachetest.New(t)

app := fxtest.New(t, appModules, fake.Option(), fx.Populate(&reports))
app.RequireStart()
t.Cleanup(app.RequireStop)

fake.Fail(errors.New("down")) // every store call fails until fake.Fail(nil)
```
