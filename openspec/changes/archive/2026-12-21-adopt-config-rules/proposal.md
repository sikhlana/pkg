# Proposal

## Why

The constitution now splits operator config from developer wiring by four rules, has code declare every name operator config may give, and has modules wire themselves through fx/fxwiring, but every module still carries the old split: contract values such as CSRF's `context_key` are operator config, cores register local and in-memory backends behind the developer's back, and every module with named instances hand-writes its own name check, tags and invalid-name sentinel. Moving every module at once gives each module one breaking release and each service one upgrade, where the planned family-by-family changes would have upgraded services four times.

## What Changes

- **BREAKING** Every module that builds named instances (httpserver, httpclient, httprouter, grpcserver, httprestclient, llmclient, redisclient, postgresclient, mysqlclient, amqpclient) takes a constructor returning a `Spec` that holds the operator's `Config` and the developer's settings, and its standalone Provider takes the `Spec` too. Keys the four rules call developer wiring leave `Config` for the `Spec`: dependency timeouts and connection lifetimes, CORS and CSRF contract keys, `body_limit`, `context_timeout`, `max_message_size`, retry policy, `max_output_tokens` and the like (design.md lists every key). Per-instance developer settings that are Provider options today (httpserver's drain delay, TLS reload interval and unencrypted HTTP/2, the clients' reload interval) join the Settings.
- **BREAKING** Singleton modules with developer settings take a `Settings` struct through `WithSettings`/`AsSettings`: password (`iterations`, `parallelism`), broadcast (`queue_size`, heartbeats), queue (global retry and timeout policy), amqpqueue (`retry_tiers`), httpbroadcast (retries, `body_limit`), httpratelimit (`store`), cache (`default`).
- **BREAKING** No core registers a backend implicitly: lock, queue and broadcast stop registering their local backend, and cache its memory and discard stores. The developer lists `lock.ProvideLocal()`, `queue.ProvideLocal()`, `broadcast.ProvideLocal()`, `cache.ProvideMemory()` or `cache.ProvideDiscard()`, and `mode` resolves among what's listed: the only one when unset, required when several are, and startup fails when none is.
- **BREAKING** Cache config is keyed by instance: `cache.<name>.store` picks a wired store, resolved like a mode, beside sections keyed by store name (`cache.<name>.redis`, `.memory`, `.tiered`). Instances are declared in code; an instance may keep sections for wired stores it doesn't choose; a tiered instance is declared in code with its store pinned. rediscache and cachetiered build one store per instance that chooses them.
- **BREAKING** Names code relies on are declared in code, and operator config names only declared ones: cache instances, queues (including queues only sent to, through `queue.DeclareQueue`), httpratelimit limiters (`DeclareLimiter`) and jwt issuers (`DeclareIssuer`, with leeway as the issuer's developer setting). `Send` refuses an undeclared queue, `Limiter` and `Verifier` an undeclared name, and `Broadcast` a topic no subscriber in the app subscribes to. Limiter and issuer names stop matching ignoring case.
- **BREAKING** cache's logs and metrics label a cache `cache.instance`, renamed from `cache.store`, since `store` now names the backend.
- **BREAKING** Instance and declared names are lowercase letters, digits, `-` and `_`, matched exactly, checked through fxwiring; names with capitals or dots now fail startup. broadcast topics keep their own rule.
- **BREAKING** `ErrUnknownMode` (lock, queue, broadcast), `ErrUnknownName` (cache), `ErrUnknownQueue` (queue), `ErrUnknownProvider` (llmclient) and `ErrUnknownIssuer` (httpauth) give way to fxwiring's `ErrUndeclared`, `ErrChoiceRequired` and `ErrNothingDeclared`, which each module re-exports with `ErrInvalidName` and, where a consumer writes a spec constructor, `ErrInvalidBuild`. llmclient's `provider` resolves like a mode, per client.
- The constitution drops its two transitional sentences, since no module is left on the old rules, and states the Spec's shape. The create-go-project skill re-scaffolds against the new releases; its spec states nothing the change alters.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `httpserver`, `httpclient`, `httprouter`, `grpcserver`, `httprestclient`, `redisclient`, `postgresclient`, `mysqlclient`, `amqpclient`: instances built from a Spec, the developer keys moved out of operator config, the stricter name rule.
- `llmclient`: as above, plus `provider` resolving like a mode among declared providers.
- `lock`, `broadcast`, `queue`: no implicit local backend, `mode` resolution, developer settings; queue's declared queues and per-handler policy; broadcast's subscribed-topic check.
- `cache`: instance-keyed config, instances declared in code, per-instance store resolution, `default` as a setting, memory and discard as opt-in stores.
- `cachetiered`, `rediscache`: built per instance that chooses them, under the instance-keyed config; cachetiered's `under` and `max_ttl` as developer settings.
- `httpratelimit`: declared limiters, exact names, `store` as a setting.
- `httpauth`: declared issuers, exact names, leeway as a developer setting.
- `password`: `iterations` and `parallelism` as settings.
- `amqpqueue`, `httpbroadcast`: their policy keys as settings.
- `redislock`, `redisbroadcast`: registration under the declared-backend rules.
- `httphealth`, `httpopenapi`: the stricter name rule and the Spec-built server they ride on.
- `cachetest`, `queuetest`, `broadcasttest`, `httpclienttest`, `httproutertest`: the doubles follow their cores' changed behaviour. locktest and llmclienttest state nothing that changes, and change only if their cores' releases require it.

## Impact

Tier 1, needing only fx/fxwiring v0.1.0:

- http/httpserver, http/httpclient, redis/redisclient, postgres/postgresclient, mysql/mysqlclient, amqp/amqpclient: exported API changes (Spec, Provider, ProvideX's constructor, sentinels).
- lock, broadcast, queue: exported API changes (ProvideLocal and sentinels; broadcast's and queue's Settings; queue's Policy and DeclareQueue; broadcast's and queue's Config lose keys).
- cache: exported API changes (generic Config, ProvideInstance, PinStore, ProvideConfig, ProvideStore and ProvidePinnedStore as store factories, DefaultInstance, Settings, ProvideMemory, ProvideDiscard, sentinels) and its telemetry label.
- password, http/httpauth: exported API changes (Settings; DeclareIssuer, IssuerSettings, sentinels).

Tier 2, needing tier 1's releases:

- http/httprouter, grpc/grpcserver, http/httprestclient, llm/llmclient: exported API changes (Spec, sentinels).
- amqp/amqpqueue, http/httpbroadcast: exported API changes (Settings; Config loses keys).
- http/httphealth, redis/redislock, redis/redisbroadcast: internals only, plus the name rule.
- testing/cachetest, testing/broadcasttest, testing/queuetest, testing/httpclienttest: exported API changes only where their cores' types change. testing/locktest changes only if lock's release requires it.

Tier 3, needing tier 2's releases:

- http/httpopenapi, http/httpratelimit, cache/cachetiered, redis/rediscache: exported API changes.
- testing/llmclienttest, testing/httproutertest: exported API changes only where their cores' types change.

Then, after tier 3's releases: skills/create-go-project. Repo docs: openspec/config.yaml; docs/cache.md, queue.md, password.md, data-clients.md, config.md, llm.md and http.md, whose rationale the change makes false; and each touched module's README with an upgrade note. No new dependency. Operator config files for every service using these modules change: moved keys fail at load as unknown keys, while a stale environment variable for one is ignored.
