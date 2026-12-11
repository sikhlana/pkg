# Design

## Context

`lock`, `cache`, `broadcast` and `queue` each register pluggable parts by name and select one by the operator's
`mode`, with the same machinery: `ProvideConnector`, `ConnectorGroup`, `ErrDuplicateConnector`, private
`<module>:connector::built` and `::selected` tags. In lock and cache a `Connector` is built at graph time and its
`Open` returns a `Store` that does the work; in broadcast and queue a `Connector` opens two halves. Ten more modules
build on them: four test doubles (`locktest`, `cachetest`, `broadcasttest`, `queuetest`) and six stores or backends
(`redislock`, `rediscache`, `cachetiered`, `redisbroadcast`, `httpbroadcast`, `amqpqueue`). Saif decided the names: lock
and cache say "store", broadcast and queue say "backend"; `mode` stays.

## Goals / Non-Goals

**Goals:**

- Each module names its pluggable part with its domain's word, in code, generated code comments, specs, READMEs and
  `docs/`.
- Lock and cache lose the two-type split, so "store" names one thing.
- No change to behaviour, operator config or wire formats.

**Non-Goals:**

- Renaming the operator config key `mode`, which would break every deployment's config.
- Rewriting archived changes, which keep the history as it was.
- Touching `mysqlclient` or `docs/data-clients.md`, whose "connector" is the MySQL driver's type.

## Decisions

### 1. The names

| module | before | after |
|---|---|---|
| lock, cache | `Connector` (opens a `Store`) and `Store` | one `Store`, with `Open(ctx) error` |
| lock, cache | `ProvideConnector`, `ConnectorGroup`, `ErrDuplicateConnector` | `ProvideStore`, `StoreGroup`, `ErrDuplicateStore` |
| lock, cache | `Params.Connector`; cache's `Params.Under Connector` | `Params.Store`; `Params.Under Store` |
| broadcast, queue | `Connector` | `Backend` (halves keep their names) |
| broadcast, queue | `ProvideConnector`, `ConnectorGroup`, `ErrDuplicateConnector` | `ProvideBackend`, `BackendGroup`, `ErrDuplicateBackend` |
| broadcast, queue | the broadcaster's, receiver's, producer's and worker's `Params.Connector` | `Params.Backend` |
| queue | `Memory.Connector()` (also `queuetest.Hub.Connector`, an alias) | `Memory.Backend()` |
| broadcasttest | `Hub.Connector` | `Hub.Backend` |
| redislock, rediscache, cachetiered | `Connector` | `Store` |
| redisbroadcast, httpbroadcast, amqpqueue | `Connector` | `Backend` |
| private tags | `<module>:connector::built`, `::selected`, `::under` | `<module>:store::…` or `<module>:backend::…` |

Files named `connector.go` follow their type: `store.go` or `backend.go`. Godoc, test names, generated mocks and the
`frame.proto` comments in broadcast's and queue's `framepb` (regenerated) follow too. Error messages change with them:
"duplicate connector name", "invalid connector name" and "layered connector beneath a layered connector" become the
store or backend wording. The `mode` key and `ErrUnknownMode` keep their names; `mode`'s doc text is rewritten ("names
the store that keeps the locks", "names the backend that carries broadcasts").

### 2. Lock's and cache's Store merges the opener

```go
type Store interface {
    Open(ctx context.Context) error // dial and prove reachable; building the store opened nothing
    // the existing operations, unchanged
    Close(ctx context.Context) error
}
```

Building a store still costs nothing: constructors keep their inputs, and `Open` builds clients and dials, so a store
the mode doesn't select opens nothing, as a connector did. The `Locker` and the `Cache` call `Open` once at start and
`Close` once at stop. Alternative considered: keep `Store` as the working interface and rename the opener
(`StoreOpener`); rejected, since it keeps a plumbing word and two types for one idea.

**Not started.** The `Locker` and the `Cache` now hold their store from construction, so a nil store no longer means
"not started". Each keeps an opened flag, set under its mutex once `Open` succeeds and cleared at the start of stop;
no new store operation starts outside that window, which keeps `ErrNotStarted` refusing calls without reaching the
store and gives the redis stores' fields, set in `Open`, a safe hand-over to the goroutines that use them. The core
doesn't drain: an operation already in flight when stop begins (a run's keep-alive refresh or final release, a `Get`
or `Put` past the check) may still reach the store during or after `Close`, as it could with connectors. A store's
operations must then never panic or race; an error or a harmless success (as `Local`, `Memory` and `Discard` give)
are both fine; both `Store` godocs say so. The core doesn't call `Close` after a failed `Open` or `OpenOver`, so a
failed open releases what it acquired.

**Reopening.** The same store is opened at every start, so `Open` may be called again after `Close` and must reopen
cleanly. In cache, a `Layered` store is opened by `OpenOver`, never `Open`.

