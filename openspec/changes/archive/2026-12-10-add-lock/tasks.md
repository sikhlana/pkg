# Tasks

Three pull requests, one per dependency tier (design Migration Plan): `lock`, then `testing/locktest` once `lock` is
published, then `redis/redislock` once `locktest` is published. All three modules are new and start at 0.1.0, so no
VERSION bump tasks. No existing mocked interface changes.

## 1. lock: scaffolding

- [x] 1.1 Branch `add-lock` off `origin/main` after `git fetch` (`~/.ai/tools/branch_from_origin.py add-lock`),
  carrying this change's artifacts over. Done when `git log origin/main..` shows only the artifacts commit.
- [x] 1.2 Create `lock/` with:
  - a `go.mod` for `go.saifmahmud.name/pkg/lock`, with the go directive from `.go-version`, requiring fx,
    OpenTelemetry's trace and metric APIs and testify, and published siblings only;
  - a `VERSION` containing `0.1.0`;
  - a `Makefile` including `make/module.mk`;
  - `make gowork`, so `go.work` registers it.

  Done when `go build ./...` passes, `go.mod` has no replace directive, and `go.work` lists the module.

## 2. lock: contract, connectors and selection

- [x] 2.1 `connector.go`, `config.go`, `errors.go`, `module.go`: the `Connector` and `Store` interfaces (design
  Decision 3), `Config` with required `Mode`, `ProvideConnector` and `ConnectorGroup` with the private pairing and
  selection copied from `queue.ProvideConnector` (Decision 2), `ErrUnknownMode`, `ErrDuplicateConnector`,
  `ErrInvalidName`. Generate a gomock mock of `Store` and `Connector` with a `//go:generate` directive and
  `make generate`. Test the scenarios of "Connectors are registered by name and selected by mode" under `fxtest.New`.
  Done when `go test -run 'Connector|Mode' -v ./...` shows them running and passing.
- [x] 2.2 `local.go`: `Local`, zero value ready, pruning expired entries on each acquire, registered as `local` by
  `Module` (Decision 10). Test "The local connector locks within one process" and the contract cases (acquire,
  same-owner re-acquire, held, expiry, owner-checked refresh and release, pruning) directly against `Local`. Done when
  those tests run and pass under `-race`.

## 3. lock: Locker and Lock

- [x] 3.1 `locker.go`: `Locker`, `Params` (optional logger, tracer and meter providers), `New`, opening the selected
  connector in `OnStart` and closing the `Store` in `OnStop`, with `ErrNotStarted` outside them (Decision 3);
  `Locker.Lock` returning a handle with its own `crypto/rand.Text` owner and held state; `TryAcquire`, `Refresh`,
  `Release`; `ErrAlreadyHeld`; name and TTL checks with `ErrInvalidLockName` and `ErrInvalidTTL` (under 1ms) before any
  store call (Decision 4). Test "One owner holds a name at a time", "A handle that holds its lock refuses to acquire
  it again", "A lease ends at its TTL unless refreshed", "Refresh extends only a lease still held", "Release frees
  only the caller's own lease", "A store error is never reported as acquired", "Lock names and TTLs are checked",
  "The selected connector opens at start and closes at stop" and "Locks are refused outside the started app", using
  `Local` and the gomock `Store`. Done when they run and pass.
- [x] 3.2 `Lock.Acquire(ctx, wait)` with 50ms-to-1s jittered backoff, `ErrNotAcquired` and the context's error
  (Decision 6). Test "Acquiring can wait for a name". Done when the tests run and pass, and none takes more than two
  seconds.
- [x] 3.3 `run.go`: `Lock.Run` and `Lock.AcquireRun` with keep-alive every TTL/3, expiry measured from each send on
  the monotonic clock, cancellation with cause `ErrLeaseLost` from its own timer once a third of the TTL before that
  expiry passes without a successful refresh, each refresh on a context ending at that deadline, the handle's held
  state lapsing at expiry, the keep-alive stopped and awaited before release, release through
  `context.WithoutCancel` bounded by the TTL, panic re-raised after release, release failure joined and logged at
  warn, and a best-effort release after an acquire error (Decisions 7 and 8). Test "Run holds the lock around a
  function", "Run keeps the lease alive and cancels the function when it's lost" (the gomock `Store` reports the
  refresh lost, separately keeps erroring, and separately blocks until its context ends), "Release after Run
  outlives the caller's context" and "A run whose acquire failed releases what it may have taken". Done when they run
  and pass under `-race`.
- [x] 3.4 `instrument.go`: spans for acquire, refresh and release with the lock name; counters and a histogram without
  it; no-ops for absent providers, never the globals (Decision 9). Test "Lock operations are traced and measured when
  the app provides telemetry" with OpenTelemetry's in-memory exporter and manual reader. Done when they run and pass.
