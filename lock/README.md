# lock

Named lease locks, so only one of a service's replicas runs a piece of work at a time: a scheduled job that mustn't overlap, a migration step, a rebuild of a shared index. Owner tokens, waiting, keep-alive, release on panic and telemetry are the core's and the same whatever keeps the locks; a store the operator picks by name only takes, extends and deletes leases.

## Configuration

lock's own key sits in the app's lock section, beside one section per store the app registers.

| Field | Type | Description |
|-------|------|-------------|
| store | string | The store that keeps the locks, among those the app lists: memory, or the name of a store module such as redis. Unset, it's the only one listed; with several, it's required, and startup fails with ErrChoiceRequired. A name the app doesn't list fails startup with ErrUndeclared, and an app that lists no store with ErrNothingDeclared, each naming the key and the listed stores. |

The app names the sections its stores take in a struct of its own, `lock.Config`'s type parameter, one field per store, tagged with the store's name and marked `validate:"-"`:

```go
type LockStores struct {
	Redis redislock.Config `mapstructure:"redis" validate:"-"`
}

type AppConfig struct {
	Lock lock.Config[LockStores] `mapstructure:"lock"`
}
```

```yaml
lock:
  store: redis
  redis:
    key_prefix: billing
    client:
      addrs: [redis:6379]
```

redislock.Config is the section of [redis/redislock](../redis/redislock/README.md)'s store, registered as redis.

Only the picked store's section is checked, once something uses the Locker, and a problem there fails startup under its full key, such as `lock.redis.key_prefix`. So environments can differ by `store` alone: `store: memory` leaves a redis section where it is, unchecked. A section for a store the app doesn't list fails startup with ErrUndeclared, in every command. An app that lists one store, one that takes no section, needs no config at all.

## Exported Members

| Name | Description |
|------|-------------|
| Config | lock's operator config, over the app's struct of store sections: the store it picks, and the sections. |
| ProvideConfig | Gives Module the app's Config from a constructor taking anything fx can supply. A constructor returning anything else, such as a struct that embeds a Config, or a Config whose sections aren't a struct, fails startup with ErrInvalidBuild, and so does one whose own inputs are missing, with fx's error. Without it, the config is empty. |
| Module | Provides one Locker over the store the app's Config picks among those it lists, registering none itself. In every command, as the app is built, checks the app's store sections against the listed stores and resolves the store. Builds it once something injects the Locker. |
| ProvideMemory | Registers Memory as the store memory. |
| Locker | Hands out lock handles on the app's store, which it opens when the app starts and closes when the app stops. Safe for concurrent use. |
| New | Returns a Locker that opens the store when the app starts and closes it when the app stops. |
| Params | New's input: Lifecycle, the Store, and optional Logger, TracerProvider and MeterProvider. |
| Locker.Lock | Returns a handle on a named lock with a TTL and an owner token of its own. Does no I/O and checks nothing; every operation on the handle checks the name and TTL. |
| Lock | A handle on one named lock, and its owner. Tracks whether it holds its lock until the lease's confirmed expiry. Belongs to one task. |
| Lock.TryAcquire | Takes the lock if it's free, reporting whether it did. False with a nil error means another owner holds it. |
| Lock.Acquire | Takes the lock, waiting up to a duration for it, polling with a jittered backoff from 50ms to 1s. Fails with ErrNotAcquired when the wait passes, and the context's error when it ends. |
| Lock.Run | Takes the lock if it's free and calls a function under it, keeping the lease alive and releasing it when the function returns or panics. Reports false, without calling the function, when another owner holds it. |
| Lock.AcquireRun | Waits for the lock as Acquire does, then calls a function under it as Run does. |
| Lock.Refresh | Resets the lease to its full TTL while the handle holds it, reporting whether it did. Never takes back an expired lease. |
| Lock.Release | Frees the lock while the handle holds it, reporting whether it did. The handle stops holding whatever the outcome. |
| ProvideStore | Registers a store under a name of lowercase letters, digits, - and _. The constructor takes anything fx can supply and returns a factory: a func taking the store's section and returning the store, optionally followed by an error, which checks the section and opens nothing. It runs once, only when the store is picked and something uses the Locker. Takes fx annotations for the constructor's inputs; one that tags the result fails startup. |
| ReplaceStore | Puts a store in place of the app's, for a test's double. The app's Config then picks nothing, no section is checked and none of its stores is built. Replacing twice fails startup. |
| Store | Keeps leases on names through three atomic, owner-checked operations. Building one opens nothing. False with a nil error means not yours or not free; an error means the outcome is unknown. |
| Store.Open | Opens the store, proving it reachable within the start context. An error fails startup. |
| Store.Acquire | Takes a name for an owner when it's free, expired or already the owner's, resetting its TTL. |
| Store.Refresh | Resets a name's lease while the owner holds it. Never takes back an expired or free name. |
| Store.Release | Frees a name while the owner holds it. |
| Store.Close | Releases what Open acquired. |
| Memory | The store ProvideMemory registers as memory: leases in the process's memory, excluding owners within the process only. Ready to use as its zero value. |
| Memory.Open | Does nothing. |
| Memory.Acquire | Takes a name as Store.Acquire does, first clearing expired names. |
| Memory.Refresh | Resets a name's lease as Store.Refresh does. |
| Memory.Release | Frees a name as Store.Release does. |
| Memory.Close | Does nothing: the leases stay. |
| ErrNothingDeclared | No store registered, whatever store says. Names the module. fxwiring's sentinel, re-exported. |
| ErrChoiceRequired | store unset while several stores are registered. Names the key and the registered stores. fxwiring's sentinel, re-exported. |
| ErrUndeclared | store, or a field of the app's store sections, names no registered store. Names the key or the field, and the registered stores. fxwiring's sentinel, re-exported. |
| ErrInvalidBuild | A store constructor that doesn't return a factory of a Store, a config constructor that doesn't return a Config, or a section of another type than its store's. Names the types. fxwiring's sentinel, re-exported. |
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

