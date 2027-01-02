# Proposal

## Why

Modules that pick one of several backends say it in different ways. lock, queue, broadcast and dialer call the key `mode`, while cache says `store` and filesystem `driver`, each after the thing it picks. Three modules take their whole config section in one call and check it; the other three have the app hand over each backend's section separately, and can't tell that one names a backend nobody listed. cache also has an unnamed default cache beside its named ones, and queue can reach only one broker. Nothing outside this repo uses these modules' changed parts yet, so the config can change now without breaking a deployment.

## What Changes

One rule for every module that picks a backend. An **entry** is a key naming the backend, beside one section per backend under the backend's own name. A module an app has one of takes one entry; a module an app has several of takes a map of entries by name.

- **BREAKING** The key that picks is called what it picks: `store` in lock, `backend` in broadcast, queue and dialer, in place of `mode`. cache's `store` and filesystem's `driver` stay. An unset key still picks the only one listed.
- **BREAKING** lock and broadcast, which an app has one of, take their whole section through `ProvideConfig`, as cache, filesystem and dialer do. A section for a backend the app doesn't list fails startup. Only the backend picked is built, and only once something uses it, so a section's problems show under their full key, such as `lock.redis.key_prefix`.
- **BREAKING** queue is keyed by broker: `queue.<broker>.backend`, `.concurrency`, `.queues.<name>` and a section per backend. Code declares each broker, and every handler, declared queue and runner names its broker. A component asks for a broker's sender by name. An app can use several brokers at once, the same queue name on two of them included. Spans, metrics and logs carry the broker's name.
- **BREAKING** lock's and queue's in-process option is called `memory`, in place of `local`, as cache and filesystem call theirs. broadcast's stays `local`: it keeps nothing, and sends nothing out of the process.
- **BREAKING** cache has no default cache. Every cache is asked for by its name; `Settings`, `DefaultInstance` and the injected `*cache.Cache` go.
- **BREAKING** httpratelimit names the cache instance it keeps its buckets in, always: `Settings.Store` becomes `Settings.Cache` and is required.
- **BREAKING** The doubles follow. cachetest's fake replaces the cache instance a test names, rather than the default cache, locktest's fake replaces the app's store without touching its config, and the queuetest and broadcasttest hubs register the new way.
- The wiring each of cache, filesystem and dialer copied to take an app's config moves into fxwiring, and putting a section's problems under its key into configvalidator.
- The constitution states the rule, and drops the word "mode" from it.

Out of scope: llmclient's `provider` key and its untyped `options` map, which follow in a change of their own.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `fxwiring`: an app's config is taken and checked in one call; a module with one instance registers factories that take no name; the wording of a choice.
- `configvalidator`: problems found in a part can be put under the key that holds it.
- `lock`: `store` picks the store; `memory` in place of `local`; sections are checked against the stores listed; a double can replace the store.
- `broadcast`: `backend` picks the backend; only the one picked is built; sections are checked against the backends listed.
- `queue`: brokers declared by name, each on its own backend; handlers, declared queues, runners, checks and telemetry per broker; `memory` in place of `local`.
- `cache`: no default cache; a double replaces a named instance's store.
- `dialer`: `backend` in place of `mode`.
- `redislock`, `redisbroadcast`, `httpbroadcast`, `amqpqueue`: registration, the key that picks them, and where their sections' problems are reported.
- `httpratelimit`: the cache instance is always named.
- `locktest`, `cachetest`, `queuetest`: the doubles' new wiring.

## Impact

Four tiers, each a pull request on the previous tier's releases.

Tier 1:

- fx/fxwiring: exported API grows.
- config/configvalidator: exported API grows.

Tier 2:

- lock, broadcast, queue, cache, dialer: exported API changes.
- filesystem: internals only.
- cmd/pkg: internals only, the recipe text and the baked module overviews.
- llm/llmclient: README only, whose example of a queue consumer calls `queue.NewHandler`.

Tier 3:

- testing/locktest, testing/broadcasttest, testing/queuetest, testing/cachetest: exported API changes.

Tier 4:

- redis/redislock, redis/redisbroadcast, http/httpbroadcast, amqp/amqpqueue: exported API changes (`New` takes the section as an argument and checks it).
- http/httpratelimit: exported API changes.
- dialer/socks5dialer, ssh/sshdialer, redis/rediscache, cache/tieredcache, schedule: tests, READMEs, comments and requirements only.

Repo files: openspec/config.yaml; docs/broadcast.md, cache.md, config.md, layout.md, llm.md, lock.md, queue.md, rate-limiting.md and wiring.md; the root README's rows for lock and queue. No new dependency. An operator's config file with an old key fails at load as an unknown key, while an old environment variable, such as `MY_SVC_LOCK_MODE`, is ignored without a word.