- [x] 3.5 `lock/README.md` (Configuration, Exported Members, Usage with Standalone and With fx, a section on writing a
  connector with a hand-written sketch (no reference to locktest or redislock, which aren't published with it), and the lease's limits from design Risks), and the root README
  Modules row. Done when every exported symbol appears in Exported Members and the tables carry no backticks.

- [x] 3.6 Review round 1 fixes (design.md, Review fixes): stop and release from a defer so a Goexit in fn is
  covered; keep the handle claimed until Run's release; an ended context reaches no store and counts as `cancelled`,
  with the unknown-outcome release kept for a mid-call cancel; bound each store call in a wait by the wait, mapping its
  end to `ErrNotAcquired` and `timeout`; schedule each refresh from the last send; link exported symbols in godoc.
  Test each finding's repro as a real test. Done when they run and pass under `-race`, then repeat 4.1 and 4.2.

- [x] 3.7 Review round 2 fixes (design.md, Review fixes): retry a failed keep-alive refresh a quarter of the
  interval later, never past the deadline; release what an unknown-outcome store call may have taken in `TryAcquire`
  and `Acquire` too; mark an acquire span failed only for outcome `error`; keep this tier's README free of locktest and
  redislock. Test each finding as a real test. Done when they run and pass under `-race`, then repeat 4.1 and 4.2.

- [x] 3.8 Review round 3 fixes (design.md, Review fixes): classify a failed store acquire by which context ended,
  whatever error the store reports; bound every release the core makes on its own by the shorter of the TTL and 5s;
  have the keep-alive's stop wait for a lost lease being reported; reflow the TryAcquire and Acquire godoc. Test each
  finding as a real test. Done when they run and pass under `-race`, then repeat 4.1 and 4.2.

- [x] 3.9 Review round 4 fixes (design.md, Review fixes): stop the keep-alive refreshing once a failed refresh leaves
  no time for a retry before the deadline; have `Local` read the clock after taking its lock; note the release bound
  in the TryAcquire and Acquire godoc; skip tests of a second or more under `-short`; widen the fixed-sleep timing
  margins. Test each finding as a real test. Done when they run and pass under `-race`, then repeat 4.1 and 4.2.

- [x] 3.10 Review round 5 fixes (design.md, Review fixes): give `lock.acquire.duration` second-scale buckets; keep a
  store's error beside `ErrNotAcquired` when a wait ends mid-call; send no call once a backoff sleep reaches the
  deadline; cap the jittered backoff at 1s; say in the AcquireRun godoc that fn's errors come back unchanged. Test each
  finding as a real test. Done when they run and pass under `-race`, then repeat 4.1 and 4.2.

- [x] 3.11 Review round 6 fixes (design.md, Review fixes): drop lifecycle hooks from the ProvideConnector godoc; say a
  wait of zero or less makes one attempt bounded only by ctx; build the duration buckets inside newInstruments; sleep
  well past the TTL in expiry tests. Done when 4.1 and 4.2 pass again.

## 4. lock: verification

- [x] 4.1 Run the chain on `lock`: `make -C lock fix`, `make -C lock lint`, `make -C lock test`,
  `make -C lock vulncheck`. Done when all four pass.
- [x] 4.2 Run `make sweep`. If it fails, fix and repeat 4.1 and 4.2 until it passes.

## 5. locktest (after lock is published)

- [x] 5.1 Waits for `lock/v0.1.0` to be published. Create `testing/locktest/` with a `go.mod` requiring the published
  `lock`, fx and testify, a `VERSION` containing `0.1.0`, a `Makefile` including `make/module.mk`, and `make gowork`.
  Done when `go build ./...` passes and `go.work` lists the module.
- [x] 5.2 `conformance.go`: `Conformance(t, func(t *testing.T) lock.Connector)` running the ten cases of design
  Decision 13 as named subtests, with fresh random names per subtest, the store closed through `t.Cleanup`, and expiry
  by `assert.Eventually` with TTLs of a few hundred milliseconds. Test "The conformance suite proves a connector's
  contract" (passing against `lock.Local`; a connector whose release ignores the owner fails the stale-release case,
  observed by re-running the test binary in a subprocess gated by an environment variable and asserting `--- FAIL`
  for that subtest), "The suite runs isolated from other users of the store" (two parallel runs over one `Local`) and
  "The suite tolerates slow connectors" (a 20ms-latency wrapper over `Local`). Done when they run and pass.
