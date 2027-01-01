# testing/cachetest

Test helpers for [cache](../../cache/README.md): a conformance suite that proves a store honours cache's store contract, for store authors, and a fake store that lets an app's tests make the store fail.

## Configuration

None. The helpers take no settings: under fx the fake backs the app's default cache, in place of the instance the app's cache settings resolve as default, without the app's config or settings changing.

## Exported Members

| Name | Description |
|------|-------------|
| Conformance | Runs cache's store contract against a store as subtests, one per case, so a failure names the case. Each subtest opens the store open returns, which must not be nil, over a fresh cache.Memory when it's cache.Layered, closes it when the subtest ends, and uses fresh random keys. Opening, Close and every store call must return within 5s without error or panic, and the opening context ends when opening returns. Each call of open must return a store of its own whose Flush removes only the keys written through it. |
| New | Returns a Fake for a test, holding no values and failing nothing. |
| Fake | A cache.Store for app tests: it keeps values within the process, and across the app's stops, unlike cache.Memory, until a test makes the store fail. Safe for concurrent use. |
| Fake.Option | Returns an fx option that decorates cache.DefaultInstance to an instance of the fake's own, declared nowhere, on the fake, so the default Cache keeps its values in the fake. The fake is registered as no store, so the declared instances, how the default resolves and each instance's store stay as they were, and caches asked for by name, the resolved default's included, keep their real instances. |
| Fake.Fail | Makes every Get, Put, CompareAndSwap, Increment, Forget and Flush fail with an error, changing nothing; nil makes them work again. Open and Close never fail. |
| Fake.Open | Does nothing: the fake is ready once built. |
| Fake.Get | Reads a key as cache.Memory.Get does, unless Fail set an error. |
| Fake.Put | Stores a value as cache.Memory.Put does, unless Fail set an error. |
| Fake.CompareAndSwap | Swaps a value as cache.Memory.CompareAndSwap does, unless Fail set an error. |
| Fake.Increment | Adds to a counter as cache.Memory.Increment does, unless Fail set an error. |
| Fake.Forget | Removes a key, unless Fail set an error. |
| Fake.Flush | Removes every key, unless Fail set an error. |
| Fake.Close | Does nothing: the values stay. |

## Usage

### Standalone

A store's own tests run the suite against it, building and opening a fresh store for each case. Each call of open must return a store whose Flush removes only the keys written through it: over a backend shared across calls or with other tests, give each call a namespace of its own, here a fresh key prefix. The flush case opens a second store with open, puts a key in each, flushes the first and checks the second's key survives, so a store whose Flush empties the whole backend fails it, and so does open returning the same store twice. For a layered store the case doesn't check what a flush does to the store beneath, since each opened layer sits on a fresh memory store of its own:

```go
func TestConformance(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Postgres")
	}

	db := openTestDB(t)

	cachetest.Conformance(t, func(*testing.T) cache.Store {
		return &pgStore{prefix: rand.Text(), db: db}
	})
}
```

The suite checks that:

- a stored value reads back with the lifetime it has left, and a put replaces the value and its lifetime;
- a missing key reads as missing;
- a value expires once its lifetime has passed, and never reads back with no lifetime left;
- forget removes one key, and forgetting a missing key succeeds;
- batched reads and writes match single ones, when the store is a cache.ManyStore;
- keys are independent;
- compare-and-swap writes only when the key holds the old value, a nil old matching only a missing key;
- compare-and-swap to a nil value deletes the key;
- callers racing to swap one key give exactly one winner;
- concurrent increments each see a value of their own and add up;
- increment takes negative amounts;
- increment keeps the key's lifetime;
- increment of a missing key reports it missing and creates nothing;
- increment reads 0, -5 and 2^53, returning the exact result past the integers a float64 holds, and fails with cache.ErrNotInteger for a value that isn't a decimal integer (abc, 1.5), and with cache.ErrOverflow for a result that wouldn't fit an int64, changing nothing. Check in the store's own tests that it also refuses the forms outside cache.Store's canonical form, such as +5, 007 and a leading space;
- a call with a cancelled context returns within a second;
- flush removes the store's keys and leaves those of a second store opened with open;
- a store opened, closed and opened again reads back a value put after reopening, as when an app starts again.

