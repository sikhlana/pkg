# Tasks

Three pull requests, one per dependency tier (design Migration Plan): `lock`, then `testing/locktest` once `lock` is
published, then `redis/redislock` once `locktest` is published. All three modules are new and start at 0.1.0, so no
VERSION bump tasks. No existing mocked interface changes.

## 1. lock: scaffolding

- [ ] 1.1 Branch `add-lock` off `origin/main` after `git fetch` (`~/.ai/tools/branch_from_origin.py add-lock`),
  carrying this change's artifacts over. Done when `git log origin/main..` shows only the artifacts commit.
- [ ] 1.2 Create `lock/` with:
  - a `go.mod` for `go.saifmahmud.name/pkg/lock`, with the go directive from `.go-version`, requiring fx,
    OpenTelemetry's trace and metric APIs and testify, and published siblings only;
  - a `VERSION` containing `0.1.0`;
  - a `Makefile` including `make/module.mk`;
  - `make gowork`, so `go.work` registers it.

  Done when `go build ./...` passes, `go.mod` has no replace directive, and `go.work` lists the module.

## 2. lock: contract, connectors and selection

- [ ] 2.1 `connector.go`, `config.go`, `errors.go`, `module.go`: the `Connector` and `Store` interfaces (design
  Decision 3), `Config` with required `Mode`, `ProvideConnector` and `ConnectorGroup` with the private pairing and
  selection copied from `queue.ProvideConnector` (Decision 2), `ErrUnknownMode`, `ErrDuplicateConnector`,
  `ErrInvalidName`. Generate a gomock mock of `Store` and `Connector` with a `//go:generate` directive and
  `make generate`. Test the scenarios of "Connectors are registered by name and selected by mode" under `fxtest.New`.
  Done when `go test -run 'Connector|Mode' -v ./...` shows them running and passing.
- [ ] 2.2 `local.go`: `Local`, zero value ready, pruning expired entries on each acquire, registered as `local` by
  `Module` (Decision 10). Test "The local connector locks within one process" and the contract cases (acquire,
  same-owner re-acquire, held, expiry, owner-checked refresh and release, pruning) directly against `Local`. Done when
  those tests run and pass under `-race`.

## 3. lock: Locker and Lock

- [ ] 3.1 `locker.go`: `Locker`, `Params` (optional logger, tracer and meter providers), `New`, opening the selected
  connector in `OnStart` and closing the `Store` in `OnStop`, with `ErrNotStarted` outside them (Decision 3);
  `Locker.Lock` returning a handle with its own `crypto/rand.Text` owner and held state; `TryAcquire`, `Refresh`,
  `Release`; `ErrAlreadyHeld`; name and TTL checks with `ErrInvalidLockName` and `ErrInvalidTTL` (under 1ms) before any
  store call (Decision 4). Test "One owner holds a name at a time", "A handle that holds its lock refuses to acquire
  it again", "A lease ends at its TTL unless refreshed", "Refresh extends only a lease still held", "Release frees
  only the caller's own lease", "A store error is never reported as acquired", "Lock names and TTLs are checked",
  "The selected connector opens at start and closes at stop" and "Locks are refused outside the started app", using
  `Local` and the gomock `Store`. Done when they run and pass.
- [ ] 3.2 `Lock.Acquire(ctx, wait)` with 50ms-to-1s jittered backoff, `ErrNotAcquired` and the context's error
  (Decision 6). Test "Acquiring can wait for a name". Done when the tests run and pass, and none takes more than two
  seconds.
- [ ] 3.3 `run.go`: `Lock.Run` and `Lock.AcquireRun` with keep-alive every TTL/3, expiry measured from each send on
  the monotonic clock, cancellation with cause `ErrLeaseLost` from its own timer once a third of the TTL before that
  expiry passes without a successful refresh, each refresh on a context ending at that deadline, the handle's held
  state lapsing at expiry, the keep-alive stopped and awaited before release, release through
  `context.WithoutCancel` bounded by the TTL, panic re-raised after release, release failure joined and logged at
  warn, and a best-effort release after an acquire error (Decisions 7 and 8). Test "Run holds the lock around a
  function", "Run keeps the lease alive and cancels the function when it's lost" (the gomock `Store` reports the
  refresh lost, separately keeps erroring, and separately blocks until its context ends), "Release after Run
  outlives the caller's context" and "A run whose acquire failed releases what it may have taken". Done when they run
  and pass under `-race`.
- [ ] 3.4 `instrument.go`: spans for acquire, refresh and release with the lock name; counters and a histogram without
  it; no-ops for absent providers, never the globals (Decision 9). Test "Lock operations are traced and measured when
  the app provides telemetry" with OpenTelemetry's in-memory exporter and manual reader. Done when they run and pass.