- [x] 5.3 `fake.go`: `Fake`, `New(t)`, `Hold`, `Free`, `Fail`, and `Fake.Option()` registering the fake with
  `lock.ProvideConnector("locktest", ...)` and decorating `lock.Config` to select it, with the one-decoration-per-scope
  caveat in its godoc (Decision 13). Test "The fake replaces the app's connector" (with the app's config selecting
  `local`), "The fake can hold a name for another owner" and "The fake can fail the store" under `fxtest.New`. Done
  when they run and pass.
- [x] 5.4 `testing/locktest/README.md` and its root README row; add a Test Helpers section to `lock/README.md`, point
  its "Writing a connector" section at `locktest.Conformance`, and bump `lock`'s VERSION as a patch for it. Done when
  the README lists every export.
- [x] 5.5 Run the chain on `testing/locktest` and on `lock` (fix, lint, test, vulncheck), then `make sweep`, repeating
  until all pass.

- [x] 5.6 Review round 1 fixes (design.md, Review fixes, tier 2): bound each call of the cancelled-context case by a
  goroutine and a one-second timer, naming the operation; stop a case when a lease never expires; build the case list
  in a function; start the app in `lock`'s Test Helpers snippet and say `Fail` covers acquire, refresh and release.
  Test the broken connectors (blocking on a cancelled context, leases never expiring) through the subprocess re-run.
  Done when they run and pass, then repeat 5.5.

- [x] 5.7 Review round 2 fixes (design.md, Review fixes, tier 2): fold a check that a refresh keeps the name for the
  refresh's TTL into "a held name is not taken by another owner", the name still held 300ms after its refresh to a
  minute, on the caller's clock. Test a connector whose refresh doesn't extend the lease and one leasing a thousandth
  of the TTL through the subprocess re-run. Done when they run and pass, then repeat 5.5.

- [x] 5.8 Review round 3 fixes (design.md, Review fixes, tier 2): give the held-name case's first lease a one-second
  `heldTTL` and check the name a second after the refresh was sent, so a store with 160ms round trips passes. Test a
  connector adding 80ms before and after every call, skipped under `-short`, with the noextend and short re-runs still
  failing. Done when they run and pass, then repeat 5.5.

- [x] 5.9 Review round 4 fixes (design.md, Review fixes, tier 2): bound opening the connector and closing its store by
  five seconds, failing the case naming the step; pass the subtest's `*testing.T` to the broken connector; test a
  handle's refresh and release under `Fake.Fail`, and the lease kept; link `[lock.Local]` in `Fake`'s godoc. Test a
  store whose Close waits for a call left blocked, an Open that never returns and an unknown kind through the
  subprocess re-run. Done when they run and pass, then repeat 5.5.

- [x] 5.10 Review round 5 fixes (design.md, Review fixes, tier 2): give the re-acquire case a one-second first lease
  checked a second after the re-acquire was sent; recover a panic in Open, Close or a cancelled-context call and fail
  the case naming the step; check each broken connector's failure message; reword the case list to what's checked;
  document the 5s Open and Close bound and the call Close may race. Test a store whose re-acquire doesn't reset the
  TTL, bare and behind 160ms round trips, and an Open that panics, through the subprocess re-run. Done when they run
  and pass, then repeat 5.5.

- [x] 5.11 Review round 6 fixes (design.md, Review fixes, tier 2): scale only the refresh in the hundredth-TTL test
  store; report an Open that exits its goroutine without returning, and fail an Open returning no store; skip the
  fake's conformance run under `-short`. Test the Goexit and nil-store connectors through the subprocess re-run. Done
  when they run and pass, then repeat 5.5.

- [x] 5.12 Review round 7 fixes (design.md, Review fixes, tier 2): end Open's context as soon as Open returns, as fx's
  start context does, and say so in the godoc and README; re-wrap the godoc lines past 120 columns. Test a store
  that keeps Open's context for its calls through the subprocess re-run. Done when it runs and passes, then repeat 5.5.

## 6. redislock (after locktest is published)

- [x] 6.1 Waits for `testing/locktest/v0.1.0` to be published. Create `redis/redislock/` with a `go.mod` requiring
  `lock`, `redisclient`, `configvalidator`, go-redis, fx, and for tests `locktest`, testify and testcontainers'
  Redis module, all published; a `VERSION` containing `0.1.0`; a `Makefile` including `make/module.mk`;
  `make gowork`. Done when `go build ./...` passes and `go.work` lists the module.
- [x] 6.2 `config.go`, `errors.go`: `Config` with required `key_prefix` and `client`, `ErrInvalidKeyPrefix`, every
  problem reported under `redis.`, following `redisbroadcast`'s config (Decision 11). Test "A key prefix keeps
  services apart" (the config half) and "The Redis client is built when the connector opens". Done when they run and
  pass.