Cases that wait for a value to expire use lifetimes of 300ms and poll. A value must read back until its lifetime, timed from before its write was sent, has passed, and a read sent over 500ms after its lifetime, timed from when its write returned, must find it missing, so a store that adds latency passes and one that serves expired values until a sweep deletes them fails. A read that fails as the value expires, as one fetching the value and its lifetime in two commands can, fails the case too. A lifetime a store reports must be no more than the value was stored for and more than 10s under it, so a lifetime read in the wrong unit fails. Expire values on the store's own clock (a Redis TTL, a database's now()), never a clock compared across processes. Lifetimes have millisecond precision: keep a value for its lifetime to the millisecond and report what remains to the millisecond, so a store with whole-second expiry doesn't meet the contract. A cache.Layered store is opened with OpenOver over a fresh cache.Memory, opened first, as cache opens it over the store beneath, and that store is closed after the layer. Opening gets a context that ends as soon as it returns, as an app's start context does, so a store must not keep it for its calls. Close may run while a call the cancelled-context case left behind, blocked on its ended context, is still in flight, so a Close that waits for calls in flight must not wait on that one. Subtests run one after another and finish before Conformance returns.

The fake works without fx too, as the store handed to cache.New:

```go
fake := cachetest.New(t)
lc := fxtest.NewLifecycle(t)

c, err := cache.New(cache.Params{Lifecycle: lc, Store: fake})
require.NoError(t, err)
lc.RequireStart()
t.Cleanup(lc.RequireStop)
```

### With fx

List the fake's Option beside the app's modules. It decorates cache.DefaultInstance to an instance of its own on the fake, declared nowhere, so the app's config and settings, whatever default they resolve, stay as they are. Only the default Cache moves onto the fake: the instance the settings resolve as default stays reachable by its own name, and a cache asked for by name keeps its real instance:

```go
func TestReportServedWhenCached(t *testing.T) {
	fake := cachetest.New(t)

	var reports *Reports

	app := fxtest.New(t, appModules, fake.Option(), fx.Populate(&reports))
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	_, err := reports.Monthly(t.Context(), "acme")
	require.NoError(t, err)

	value, _, err := fake.Get(t.Context(), "report:monthly:v1:acme")
	require.NoError(t, err)
	assert.NotNil(t, value)
}
```

Make the store fail to test the app's error paths:

```go
errDown := errors.New("store down")
fake.Fail(errDown)

_, err := reports.Monthly(t.Context(), "acme")
require.ErrorIs(t, err, errDown)
```

**The fake covers only the default cache.** Every declared instance still resolves its store as the app's config says, and every store is still built at startup, so with several stores listed a test's config still sets each declared instance's store, and every section in the app's store sections still needs its store's module listed, or startup fails as it would in production.

To fake a named cache too, register another Fake as a store and name it as that instance's store in the test config, here through an app whose modules give cache its config with `cache.ProvideConfig(func(c AppConfig) cache.Config[CacheStores] { return c.Cache })`. The store is then a choice for every plain instance, so the config sets each one's store:

```go
limits := cachetest.New(t)

app := fxtest.New(t, appModules, fake.Option(),
	cache.ProvideStore("limits", func() func(string, struct{}) cache.Store {
		return func(string, struct{}) cache.Store { return limits }
	}),
	fx.Supply(AppConfig{Cache: cache.Config[CacheStores]{
		"sessions": {Store: "memory"},
		"limiter":  {Store: "limits"},
	}}),
	fx.Populate(&reports))
```

fx allows one decoration of a type per scope: an app decorating cache.DefaultInstance itself puts either decoration in an fx.Module. A decoration applies to its scope and beneath, so list Option at or above the scope listing cache.Module.