Build a store and hand it to New:

```go
l, err := lock.New(lock.Params{Lifecycle: lc, Store: &lock.Memory{}})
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

List the Module and every store the operator may pick, such as the memory store and redislock's, and hand over the lock section whole:

```go
fx.Options(
	lock.Module,
	lock.ProvideConfig(func(c AppConfig) lock.Config[LockStores] { return c.Lock }),
	lock.ProvideMemory(),
	redislock.Module,
	redisclient.Module,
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

The picked store is built once something injects the Locker and opens when the app starts, so an unreachable store fails startup, while a command that takes no lock starts without it. A lock operation before the app starts, or after it stops, fails with ErrNotStarted.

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

#### The memory store

The memory store keeps leases in the process, with the full contract: it excludes owners within the process and nothing across processes. It's for tests, development and single-process tools, so the app lists it with ProvideMemory only where it fits: a service with several replicas that lists it beside redislock must set store, since several listed stores make it required.

#### Instrumentation

With a trace.TracerProvider or metric.MeterProvider in the graph, each acquire (its wait included), refresh and release records a span, lock.acquire, lock.refresh or lock.release, carrying the lock's name as lock.name, and an acquire's outcome as lock.outcome; only outcome error marks an acquire span failed. Metrics carry no lock name, since names may be per tenant: lock.acquires, by lock.outcome (acquired, held, timeout, cancelled or error), lock.acquire.duration, by the same outcome, and lock.lease.lost. Input the core rejects reaches no store and isn't recorded. Without them nothing is recorded, and OpenTelemetry's globals are never read.

#### Writing a store

A store does storage only: names, owners, waiting, keep-alive and telemetry are the core's. Register it under a name with a constructor that takes what it needs from the graph and returns its factory, which builds the store from its section. The app gives the section a field beside the others, here postgres:

```go
type PostgresLockConfig struct {
	Table string `mapstructure:"table" validate:"required"`
}

type LockStores struct {
	Redis    redislock.Config   `mapstructure:"redis" validate:"-"`
	Postgres PostgresLockConfig `mapstructure:"postgres" validate:"-"`
}

type pgStore struct {
	cfg PostgresLockConfig
	db  *sql.DB
}

func newPGStore(db *sql.DB) func(PostgresLockConfig) (*pgStore, error) {
	return func(cfg PostgresLockConfig) (*pgStore, error) {
		if err := configvalidator.Validate(&cfg); err != nil {
			return nil, err
		}

		return &pgStore{cfg: cfg, db: db}, nil
	}
}

func (s *pgStore) Open(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("pinging lock database: %w", err)
	}

	return nil
}

lock.ProvideStore("postgres", newPGStore)
```

The factory runs once, only when the operator picks the store and something uses the Locker. It checks its section and returns what configvalidator reports as it is, so lock can put each problem under its full key (lock.postgres.table), and it opens nothing. Open, called at each start, builds what the store needs and proves it reachable within the start context. pgStore implements Store's three operations as single atomic statements on the table, and Close releases what Open acquired. A failed Open releases what it acquired, since the core doesn't call Close after it. Open may be called again after Close, when the app starts again, and must reopen cleanly. The core starts no new operation once its stop begins, but one already in flight, such as a run's keep-alive refresh or final release, may reach the store during or after Close, and must then never panic or race: an error or a harmless success are both fine.

- Acquire takes a name when nobody holds it, its lease has expired, or the same owner holds it, resetting the TTL, atomically.
- Refresh resets the TTL only while the owner holds the name; it never takes back an expired or free name.
- Release deletes the name only while the owner holds it.
- Return false with a nil error for "not yours" or "not free", and an error whenever the outcome is unknown.
- Expire leases on the store's own clock (a Redis TTL, a database's now()), never a clock compared across processes.
- Honour the context: a call with a cancelled context returns promptly.

Prove the store honours these with [testing/locktest](../testing/locktest/README.md)'s Conformance, run from the store's own tests: it opens the store for each case and fails the test naming any case it breaks.

## Test Helpers

[testing/locktest](../testing/locktest/README.md) holds two helpers. Conformance runs this contract against a store, for store authors. Fake is a store that locks within the process until a test holds a name for another owner or makes it fail; its Option puts it in place of whichever store the app's config picks:

```go
fake := locktest.New(t)

app := fxtest.New(t, appModules, fake.Option(), fx.Populate(&job))
app.RequireStart()
t.Cleanup(app.RequireStop)

fake.Hold("nightly")          // every acquire of nightly reports not acquired until fake.Free("nightly")
fake.Fail(errors.New("down")) // every acquire, refresh and release fails until fake.Fail(nil)
```
