# Tasks

Three tiers, one pull request each (design Migration Plan). No new modules and no new dependencies. Each touched
module takes a minor VERSION bump. Between tiers the workspace sweep fails in the later tiers' modules, by design
(design Risks).

## 1. Cores (tier 1)

- [x] 1.1 `lock`: merge `Connector` into `Store` with `Open(ctx) error` (design Decision 2), with the opened flag
  behind `ErrNotStarted`; rename `ProvideConnector`, `ConnectorGroup`, `ErrDuplicateConnector`, `Params.Connector`,
  the private tags and the error messages (Decision 1); make `Local` a store; rewrite `mode`'s doc text; rename
  `connector.go` to `store.go`, godoc and test names; `make generate` for the mocks. Done when the spec's renamed
  requirements' tests run and pass.
- [x] 1.2 `cache`: the same merge and renames, plus `Params.Under`; `Layered` as a store opened over the store
  beneath (`OpenOver(ctx, under Store) error`); `Memory` building its otter cache lazily on first use and emptying on
  `Close`, `Open` doing nothing; `Discard` a store; `make generate`. Done when the spec's renamed requirements' tests
  run and pass, including a store started, stopped and started again beginning empty.
- [x] 1.3 `broadcast`: rename `Connector` to `Backend`, `ProvideConnector`, `ConnectorGroup`, `ErrDuplicateConnector`,
  the broadcaster's and receiver's `Params.Connector`, the private tags and the error messages (Decisions 1 and 3);
  rename `connector.go` to `backend.go`, godoc and test names; reword the `frame.proto` comments and run
  `go generate ./...` in `framepb`. Done when its tests run and pass.
- [x] 1.4 `queue`: the same renames as 1.3, plus the producer's and worker's `Params.Connector` and
  `Memory.Connector()` → `Memory.Backend()`; reword `frame.proto` and regenerate `framepb`. Done when its tests run and
  pass.
- [x] 1.5 READMEs of `lock`, `cache`, `broadcast` and `queue`, and their rows in the root README: the new names in
  Configuration, Exported Members and Usage; "store" or "backend" in prose; `mode` unchanged. Done when each README
  lists every export and no "connector" remains in them.
- [x] 1.6 Bump `lock`'s VERSION as a minor, 0.2.0 → 0.3.0.
- [x] 1.7 Bump `cache`'s VERSION as a minor, 0.1.2 → 0.2.0.
- [x] 1.8 Bump `broadcast`'s VERSION as a minor, 0.3.0 → 0.4.0.
- [x] 1.9 Bump `queue`'s VERSION as a minor, 0.2.1 → 0.3.0.
- [x] 1.10 Verification on each of the four: `make generate` where mocks changed, then `make fix`, `make lint`,
  `make test` and `make vulncheck`, then `make check-generated`; then `make sweep`, which is expected to fail only in
  the four doubles and the six stores and backends, repeating until everything else passes.
- [x] 1.11 Review round 1 fixes (design Review fixes): reword lock's and cache's `Store` godocs, the opened-flag
  comments and the READMEs so an in-flight operation may reach a closed store and must fail safely, `Open` may be
  called again after `Close`, a layered store opens by `OpenOver`, and a write racing stop may survive `Memory.Close`;
  lock's `ProvideStore` README row names inputs only; then re-run 1.10's gates on the four cores.
- [x] 1.12 Review round 2 fixes (design Review fixes): an in-flight call after `Close` may return an error or a
  harmless success; a failed `Open` or `OpenOver` releases what it acquired; `Memory.Close` skips a never-built store;
  rewrap the short godoc lines; then re-run the gates for lock and cache, and the sweep.

## 2. Test doubles (tier 2, after tier 1 is published)

- [x] 2.1 Waits for `lock/v0.3.0`, `cache/v0.2.0`, `broadcast/v0.4.0` and `queue/v0.3.0` to be published. Raise the
  four doubles' requirements to them.
