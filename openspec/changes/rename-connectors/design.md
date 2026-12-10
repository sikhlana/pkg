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
no store method is called outside that window, which keeps `ErrNotStarted` refusing calls without reaching the store
and gives the redis stores' fields, set in `Open`, a safe hand-over to the goroutines that use them.

**In-process stores.** Lock's `Local`, cache's `Memory` and `Discard`, and the fakes are stores whose `Open` does
nothing. `Memory` builds its otter cache lazily on first use under a `sync.Once`, as `lock.Local` does, so
`NewMemory` stays cheap and its direct users (cachetiered's L1, cachetest's store beneath a layer and its fake,
cache's own tests and README) keep working without an `Open`. Its `Close` empties it, so each start begins empty, as
today's connector, which built a fresh `Memory` per start, gave.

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

## Migration Plan

Three pull requests: tier 1, the four cores; tier 2, the four test doubles, once the cores are published; tier 3, the
six stores and backends, once the doubles are published. The change archives on tier 3's branch. Consumers outside
the repo upgrade by renaming: `ProvideConnector` → `ProvideStore` or `ProvideBackend`, `Params.Connector` →
`Params.Store` or `Params.Backend`, and for lock and cache stores `Open(ctx) (Store, error)` → `Open(ctx) error` on
the store itself.

## Rollup at archive

No new docs page: `docs/lock.md`, `docs/cache.md`, `docs/broadcast.md` and `docs/queue.md` take the new words in tier
3, and lock's and cache's pages say a store is built cheaply and opened at start (Decision 2). The five spec Purpose
lines are edited by hand at archive (Decision 4).
