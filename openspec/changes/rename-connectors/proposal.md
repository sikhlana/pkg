# Proposal

## Why

Four modules call their pluggable part a "connector", a plumbing word that says nothing about what it is. Lock and
cache plug in a place that keeps state, which their domains call a store; broadcast and queue plug in the transport
that carries messages, which theirs call a backend. Each module should use its own domain's word, in code, docs and
config docs, before more consumers build on the current names.

## What Changes

- **BREAKING** `lock` and `cache`: the `Connector` interface and the `Store` it opens merge into one `Store`, which
  gains `Open(ctx) error`: building a store costs nothing, opening it dials and proves it reachable, as `Connector.Open`
  did. `ProvideConnector` becomes `ProvideStore`, `ConnectorGroup` `StoreGroup`, `ErrDuplicateConnector`
  `ErrDuplicateStore`, `Params.Connector` `Params.Store`. In cache, `Layered` becomes a store opened over the store
  beneath it (`OpenOver(ctx, under Store) error`); `Memory`, `Discard` and lock's `Local` are stores themselves.
- **BREAKING** `broadcast` and `queue`: `Connector` becomes `Backend`, `ProvideConnector` `ProvideBackend`,
  `ConnectorGroup` `BackendGroup`, `ErrDuplicateConnector` `ErrDuplicateBackend`, each `Params.Connector`
  `Params.Backend`, and `queue.Memory.Connector()` (which `queuetest.Hub` aliases) `Memory.Backend()`. A backend's
  halves (broadcast's publisher and subscription, queue's sender and receiver) keep their names; the frame protos'
  comments follow, regenerated.
- **BREAKING** the modules built on them rename to match: `redislock.Store`, `rediscache.Store`, `cachetiered.Store`,
  `redisbroadcast.Backend`, `httpbroadcast.Backend` and `amqpqueue.Backend` replace their `Connector`;
  `broadcasttest.Hub.Backend` replaces `Hub.Connector`; locktest's and cachetest's `Conformance` take a function
  returning a `Store`.
- The operator config key `mode` stays as it is: no deployment's config changes.
- Specs, READMEs (the root README's rows included) and `docs/` use "store" for lock and cache and "backend" for
  broadcast and queue. Archived changes keep their history.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `lock`, `cache`, `broadcast`, `queue`: requirements that name connectors now name stores or backends; the behaviour
  is unchanged.
- `locktest`, `cachetest`, `broadcasttest`, `queuetest`: the same rename in the suites' and fakes' requirements.
- `redislock`, `rediscache`, `cachetiered`, `redisbroadcast`, `httpbroadcast`, `amqpqueue`: the same rename in their
  registration and contract requirements.

## Impact

Every touched module's exported API changes, so each takes a minor bump (pre-1.0, breaking):

- tier 1, the cores: `lock` 0.2.0 → 0.3.0, `cache` 0.1.2 → 0.2.0, `broadcast` 0.3.0 → 0.4.0, `queue` 0.2.1 → 0.3.0;
- tier 2, the test doubles: `testing/locktest` → 0.2.0, `testing/cachetest` → 0.2.0, `testing/broadcasttest` → 0.2.0,
  `testing/queuetest` → 0.2.0;
- tier 3, the stores and backends: `redis/redislock` → 0.2.0, `redis/rediscache` → 0.2.0, `cache/cachetiered` →
  0.2.0, `redis/redisbroadcast` → 0.2.0, `http/httpbroadcast` → 0.2.0, `amqp/amqpqueue` → 0.2.0.

Behaviour, config and wire formats don't change. `queue` keeps requiring the `broadcast` release it has, since it uses
none of the renamed API. `mysqlclient`'s and `docs/data-clients.md`'s "connector" is the MySQL driver's own type and
stays. No new dependencies.