- [x] 2.2 `testing/locktest` and `testing/cachetest`: `Conformance` takes `func(t *testing.T) lock.Store` and
  `func(t *testing.T) cache.Store`, opens what it returns, and opens a layered store over a fresh `cache.Memory`;
  cachetest's flush case builds two stores by calling it twice; the "Open must return a store" check, its godoc
  sentence and its nil-store test doubles go; the fakes are stores registered with `ProvideStore`. Done when their
  tests, including the broken-store re-runs, run and pass.
- [x] 2.3 `testing/broadcasttest`: `Hub.Connector` becomes `Hub.Backend`, registered with `ProvideBackend`.
  `testing/queuetest`: godoc and examples follow `queue.Memory.Backend`. Done when their tests run and pass.
- [x] 2.4 READMEs of the four doubles, their root README rows, and the Test Helpers sections naming them.
- [x] 2.5 Bump `testing/locktest`'s VERSION as a minor, to 0.2.0.
- [x] 2.6 Bump `testing/cachetest`'s VERSION as a minor, to 0.2.0.
- [x] 2.7 Bump `testing/broadcasttest`'s VERSION as a minor, to 0.2.0.
- [x] 2.8 Bump `testing/queuetest`'s VERSION as a minor, to 0.2.0.
- [x] 2.9 Verification on each of the four (fix, lint, test, vulncheck), then `make sweep`, which is expected to fail
  only in the six stores and backends, repeating until everything else passes.
- [x] 2.10 Tier 2 review round 1 fixes (design Review fixes): locktest's shared-store test wraps the shared `Local` per
  open; cachetest fails clearly when open returns the same store twice; both suites gain a reopen case and a nil-store
  check; the cache fake's doc says it keeps values across stops; broadcasttest's backend receiver is `b`; cachetest
  opens the memory store beneath a layer and says the flush case doesn't cover it; then re-run 2.9's gates.

## 3. Stores and backends (tier 3, after tier 2 is published)

- [x] 3.1 Waits for the four doubles' 0.2.0 releases. Raise the six modules' requirements to the tier 1 and tier 2
  releases.
- [x] 3.2 `redis/redislock`, `redis/rediscache`, `cache/cachetiered`: `Connector` and its unexported store merge into
  an exported `Store` with `Open` (Decision 2), registered with `ProvideStore`; cachetiered's store implements
  `Layered`. Rename files, godoc and tests. Done when each runs its conformance suite and its tests pass.
- [x] 3.3 `redis/redisbroadcast`, `http/httpbroadcast`, `amqp/amqpqueue`: `Connector` becomes `Backend`, registered
  with `ProvideBackend`. Rename files, godoc and tests. Done when their tests pass.
- [x] 3.4 READMEs of the six modules and their root README rows, and `docs/lock.md`, `docs/cache.md`,
  `docs/broadcast.md` and `docs/queue.md`: "store" for lock and cache, "backend" for broadcast and queue; lock's and
  cache's pages say a store is built cheaply and opened at start. Done when no "connector" remains outside archived
  changes, the five spec Purpose lines (3.12) and the MySQL driver's connector.
- [x] 3.5 Bump `redis/redislock`'s VERSION as a minor, to 0.2.0.
- [x] 3.6 Bump `redis/rediscache`'s VERSION as a minor, to 0.2.0.
- [x] 3.7 Bump `cache/cachetiered`'s VERSION as a minor, to 0.2.0.
- [x] 3.8 Bump `redis/redisbroadcast`'s VERSION as a minor, to 0.2.0.
- [x] 3.9 Bump `http/httpbroadcast`'s VERSION as a minor, to 0.2.0.
- [x] 3.10 Bump `amqp/amqpqueue`'s VERSION as a minor, to 0.2.0.
- [x] 3.11a Interim PR releases redis/redislock 0.2.0 alone; once published, raise rediscache's test requirement to
  redislock v0.2.0 and switch TestACacheKeySparesALockOfTheSameName to `require.NoError(t, locks.Open(ctx))`.
- [x] 3.11 Verification on each of the six (fix, lint, test, vulncheck), then `make sweep`, repeating until all pass.
- [ ] 3.12 When archiving, edit the Purpose lines of `openspec/specs/lock`, `cache`, `locktest`, `broadcast` and
  `queue` that name a connector (design Decision 4).
