# testing/cachetest

Test helpers for [cache](../../cache/README.md): a conformance suite that proves a store honours cache's store contract, for store authors, and a fake store that lets an app's tests make the store fail.

## Configuration

None. The helpers take no settings: under fx the fake replaces whichever store the app's own cache config selects.

## Exported Members

| Name | Description |
|------|-------------|
| Conformance | Runs cache's store contract against a connector as subtests, one per case, so a failure names the case. Each subtest opens the connector, over a fresh cache.Memory when it's cache.Layered, closes its store when the subtest ends, and uses fresh random keys. Opening, Close and every store call must return within 5s without error or panic, opening must return a store, and its context ends when it returns. Each call of open must return a store whose Flush removes only the keys written through it. |
| New | Returns a Fake for a test, holding no values and failing nothing. |
| Fake | A cache connector for app tests, and its own cache.Store: it keeps values within the process, as cache.Memory does, until a test makes the store fail. Safe for concurrent use. |
| Fake.Option | Returns an fx option that registers the fake with cache.ProvideConnector and decorates cache.Config to select it, so it replaces whichever store the app's mode selects. |
| Fake.Fail | Makes every Get, Put, CompareAndSwap, Increment, Forget and Flush fail with an error, changing nothing; nil makes them work again. Open and Close never fail. |
| Fake.Open | Returns the fake. |
| Fake.Get | Reads a key as cache.Memory.Get does, unless Fail set an error. |
| Fake.Put | Stores a value as cache.Memory.Put does, unless Fail set an error. |
| Fake.CompareAndSwap | Swaps a value as cache.Memory.CompareAndSwap does, unless Fail set an error. |
| Fake.Increment | Adds to a counter as cache.Memory.Increment does, unless Fail set an error. |
| Fake.Forget | Removes a key, unless Fail set an error. |
| Fake.Flush | Removes every key, unless Fail set an error. |
| Fake.Close | Does nothing: the values stay. |

## Usage

### Standalone

A store's own tests run the suite against it, opening a fresh connector for each case. Each call of open must return a store whose Flush removes only the keys written through it: over a backend shared across calls or with other tests, give each call a namespace of its own, here a fresh key prefix. The flush case opens a second store with open, puts a key in each, flushes the first and checks the second's key survives, so a store whose Flush empties the whole backend fails it:

```go
func TestConformance(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Postgres")
	}

	db := openTestDB(t)

	cachetest.Conformance(t, func(*testing.T) cache.Connector {
		return &pgConnector{prefix: rand.Text(), db: db}
	})
}
```

The suite checks that:

- a stored value reads back with the lifetime it has left, and a put replaces the value and its lifetime;
- a missing key reads as missing;
- a value expires after its lifetime;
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
- increment reads 0 and -5, and fails with cache.ErrNotInteger for a value that isn't a decimal integer (abc, 1.5), and with cache.ErrOverflow for a result that wouldn't fit an int64, changing nothing. Check in the store's own tests that it also refuses the forms outside cache.Store's canonical form, such as +5, 007 and a leading space;
- a call with a cancelled context returns within a second;
- flush removes the store's keys and leaves those of a second store opened with open.

Cases that wait for a value to expire use lifetimes of 300ms and poll for up to 10s, so a store that adds latency passes; a value must read back until its lifetime, timed from before its write was sent, has passed. A lifetime a store reports must be no more than the value was stored for and more than 10s under it, so a lifetime read in the wrong unit fails. Expire values on the store's own clock (a Redis TTL, a database's now()), never a clock compared across processes. Lifetimes have millisecond precision: keep a value for its lifetime to the millisecond and report what remains to the millisecond, so a store with whole-second expiry doesn't meet the contract. A cache.Layered connector is opened with OpenOver over a fresh cache.Memory, as cache opens it over the store beneath, and that store is closed after the layer's. Opening gets a context that ends as soon as it returns, as an app's start context does, so a store must not keep it for its calls. Close may run while a call the cancelled-context case left behind, blocked on its ended context, is still in flight, so a Close that waits for calls in flight must not wait on that one. Subtests run one after another and finish before Conformance returns.

The fake works without fx too, as the connector handed to cache.New:

```go
fake := cachetest.New(t)
lc := fxtest.NewLifecycle(t)

c, err := cache.New(cache.Params{Lifecycle: lc, Connector: fake})
require.NoError(t, err)
lc.RequireStart()
t.Cleanup(lc.RequireStop)
```

### With fx

List the fake's Option beside the app's modules. It registers the fake as a connector and decorates cache.Config to select it, so the app's own config, whatever mode it names, stays as it is:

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

fx allows one decoration of a type per scope: an app decorating cache.Config itself puts either decoration in an fx.Module. A decoration applies to its scope and beneath, so list Option at or above the scope listing cache.Module.