- [ ] 3.5 `lock/README.md` (Configuration, Exported Members, Usage with Standalone and With fx, a section on writing a
  connector that points at `locktest.Conformance`, and the lease's limits from design Risks), and the root README
  Modules row. Done when every exported symbol appears in Exported Members and the tables carry no backticks.

## 4. lock: verification

- [ ] 4.1 Run the chain on `lock`: `make -C lock fix`, `make -C lock lint`, `make -C lock test`,
  `make -C lock vulncheck`. Done when all four pass.
- [ ] 4.2 Run `make sweep`. If it fails, fix and repeat 4.1 and 4.2 until it passes.

## 5. locktest (after lock is published)

- [ ] 5.1 Waits for `lock/v0.1.0` to be published. Create `testing/locktest/` with a `go.mod` requiring the published
  `lock`, fx and testify, a `VERSION` containing `0.1.0`, a `Makefile` including `make/module.mk`, and `make gowork`.
  Done when `go build ./...` passes and `go.work` lists the module.
- [ ] 5.2 `conformance.go`: `Conformance(t, func(t *testing.T) lock.Connector)` running the ten cases of design
  Decision 13 as named subtests, with fresh random names per subtest, the store closed through `t.Cleanup`, and expiry
  by `assert.Eventually` with TTLs of a few hundred milliseconds. Test "The conformance suite proves a connector's
  contract" (passing against `lock.Local`; a connector whose release ignores the owner fails the stale-release case,
  observed by re-running the test binary in a subprocess gated by an environment variable and asserting `--- FAIL`
  for that subtest), "The suite runs isolated from other users of the store" (two parallel runs over one `Local`) and
  "The suite tolerates slow connectors" (a 20ms-latency wrapper over `Local`). Done when they run and pass.
- [ ] 5.3 `fake.go`: `Fake`, `New(t)`, `Hold`, `Free`, `Fail`, and `Fake.Option()` registering the fake with
  `lock.ProvideConnector("locktest", ...)` and decorating `lock.Config` to select it, with the one-decoration-per-scope
  caveat in its godoc (Decision 13). Test "The fake replaces the app's connector" (with the app's config selecting
  `local`), "The fake can hold a name for another owner" and "The fake can fail the store" under `fxtest.New`. Done
  when they run and pass.
- [ ] 5.4 `testing/locktest/README.md` and its root README row; add a Test Helpers section to `lock/README.md` and
  bump `lock`'s VERSION as a patch for it. Done when the README lists every export.
- [ ] 5.5 Run the chain on `testing/locktest` and on `lock` (fix, lint, test, vulncheck), then `make sweep`, repeating
  until all pass.

## 6. redislock (after locktest is published)

- [ ] 6.1 Waits for `testing/locktest/v0.1.0` to be published. Create `redis/redislock/` with a `go.mod` requiring
  `lock`, `redisclient`, `configvalidator`, go-redis, fx, and for tests `locktest`, testify and testcontainers'
  Redis module, all published; a `VERSION` containing `0.1.0`; a `Makefile` including `make/module.mk`;
  `make gowork`. Done when `go build ./...` passes and `go.work` lists the module.
- [ ] 6.2 `config.go`, `errors.go`: `Config` with required `key_prefix` and `client`, `ErrInvalidKeyPrefix`, every
  problem reported under `redis.`, following `redisbroadcast`'s config (Decision 11). Test "A key prefix keeps
  services apart" (the config half) and "The Redis client is built when the connector opens". Done when they run and
  pass.
- [ ] 6.3 `connector.go`, `module.go`: the connector, its `Open` building a client named `lock` through
  `redisclient.Provider` and pinging it within the start context (closing it on failure), and the acquire, extend and
  delete scripts with TTLs rounded up to whole milliseconds;
  `Module` registering it as `redis`. Run `locktest.Conformance` against a testcontainers Redis, standalone and
  Cluster, skipped under `-short`, and test "The redis connector is registered for lock's mode", "A key prefix keeps
  services apart" (two prefixes, one name), "Lease expiry follows Redis's own clock" and "The connector meets the lock
  contract on every topology". Done when they run and pass.
- [ ] 6.4 `redis/redislock/README.md`, including the failover limit and the `maxmemory-policy noeviction` requirement
  from design Risks, and its root README row. Done when the README lists every export and the tables carry no backticks.
- [ ] 6.5 Run the chain on `redis/redislock` (fix, lint, test, vulncheck), then `make sweep`, repeating until all
  pass.

## Workflow follow-up

- Roll the durable rationale named in design.md's "Rollup at archive" into `docs/lock.md` and link it from the root
  README when archiving.
- Archive the change on the last tier's branch, so specs, archive and code merge together.
