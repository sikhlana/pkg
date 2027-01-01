# lock

Named lease locks, so only one of a service's replicas runs a piece of work at a time: a scheduled job that mustn't overlap, a migration step, a rebuild of a shared index. Owner tokens, waiting, keep-alive, release on panic and telemetry are the core's and the same whatever keeps the locks; a store the operator selects by name only takes, extends and deletes leases.

## Configuration

lock's own key sits in the app's lock section, beside one section per store the app registers.

| Field | Type | Description |
|-------|------|-------------|
| mode | string | The name of the store that keeps the locks, among those the app registers with ProvideLocal or ProvideStore. Unset, it selects the only registered store; with several registered it's required, failing startup with ErrChoiceRequired. A mode naming no registered store fails startup with ErrUndeclared, and no registered store at all with ErrNothingDeclared, each naming the registered stores. |

The app's lock section embeds Config, squashed, and holds each store's section under the store's name, marked `validate:"-"`. A store validates its own section when it opens, so a section the mode doesn't select is never checked:

```go
type LockConfig struct {
	lock.Config `mapstructure:",squash"`

	Redis redislock.Config `mapstructure:"redis" validate:"-"`
}
```

```yaml
lock:
  mode: redis
  redis:
    key_prefix: billing
    client:
      addrs: [redis:6379]
```

redislock.Config is the section of [redis/redislock](../redis/redislock/README.md)'s store, registered as redis.

Upgrading to 0.4.0: Module no longer registers the local store. List `lock.ProvideLocal()` wherever mode may be local, or startup fails with ErrNothingDeclared. mode is no longer required when the app registers one store, and resolves to it. ErrUnknownMode is gone: an unknown mode fails with ErrUndeclared, and an unset one among several stores with ErrChoiceRequired. Store names are now lowercase letters, digits, - and _, so a name with a capital or a dot fails startup with ErrInvalidName.

## Exported Members

| Name | Description |
|------|-------------|
| Config | lock's operator config: mode. |
| Module | Provides one Locker over the store Config.Mode selects among the registered ones, registering none itself. Takes Config from the graph. Fails startup with ErrNothingDeclared, ErrChoiceRequired, ErrUndeclared or ErrDuplicateStore for a mode that selects no single store, opening nothing. |
| ProvideLocal | Registers a Local as the store named local, for mode to select. With no other store registered, an unset mode selects it. |
| Locker | Hands out lock handles on the selected store, which it opens when the app starts and closes when the app stops. Safe for concurrent use. |
| New | Returns a Locker that opens the store when the app starts and closes it when the app stops. |
| Params | New's input: Lifecycle, the selected Store, and optional Logger, TracerProvider and MeterProvider. |
| Locker.Lock | Returns a handle on a named lock with a TTL and an owner token of its own. Does no I/O and checks nothing; every operation on the handle checks the name and TTL. |
| Lock | A handle on one named lock, and its owner. Tracks whether it holds its lock until the lease's confirmed expiry. Belongs to one task. |
| Lock.TryAcquire | Takes the lock if it's free, reporting whether it did. False with a nil error means another owner holds it. |
| Lock.Acquire | Takes the lock, waiting up to a duration for it, polling with a jittered backoff from 50ms to 1s. Fails with ErrNotAcquired when the wait passes, and the context's error when it ends. |
| Lock.Run | Takes the lock if it's free and calls a function under it, keeping the lease alive and releasing it when the function returns or panics. Reports false, without calling the function, when another owner holds it. |
| Lock.AcquireRun | Waits for the lock as Acquire does, then calls a function under it as Run does. |
| Lock.Refresh | Resets the lease to its full TTL while the handle holds it, reporting whether it did. Never takes back an expired lease. |
| Lock.Release | Frees the lock while the handle holds it, reporting whether it did. The handle stops holding whatever the outcome. |
| ProvideStore | Registers the store a constructor builds from the graph under a name of lowercase letters, digits, - and _, for mode to select. Takes fx annotations for the constructor's inputs; one that converts or tags the result fails startup. |
| StoreGroup | The fx group tag stores are registered in. |
| Store | Keeps leases on names through three atomic, owner-checked operations. Building one opens nothing. False with a nil error means not yours or not free; an error means the outcome is unknown. |
| Store.Open | Opens the store, proving it reachable within the start context. An error fails startup. |
| Store.Acquire | Takes a name for an owner when it's free, expired or already the owner's, resetting its TTL. |
| Store.Refresh | Resets a name's lease while the owner holds it. Never takes back an expired or free name. |
| Store.Release | Frees a name while the owner holds it. |
| Store.Close | Releases what Open acquired. |
| Local | The store ProvideLocal registers as local: leases in the process's memory, excluding owners within the process only. Ready to use as its zero value. |
| Local.Open | Does nothing. |
| Local.Acquire | Takes a name as Store.Acquire does, first clearing expired names. |
| Local.Refresh | Resets a name's lease as Store.Refresh does. |
| Local.Release | Frees a name as Store.Release does. |
| Local.Close | Does nothing: the leases stay. |
| ErrNothingDeclared | No store registered, whatever mode says. Names the module. fxwiring's sentinel, re-exported. |
| ErrChoiceRequired | mode unset while several stores are registered. Names the registered stores. fxwiring's sentinel, re-exported. |
| ErrUndeclared | mode names no registered store. Carries the mode and the registered stores. fxwiring's sentinel, re-exported. |
| ErrDuplicateStore | Two stores registered under one name. Carries the name. |
| ErrInvalidName | A store name that is empty or holds a character other than a lowercase letter, a digit, - or _. Carries the name. fxwiring's sentinel, re-exported. |
| ErrInvalidLockName | A lock name that is empty, longer than 200 bytes, or holds a character other than a letter, a digit, -, _, the dot or the colon. The store isn't called. Carries the name. |
| ErrInvalidTTL | A lock TTL under one millisecond. The store isn't called. Carries the TTL. |
| ErrNotStarted | A lock operation while the store isn't open, before the app has started or once it has stopped. |
| ErrAlreadyHeld | An acquire or run on a handle that holds its lock, or is acquiring it or running a function under it in another goroutine. |
| ErrNotAcquired | A wait for a lock that passed before the lock was free. |
| ErrLeaseLost | The cause a run's function has its context cancelled with when the lease is lost, and what the run's error then matches. |

