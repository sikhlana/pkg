# testing/locktest

Test helpers for [lock](../../lock/README.md): a conformance suite that proves a store honours lock's store contract, for store authors, and a fake store that lets an app's tests hold a name for another owner or make the store fail.

## Configuration

None. The helpers take no settings: under fx the fake replaces whichever store the app's own lock config selects.

## Exported Members

| Name | Description |
|------|-------------|
| Conformance | Runs lock's store contract against a store as subtests, one per case, so a failure names the case. Each subtest opens the store open returns, which must not be nil, closes it when the subtest ends, and uses fresh random names and owners. Every call whose context hasn't ended, Open and Close included, must return within 5s without error or panic, Open's context ends when Open returns, and Close may run while a call the cancelled-context case left behind is still in flight. |
| New | Returns a Fake belonging to a test, holding no names and failing nothing. |
| Fake | A lock.Store for app tests: it locks within the process, as lock.Local does, until a test holds a name or makes the store fail. Safe for concurrent use. |
| Fake.Option | Returns an fx option that registers the fake with lock.ProvideStore and decorates lock.Config to select it, so it replaces whichever store the app's mode selects. |
| Fake.Hold | Marks a name as held by another owner, taking it from any holder, so every acquire of it reports not acquired and a holder's refresh reports the lease lost, until Free. A name lock would reject fails the test. |
| Fake.Free | Ends a hold Hold made on a name. Does nothing to a name that isn't held that way. |
| Fake.Fail | Makes every Acquire, Refresh and Release fail with an error, changing nothing; nil makes them work again. Open and Close never fail. |
| Fake.Open | Does nothing: the fake is ready once built. |
| Fake.Acquire | Takes a name as lock.Store.Acquire does, unless the name is held or Fail set an error. |
| Fake.Refresh | Resets a name's lease as lock.Store.Refresh does, unless Fail set an error. |
| Fake.Release | Frees a name as lock.Store.Release does, unless Fail set an error. |
| Fake.Close | Does nothing: the leases and holds stay. |

## Usage

### Standalone

A store's own tests run the suite against it, building and opening a fresh store for each case; pgStore is the sketch from lock's Writing a store. The stores may share a database with other tests, since every case uses names of its own:

```go
func TestConformance(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Postgres")
	}

	db := openTestDB(t)

	locktest.Conformance(t, func(*testing.T) lock.Store {
		return &pgStore{cfg: PostgresLockConfig{Table: "locks"}, db: db}
	})
}
```

The suite checks that:

- a free name is acquired;
- re-acquiring a name by its holder succeeds, and the name is still held a second after that re-acquire was sent, past the end of its first, one-second lease;
- a held name isn't taken by another owner, and is still held a second after its holder's refresh of a one-second lease to a minute was sent;
- an expired lease can be taken;
- refresh and release by a non-owner change nothing;
- refresh never takes back an expired or free name;
- a release by an owner whose lease expired and was re-taken leaves the new owner holding;
- owners racing for one name give exactly one winner, whether it was free or its lease had expired;
- names are independent;
- a call with a cancelled context returns within a second;
- a store opened, closed and opened again acquires a free name, as when an app starts again.

Cases that wait for a lease to expire use TTLs of 300ms and poll for up to 10s, so a store that adds latency passes. The re-acquire and held-name cases take a one-second lease and check it is still held a second after a re-acquire or refresh to a minute was sent, timed on the caller's clock, so a re-acquire that doesn't reset the TTL, a refresh that doesn't extend the lease, or a TTL read in the wrong unit fails them. Expire leases on the store's own clock (a Redis TTL, a database's now()), never a clock compared across processes. Open gets a context that ends as soon as Open returns, as an app's start context does, so a store must not keep it for its calls. Every call whose context hasn't ended, Open and Close included, must return within 5s, without error or panic, or the case fails naming the call. Close may run while a call the cancelled-context case left behind, blocked on its ended context, is still in flight, so a Close that waits for calls in flight must not wait on that one. Subtests run one after another and finish before Conformance returns, so a store torn down in a t.Cleanup outlives them.

The fake works without fx too, as the store handed to lock.New:

```go
fake := locktest.New(t)
lc := fxtest.NewLifecycle(t)

locker, err := lock.New(lock.Params{Lifecycle: lc, Store: fake})
require.NoError(t, err)
lc.RequireStart()
t.Cleanup(lc.RequireStop)
```

### With fx

List the fake's Option beside the app's modules. It registers the fake as a store and decorates lock.Config to select it, so the app's own config, whatever mode it names, stays as it is:

```go
func TestNightlySkipsWhenHeld(t *testing.T) {
	fake := locktest.New(t)

	var job *Nightly

	app := fxtest.New(t, appModules, fake.Option(), fx.Populate(&job))
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	fake.Hold("nightly")

	ran, err := job.Tick(t.Context())
	require.NoError(t, err)
	assert.False(t, ran)
}
```

Make the store fail to test the app's error paths:

```go
errDown := errors.New("store down")
fake.Fail(errDown)

_, err := job.Tick(t.Context())
require.ErrorIs(t, err, errDown)
```

Hold takes the name from whoever holds it, so a function running under it sees its lease lost at the next refresh, and its context cancelled with lock.ErrLeaseLost. Free ends only a hold, leaving the app's own leases as they are.

fx allows one decoration of a type per scope: an app decorating lock.Config itself puts either decoration in an fx.Module. A decoration applies to its scope and beneath, so list Option at or above the scope listing lock.Module.