- [x] 6.3 `connector.go`, `module.go`: the connector, its `Open` building a client named `lock` through
  `redisclient.Provider` and pinging it within the start context (closing it on failure), and the acquire, extend and
  delete scripts with TTLs rounded up to whole milliseconds;
  `Module` registering it as `redis`. Run `locktest.Conformance` against a testcontainers Redis, standalone and
  Cluster, skipped under `-short`, and test "The redis connector is registered for lock's mode", "A key prefix keeps
  services apart" (two prefixes, one name), "Lease expiry follows Redis's own clock" and "The connector meets the lock
  contract on every topology". Done when they run and pass.
- [x] 6.4 `redis/redislock/README.md`, including the failover limit and the `maxmemory-policy noeviction` requirement
  from design Risks, and its root README row; switch `lock/README.md`'s Configuration and With fx examples to
  `redislock.Module` and `redislock.Config` with mode `redis`, bumping `lock`'s VERSION as a patch. Done when the README lists every export and the tables carry no backticks.
- [x] 6.5 Run the chain on `redis/redislock` (fix, lint, test, vulncheck), then `make sweep`, repeating until all
  pass.

- [x] 6.6 Review round 1 fixes (design.md, Review fixes, tier 3): run each script on a goroutine and return when a
  cancel-only context ends, with an error matching it, as `redisbroadcast`'s publish does; check the client is built
  with the name `lock`; link `[Module]` and `[Config]` in the godoc; show the Postgres field the "Writing a connector"
  sketch in `lock/README.md` reads. Test each of acquire, refresh and release against a paused Redis with a
  cancel-only context, and the client's name through its password-load log. Done when they run and pass, then repeat
  6.5.

- [x] 6.7 Review round 2 fixes (design.md, Review fixes, tier 3): pause Redis inside each cancel-only subtest, run one
  after another; have an acquire that lands after its caller returned release the key itself, owner-checked, bounded by
  the shorter of the TTL and 5s; give the unselected-connector test a client password file that doesn't exist. Test a
  late acquire (warm script cache, pause writes, cancel, unpause) ending with the name free and the store's release
  sent. Done when they run and pass, then repeat 6.5.

- [x] 6.8 Review round 3 fixes (design.md, Review fixes, tier 3): remove 6.7's late release and its test, and state
  the limit in the README and `Open`'s godoc instead; run `Open`'s ping through the same wait as the scripts, closing
  the client when ctx ends first; link `[New]`, `[Connector]` and `[redisclient.Module]` in the godoc. Test `Open`
  against a listener that never answers with a cancel-only context. Done when it runs and passes, then repeat 6.5.

- [x] 6.9 Review round 4 fixes (design.md, Review fixes, tier 3): fail an acquire, refresh or release that reaches
  its deadline with an exported `ErrNoAnswer` beside go-redis's error, never matching `context.DeadlineExceeded`, while a
  cancelled call still matches its context's error; scope the late-landing limit to a context cancelled before any
  deadline in the README, `Open`'s godoc and design.md. Test each lease call on a deadline against a paused Redis, and
  `Lock.Acquire` through `lock.New` with a short wait returning `ErrNotAcquired` carrying `ErrNoAnswer`. Done when they
  run and pass, then repeat 6.5.

- [x] 6.10 Review round 5 fixes (design.md, Review fixes, tier 3): wait for a context past its deadline to report
  itself ended before `run` or `Open` returns; pass a Redis error reply through unchanged and wrap with `ErrNoAnswer`
  only an abandoned call, a timeout or a context error; add the context's error to a failed ping only when missing.
  Unit-test the classification through `export_test.go`, and loop `TestAHungRedisIsntTakenForABusyName` 50 times. Done
  when they run and pass, then repeat 6.5.

- [x] 6.11 Review round 6 fixes (design.md, Review fixes, tier 3): hide the deadline on an acquire only, a refresh's or
  release's `ErrNoAnswer` matching the context's error too; drop only the deadline itself, keeping a wrapped
  deadline's detail beside `ErrNoAnswer`; give the cluster race names in every node's slot range, checked through
  `CLUSTER KEYSLOT`. Unit-test both call kinds' errors at the deadline. Done when they run and pass, then repeat 6.5.

- [x] 6.12 Review round 7 nits (design.md, Review fixes, tier 3): read the race names' shards from `CLUSTER SHARDS`;
  wrap lines at 120 columns; say a single node has no socket timeout by default, and that a shorter `read_timeout`
  returns go-redis's own timeout error. Done when 6.5 passes again.

## Workflow follow-up

- Roll the durable rationale named in design.md's "Rollup at archive" into `docs/lock.md` and link it from the root
  README when archiving.
- Archive the change on the last tier's branch, so specs, archive and code merge together.