## Usage

### Standalone

Build the store the operator's mode names, and hand it to New:

```go
l, err := lock.New(lock.Params{Lifecycle: lc, Store: &lock.Local{}})
if err != nil {
	return err
}

if err := lc.Start(ctx); err != nil {
	return err
}

_, err = l.Lock("billing-sync", time.Minute).Run(ctx, syncBilling)

return errors.Join(err, lc.Stop(context.WithoutCancel(ctx)))
```

`lc` is an `fx.Lifecycle` you start and stop yourself: starting it opens the store, and stopping it closes it. In a test, pass `fxtest.NewLifecycle(t)`; outside one, a type that keeps the hooks it's given, runs each OnStart in order to start and each OnStop in reverse to stop, will do.

### With fx

List the Module and every store the operator may select, such as the local store and redislock's, and take Config and each store's section from the app's config:

```go
fx.Options(
	lock.Module,
	lock.ProvideLocal(),
	redislock.Module,
	redisclient.Module,
	fx.Provide(func(c AppConfig) lock.Config { return c.Lock.Config }),
	fx.Provide(func(c AppConfig) redislock.Config { return c.Lock.Redis }),
)
```

Inject the Locker, and make a handle per task. A handle does no I/O when made, so make it where the work starts:

```go
func (j *BillingSync) Tick(ctx context.Context) error {
	ran, err := j.locker.Lock("billing-sync", time.Minute).Run(ctx, j.sync)
	if err == nil && !ran {
		j.logger.Debug("billing sync running elsewhere")
	}

	return err
}
```

The selected store opens when the app starts, once something injects the Locker, so an unreachable store fails startup. A lock operation before the app starts, or after it stops, fails with ErrNotStarted.

#### Names and TTLs

Names are letters, digits, -, _, the dot and the colon, up to 200 bytes (sync:tenant-42), and are often built at run time, so they're checked by every operation rather than when the handle is made: an invalid one fails with ErrInvalidLockName, and a TTL under a millisecond with ErrInvalidTTL, without reaching the store.

#### Acquiring

TryAcquire takes the lock at once or reports it held. Acquire waits up to a duration, polling with a backoff from 50ms doubled to 1s with a fifth of jitter either way, never over 1s or past the wait, so a waiter may see the name up to a second after its release. Each store call during the wait runs on a context ending with the wait, so a store blocked on the network can't hold Acquire past it; a wait of zero or less makes one attempt, bounded only by the context. Both return a store's failure as an error, never as acquired; when a failed call's outcome is unknown (the wait or the context ending mid-call included), they first make one owner-checked release, since the store may have taken the name. A context that has already ended reaches no store.

A handle tracks whether it holds its lock, so acquiring or running on a handle that holds it fails with ErrAlreadyHeld, and Run after Acquire can't release the outer hold. A handle running a function stays claimed until its release, even once the lease is lost, so nothing else on that handle can take the name meanwhile. The handle counts as holding only until its lease's confirmed expiry: a scheduler can take a lease as long as its interval, not release it, and try again on the next tick with the same handle.

#### Running a function

Run and AcquireRun refresh the lease a third of its TTL after the last acquire or refresh was sent while the function runs, so a slow reply doesn't eat into the time left. A refresh that fails is retried a quarter of that interval after it was sent, and one that gets no answer within half of it, a sixth of the TTL, is given up on and sent again at once, never past the deadline below, so one transient error or dead connection doesn't lose the lease. Pick a TTL over six times your store's slowest reply. When a refresh reports the lease lost, or no refresh succeeds before a third of the TTL is left of the lease's last confirmed expiry, the function's context is cancelled with cause ErrLeaseLost, and the run's error matches it. Check `context.Cause(ctx)` to tell it from the caller's own cancellation. The function decides how to stop: nothing can stop it.