**In-process stores.** Lock's `Local`, cache's `Memory` and `Discard`, and the fakes are stores whose `Open` does
nothing. `Memory` builds its otter cache lazily on first use under a `sync.Once`, as `lock.Local` does, so
`NewMemory` stays cheap and its direct users (cachetiered's L1, cachetest's store beneath a layer and its fake,
cache's own tests and README) keep working without an `Open`. Its `Close` empties it, so a start begins empty, as
today's connector, which built a fresh `Memory` per start, gave, except for a write racing the stop, which can land
after the emptying and survive into the next start.

**Layers.** In cache, `Layered` becomes a store opened over another: `Under() string` and
`OpenOver(ctx, under Store) error`, with the core still opening the store beneath first, never calling a layered
store's `Open`, and closing the store beneath after the layer. cachetiered's `ErrOpenedAlone` keeps its meaning:
`Open` on a tiered store fails with it.

**Suites.** The conformance suites take `func(t *testing.T) lock.Store` and `func(t *testing.T) cache.Store`, open
what it returns, and open a layered store over a fresh `cache.Memory`; cachetest's flush case builds two stores by
calling the function twice, as it does today. The "Open must return a store" check, its godoc sentence and its
nil-store test doubles go, since `Open` returns no store.

### 3. Broadcast's and queue's Connector is a rename

`Backend` keeps the connector's shape: broadcast's `OpenPublisher` and `OpenSubscriber`, queue's halves and policy
checks. Only names change.

### 4. Specs change by delta, scenarios by remove and add, Purpose lines by hand

Requirements that only reword are MODIFIED (RENAMED first where the heading changes). OpenSpec won't rename a
scenario inside a MODIFIED requirement, so a requirement with a scenario naming a connector is REMOVED and ADDED back
with the new wording; where its heading wouldn't otherwise change, the added heading is reworded slightly
(broadcast's "A sender's own subscribers run unless they opt out", "The heartbeat check"). A delta can't change a
spec's Purpose, so the five Purpose lines naming a connector (lock, cache, locktest, broadcast, queue) are edited by
hand when the change archives. No requirement's behaviour changes.

## Risks / Trade-offs

- [Every consumer of the four cores breaks at once] → pre-1.0 minor bumps; old releases keep building against their
  pinned versions until a consumer upgrades; each README's usage shows the new names.
- [The workspace sweep stays red between tier merges] → `make sweep` builds every module against its siblings'
  working trees, so after tier 1 the ten modules built on the cores fail to compile in the workspace until tier 2 and
  3 land, and after tier 2 the six tier 3 modules do. CI runs each module with `GOWORK=off` against published
  versions, so it stays green; each tier's sweep is expected to fail only in the later tiers' modules (as
  rework-negotiation-chain's did).
- [Merging lock's and cache's two types changes every store module's shape, not only its name] → behaviour is
  pinned by the existing tests and both conformance suites, which run against every store in tier 3.
- [The core READMEs describe the doubles' next release] → between tier 1's and tier 2's releases, the Test Helpers
  and usage text in lock's, cache's, broadcast's and queue's READMEs names the tier 2 doubles' API (`ProvideStore`,
  `Hub.Backend`), which no released double has yet.

## Migration Plan

Three pull requests: tier 1, the four cores; tier 2, the four test doubles, once the cores are published; tier 3, the
six stores and backends, once the doubles are published. The change archives on tier 3's branch. Consumers outside
the repo upgrade by renaming: `ProvideConnector` → `ProvideStore` or `ProvideBackend`, `Params.Connector` →
`Params.Store` or `Params.Backend`, and for lock and cache stores `Open(ctx) (Store, error)` → `Open(ctx) error` on
the store itself.

## What happened

- Shipped in four pull requests rather than three: tier 1, the cores (#125); tier 2, the test doubles (#126); an
  interim PR releasing redislock 0.2.0 alone (#127, Saif's call, since rediscache's tests take a real redislock lease);
  and tier 3, the other five stores and backends with the archive. The tiers took 2, 1 and 1 review rounds; every
  fix is listed under Review fixes.
- Deviations from the plan: the suites gained a reopen case, kept a nil check from open and catch a repeated store
  (the reopen case is in both suite specs); the redis and tiered stores hold per-open state behind an atomic pointer
  and fail calls made before a first open; httpbroadcast carries a golang.org/x/net security bump.
- The five spec Purpose lines were edited by hand at archive (task 3.12). No open follow-ups.

## Rollup at archive

No new docs page: `docs/lock.md`, `docs/cache.md`, `docs/broadcast.md` and `docs/queue.md` take the new words in tier
3, and lock's and cache's pages say a store is built cheaply and opened at start (Decision 2). The five spec Purpose
lines are edited by hand at archive (Decision 4).

## Review fixes

Tier 1, review round 1 (wording only, no behaviour change):

1. Both `Store` godocs and the opened-flag comments no longer promise operations run only between `Open` and `Close`:
   the core starts none once stop begins, but one in flight may reach the store during or after `Close` and must fail
   safely (Decision 2, Not started). No draining added.
2. Both `Store.Open` godocs say `Open` may be called again after `Close` and must reopen cleanly (Decision 2,
   Reopening); lock's and cache's READMEs say the same.
3. cache's `Store` godoc names `Layered.OpenOver` as how a layered store opens.
4. `cache.Memory`'s godoc and README say `Close` empties it and a write racing the stop may survive into the next
   start; the restart test is unchanged.
5. lock's README `ProvideStore` row says annotations are for the constructor's inputs only, matching its godoc.

Tier 1, review round 2 (nits):

1. The in-flight wording allows an error or a harmless success after `Close`, matching `Local`, `Memory` and
   `Discard`; only panics and races are ruled out (godocs and READMEs).
2. Both `Store.Open` godocs and `Layered.OpenOver` say a failed open releases what it acquired, since the core
   doesn't call `Close` after it (godocs and READMEs).
3. `Memory.Close` skips emptying a `Memory` whose entries were never built, through a flag set inside the `sync.Once`;
   the short-line godocs in `memory.go` and `cache.go` are rewrapped.

Tier 2, review round 1 (nits):

1. locktest's shared-store test returns a fresh wrapper over the shared `lock.Local` from each open call, whose
   `Close` leaves the `Local` open, as cachetest's prefix store does; the `Conformance` godoc says "stores over a
   backend shared with other tests".
2. cachetest's flush case fails saying so when open returns the same store twice (compared when the type is
   comparable), rather than blaming `Flush`.
3. Both suites gain "a closed store opens again and works": close the opened store, open it again (cachetest's layered
   store over its memory store, closed and reopened beneath it), then acquire a free name, or put and read back a
   value, pinning Decision 2's Reopening for tier 3. Broken stores that fail once closed prove the case catches them.
4. Both suites keep a nil check straight after calling open ("open returned no store"), with a broken nil-store kind
   in each test file, so a nil fails with a message rather than a recovered nil-pointer panic. This reverses Decision
   2's dropping of the nil-store doubles: `Open` returns no store now, but `open` still can.
5. cachetest's `Fake` godoc, package doc and README say it keeps values across the app's stops, unlike
   `cache.Memory`, whose `Close` empties it.
6. broadcasttest's `backend` methods take `b` as their receiver.
7. cachetest opens the fresh `cache.Memory` beneath a layered store before `OpenOver`, as cache does, and closes it if
   the layer's open fails; the godoc and README say the flush case doesn't check a layer's effect on the store
   beneath, since each opened layer sits on a fresh memory store of its own.

Tier 3, the redislock dependency (Saif's decision):

1. rediscache's TestACacheKeySparesALockOfTheSameName uses redislock, which rediscache requires at its published
   v0.1.0, so with `GOWORK=off` the test needs the old `Open`, and the workspace sweep the new one. An interim PR,
   committed from origin/main, releases redis/redislock 0.2.0 alone (the module and its root README row); once it's
   published, rediscache's requirement moves to v0.2.0 and the test calls `locks.Open(ctx)` (task 3.11a). Until then
   the test stays on v0.1.0 and the sweep fails in rediscache only.

Tier 3, review round 1 (nits):

1. redislock's and rediscache's `Store` and cachetiered's `Store` hold their per-open state behind an atomic pointer
   (the client, or the opened layer), since a call in flight across a stop may read it while the next start's open
   replaces it. A call before the first successful open returns an unexported not-opened error instead of panicking,
   and `Close` then returns nil; the godocs say an open must succeed first. Each module tests that a never-opened
   store's calls fail and its `Close` succeeds, without a panic.
2. The redis stores' `Close` godocs say a call still in flight fails with an error, go-redis's closed-client error or
   a connection error, rather than naming only the first.
3. cachetiered tests that reopening starts with an empty L1, reading L2's changed value, and that a drop another
   replica broadcasts after the reopen reaches the new layer.

Tier 3, security fix carried by the tier:

1. http/httpbroadcast raises golang.org/x/net from v0.63.0 to v0.64.0 for GO-2026-7051 (reached through the publish
   half's http.Client.Do and idna's ToASCII), which would fail CI's vulncheck on a module tier 3 touches. x/net's own
   requirement moves golang.org/x/crypto from v0.59.0 to v0.60.0. httpbroadcast's VERSION stays at the planned 0.2.0.

Noted, not acted on: a write in flight across an in-process stop and restart can leave a stale copy in the new L1;
it predates this change and needs a restart with a call in flight across both.