The release runs after the function returns, panics or exits its goroutine (runtime.Goexit, as t.FailNow does), even when the caller's context has ended, bounded by the TTL or 5s, whichever is shorter, as is every release the core makes on its own; a panic is re-raised after it. A failed release is joined to the run's error and logged at warn, and the lease then ends at its TTL. When the store's acquire fails, its outcome is unknown, so the run makes one owner-checked release before returning the error, without calling the function; a context that ended before the acquire reaches no store and needs no release.

#### What a lease guarantees

A lease bounds overlap by its TTL, nothing more. A holder paused past its TTL (a long GC pause, a frozen VM) can carry on writing after another owner took the name; the keep-alive narrows that window and cancels the function's context, but can't stop the function. Protect a resource that must never see two writers with a check of its own as well, such as a conditional write. Expiry follows the store's own clock, never the caller's. Each running function costs one refresh per third of its TTL, so locks suit coarse-grained work, not per-request exclusion.

#### Local mode

The local store keeps leases in the process's memory, with the full contract: it excludes owners within the process and nothing across processes. It's for tests, development and single-process tools, so the app lists it with ProvideLocal only where it fits: a service with several replicas that lists it beside redislock must set mode, since several registered stores make it required.

#### Instrumentation

With a trace.TracerProvider or metric.MeterProvider in the graph, each acquire (its wait included), refresh and release records a span, lock.acquire, lock.refresh or lock.release, carrying the lock's name as lock.name, and an acquire's outcome as lock.outcome; only outcome error marks an acquire span failed. Metrics carry no lock name, since names may be per tenant: lock.acquires, by lock.outcome (acquired, held, timeout, cancelled or error), lock.acquire.duration, by the same outcome, and lock.lease.lost. Input the core rejects reaches no store and isn't recorded. Without them nothing is recorded, and OpenTelemetry's globals are never read.

#### Writing a store

A store does storage only: names, owners, waiting, keep-alive and telemetry are the core's. Register it under a name for mode to select, taking its config and any Providers from the graph. Its section sits in the app's lock section beside the others, here under postgres:

```go
type PostgresLockConfig struct {
	Table string `mapstructure:"table" validate:"required"`
}

type LockConfig struct {
	lock.Config `mapstructure:",squash"`

	Redis    redislock.Config   `mapstructure:"redis" validate:"-"`
	Postgres PostgresLockConfig `mapstructure:"postgres" validate:"-"`
}

type pgStore struct {
	cfg PostgresLockConfig
	db  *sql.DB
}

func (s *pgStore) Open(ctx context.Context) error {
	section := struct {
		Postgres PostgresLockConfig `mapstructure:"postgres"`
	}{s.cfg}

	if err := configvalidator.Validate(&section); err != nil {
		return err
	}

	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("pinging lock database: %w", err)
	}

	return nil
}

fx.Options(
	lock.ProvideStore("postgres", func(c AppConfig, db *sql.DB) lock.Store {
		return &pgStore{cfg: c.Lock.Postgres, db: db}
	}),
)
```

Every registered store is built, so building one is cheap: its constructor only keeps its inputs, and Open, called at each start on the selected store, validates the store's section, reporting each problem under the store's name (postgres.table), builds what it needs and proves the store reachable within the start context. pgStore implements Store's three operations as single atomic statements on the table, and Close releases what Open acquired. A failed Open releases what it acquired, since the core doesn't call Close after it. Open may be called again after Close, when the app starts again, and must reopen cleanly. The core starts no new operation once its stop begins, but one already in flight, such as a run's keep-alive refresh or final release, may reach the store during or after Close, and must then never panic or race: an error or a harmless success are both fine.

- Acquire takes a name when nobody holds it, its lease has expired, or the same owner holds it, resetting the TTL, atomically.
- Refresh resets the TTL only while the owner holds the name; it never takes back an expired or free name.
- Release deletes the name only while the owner holds it.
- Return false with a nil error for "not yours" or "not free", and an error whenever the outcome is unknown.
- Expire leases on the store's own clock (a Redis TTL, a database's now()), never a clock compared across processes.
- Honour the context: a call with a cancelled context returns promptly.

Prove the store honours these with [testing/locktest](../testing/locktest/README.md)'s Conformance, run from the store's own tests: it opens the store for each case and fails the test naming any case it breaks.

## Test Helpers

[testing/locktest](../testing/locktest/README.md) holds two helpers. Conformance runs this contract against a store, for store authors. Fake is a store that locks within the process until a test holds a name for another owner or makes it fail; its Option registers it with ProvideStore and decorates Config to select it, so it replaces whichever store the app's mode selects:

```go
fake := locktest.New(t)

app := fxtest.New(t, appModules, fake.Option(), fx.Populate(&job))
app.RequireStart()
t.Cleanup(app.RequireStop)

fake.Hold("nightly")          // every acquire of nightly reports not acquired until fake.Free("nightly")
fake.Fail(errors.New("down")) // every acquire, refresh and release fails until fake.Fail(nil)
```
