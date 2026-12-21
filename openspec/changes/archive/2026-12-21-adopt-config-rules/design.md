# Design

## Context

See proposal.md for why. The constitution (openspec/config.yaml, "Config vs developer-time wiring" and fx integration) already holds the target rules, with two transitional sentences that keep every module on its old config and wiring until "its family's config change". fx/fxwiring v0.1.0 is released and offers what the modules need: `For`, `CheckName`, `NameTag`, `InstanceGroupTag`, `Instance`, `Singleton`, `Settings[S]`, `AsSettings[S]`, `Declare`, `CheckNames`, `Choose` and five sentinels (fx/fxwiring/README.md, docs/wiring.md). The proof ports in `.scratch/2026-12-17-add-fxwiring-proof/` moved redisclient (instance shape) and password (singleton shape) onto it without changing its API.

The shapes this change meets, on origin/main today:

- Named-instance helpers provide a consumer constructor's Config privately and build from it: `ProvideClient`/`ProvideServer(name, constructor, anns...)` in httpserver, httpclient, httprestclient, llmclient, redisclient, postgresclient, mysqlclient, amqpclient; `ProvideServer(name, config, handlers/services...)` in httprouter and grpcserver; httpopenapi wraps httprouter's with a second, developer `Spec` constructor. Each also has a standalone `Provider func(cfg Config, ...)`.
- Composite configs squash an inner module's Config: httprouter and grpcserver over httpserver, httprestclient over httpclient, httpbroadcast's publish and subscribe sections over httpclient and httpserver; llmclient holds an `http` httpclient section; amqpqueue, redislock, rediscache and redisbroadcast hold a `client` section.
- Cores register their local backend inside `Module` (`lock/module.go:15`, `queue/module.go:18`, `broadcast/module.go:14`, `cache/module.go:14-15`), and `mode`/`default` is required config that must name a registered one.
- cache's operator config declares instances, by listing them under a driver's section (`memory`, `redis`, `tiered`); code looks them up with `Caches.Cache(name)`. httpratelimit and jwt look limiters and issuers up by name, matched ignoring case, from operator maps.
- amqpqueue publishes without the mandatory flag, so a send to a queue that doesn't exist is confirmed and dropped (`amqp/amqpqueue/sender.go:80`).
- Names are checked per module, allowing capitals and dots; tags already have fxwiring's format, `<module>:<purpose>:<name>`.

## Goals / Non-Goals

**Goals:**

- Every module that has named instances, singleton developer settings or a declared set wires it through fxwiring, under the four rules, the declared-set rules and the mode rule, so the constitution's transitional sentences can go.
- One breaking minor release per module, in three dependency tiers.

**Non-Goals:**

- No new operator keys beyond the instance-keyed cache shape, and no new capability. A key moves; it isn't redesigned.
- Modules whose config the four rules leave where it is (telemetry, tlsconfig, crypt, configloader, kernel, kernelrun and the rest) aren't touched.
- Runners keep `fx.ParamTags` (the constitution's exception); configloader's own `ErrInvalidName` checks the app's name, a different rule, and stays.
- Modules that build another module's client or server for themselves (redislock, rediscache, redisbroadcast, amqpqueue, httpbroadcast, and httphealth's health server) build it with that module's default developer settings; none gains a field to tune them. Promoting one later is cheap.
- amqpqueue doesn't check at startup that declared queues exist on the broker, and broadcast gets no `DeclareTopic`; both are follow-ups for when a real app needs them.

## Decisions

### 1. One change, three tiers, one release per module

Modules move in dependency order, each tier a pull request merged and released before the next starts, since CI builds each module with `GOWORK=off` against its siblings' published versions:

- **Tier 1** (needs only fxwiring v0.1.0): httpserver, httpclient, redisclient, postgresclient, mysqlclient, amqpclient, lock, broadcast, queue, cache, password, httpauth.
- **Tier 2**: httprouter, grpcserver, httprestclient, llmclient, httphealth, httpbroadcast, amqpqueue, redislock, redisbroadcast, and the doubles testing/locktest, cachetest, broadcasttest, queuetest, httpclienttest.
- **Tier 3**: httpopenapi, httpratelimit, cachetiered, rediscache, testing/llmclienttest, testing/httproutertest.
- **Then**: the create-go-project skill, against the tier 3 releases, and the constitution's transitional sentences go in that pull request.

A fresh implementer takes each tier from the ticked tasks, since thirty modules in one context would overflow it, and first confirms the tier from each module's go.mod requires: a module that needs a same-tier sibling's new API moves down a tier. queue requires broadcast only for a test of broadcast's frame descriptor, which this change leaves alone, so queue stays in tier 1; redislock runs testing/locktest's conformance suite, and the lock names locktest uses keep their signatures, so redislock can build against locktest's current release in tier 2; if it can't, redislock moves to tier 3 and rediscache, which builds redislock's locks, to a fourth. Until a module's dependants are released, a service mixing old and new minors can fail to compile (an old redislock calling a new redisclient Provider), so services upgrade after tier 3.

Alternatives: the family-by-family changes would release each module once but upgrade a service four times; moving the wiring first and the config later would release every module twice. Either way the reviewed design would be split across several changes that share most of their decisions.

### 2. A named instance's Spec is its Config plus its Settings

```go
type Settings struct { // developer settings; zero fields mean the defaults
	ConnectTimeout time.Duration
	// ...
}

type Spec struct {
	Config Config
	Settings
}

redisclient.ProvideClient("cache", func(c AppConfig) redisclient.Spec {
	return redisclient.Spec{Config: c.Redis, Settings: redisclient.Settings{ConnectTimeout: 2 * time.Second}}
})
```

- `ProvideX(name, spec, ...)` wires through `fxwiring.Instance(name, spec, build, ...)`; the consumer's constructor returns the Spec, and the standalone Provider takes the Spec in place of the Config, its other parameters unchanged (httpserver's handler moves into its Spec, which already carries it).
- Per-instance developer settings that are Options or Spec fields today join the Settings, since the constitution allows one struct per instance: httpserver's `WithDrainDelay`, `WithTLSReloadInterval` and `UnencryptedHTTP2` become `Settings.DrainDelay`, `TLSReloadInterval` and `UnencryptedHTTP2`, and the `WithReloadInterval` of httpclient, redisclient, postgresclient, mysqlclient and amqpclient becomes `Settings.ReloadInterval`. Under fx they were set by decorating the Provider, for every instance at once; in Settings they're per instance. `WithName` stays an Option: it's the instance's identity, which the helper passes itself. httpserver's Spec is `Spec{Config, Settings, Handler}`. grpcserver turns on unencrypted HTTP/2 for its server whatever its embedded httpserver Settings say, as it does today, since plaintext gRPC needs it; the field is documented as ignored on gRPC servers.
- Settings fields carry no `mapstructure` tags, since nothing decodes them; an error about one names its Go field path (`Settings.Pool.ConnMaxLifetime`), never a key that no longer exists.
- `Config` stays a named field, so the operator part is still the struct configloader fills and validates. The developer fields form an exported `Settings` struct embedded in the Spec, so a composite embeds its inner module's Settings as its Config already embeds the inner Config: `httprouter.Settings` embeds `httpserver.Settings`, `grpcserver.Settings` embeds `httpserver.Settings`, `httprestclient.Settings` embeds `httpclient.Settings`, and `llmclient.Settings` has an `HTTP httpclient.Settings` beside its `HTTP httpclient.Config`.
- A moved field keeps its Go name and its sub-struct (`Settings.Pool.ConnMaxLifetime`), and its `Default*` constant and resolver method move with it, so the defaults don't change.
- httpopenapi keeps its call shape, `ProvideServer(name, spec, docSpec, handlers...)`: `spec` returns an `httprouter.Spec`, and `docSpec` returns httpopenapi's own Spec, whose developer fields move into an embedded `httpopenapi.Settings` beside its Config, so it has the shape the constitution states.
- A composite wires the consumer's constructor through `Instance` once, with a build that returns the checked Spec under a per-instance action tag (`name:"httprestclient:spec::built:<name>"`), so the consumer still gets `ErrInvalidBuild`, the name check and the declared set. The inner `ProvideX` takes it through its anns (`fx.ParamTags(builtTag)`) and converts it to the inner Spec, and the composite's own build is a plain constructor taking that tag and the inner instance's tag by `fx.ParamTags`, the constitution's exception for constructors fxwiring doesn't wire. This is today's private-config pattern (`http/httprestclient/client.go:35-62`, `http/httprouter/server.go:24-44`) with the config replaced by the checked Spec; it needs no change to fxwiring, and tier 2 proves it on httprestclient before the other composites (httprouter, grpcserver, llmclient, httpopenapi) follow it.
- Operator config is still checked when it loads. Developer settings, and checks that span both (CORS `*` with credentials, CSRF SameSite `none` without Secure), are checked where the instance is built (the Provider, `New`, or the build behind ProvideX), failing with an error naming the setting; the checks themselves don't change. Under fx, a command that never builds the instance doesn't report them, as a developer value can't differ between environments.

Alternative: developer fields directly in the Spec (`Spec{Config: c.Redis, ConnectTimeout: ...}`), as first sketched. It reads one level shorter, but a composite can't embed its inner module's developer fields without also embedding a second Config, which it would have to ignore or overwrite.

### 3. A singleton's settings go through Singleton

password, broadcast, queue, amqpqueue, httpbroadcast, httpratelimit and cache take a `Settings` struct through `WithSettings`/`AsSettings`, built on `fxwiring.Settings[S]`/`AsSettings[S]`, and `New` takes it beside the Config. A module whose `Module` provides several constructors from the same settings (broadcast's Broadcaster and Receiver, queue's Producer and Worker) builds `Module` with `wiring.Singleton` over a function taking `Settings` and returning a private resolved-settings value, which its constructors take from the graph. That needs no change to fxwiring.

### 4. What moves where

The four rules, applied as settled during exploration. Keys are as written today; "Settings" is the module's Settings, in the Spec for an instance module.

| Module | Stays operator config | Moves to developer wiring |
|---|---|---|
| httpserver | host, port, tls, shutdown_timeout, trusted_proxies, public_endpoint | Settings: read_timeout, read_header_timeout, write_timeout, idle_timeout |
| httpclient | tls, proxy, external | Settings: timeout, dial_timeout, keep_alive, tls_handshake_timeout, response_header_timeout, idle_conn_timeout, max_idle_conns, max_idle_conns_per_host, max_conns_per_host |
| httprouter | httpserver's, cors.enabled, cors.allow_origins, csrf.cookie_domain, csrf.cookie_secure, csrf.trusted_origins | Settings: httpserver's, body_limit, context_timeout, cors.allow_methods, cors.allow_headers, cors.allow_credentials, cors.expose_headers, cors.max_age, csrf.enabled, csrf.token_length, csrf.token_lookup, csrf.context_key, csrf.cookie_name, csrf.cookie_path, csrf.cookie_max_age, csrf.cookie_http_only, csrf.cookie_same_site |
| grpcserver | httpserver's, reflection | Settings: httpserver's, max_message_size, max_call_duration |
| httprestclient | httpclient's, base_url | Settings: httpclient's, retry_count, retry_wait_time, retry_max_wait_time, retry_allow_non_idempotent |
| llmclient | provider, model, options, base_url, api_key, requests_per_minute, http (httpclient's) | Settings: timeout, max_retries, max_output_tokens, http (httpclient's) |
| redisclient | addrs, user, password, tls, master_name, cluster, sentinel_user, sentinel_password, database, pool.max_conns, pool.min_idle_conns, pool.max_idle_conns | Settings: connect_timeout, read_timeout, write_timeout, pool.conn_max_lifetime, pool.conn_max_idle_time |
| postgresclient | host, port, user, password, database, tls, pool.max_conns, pool.min_idle_conns | Settings: params, connect_timeout, pool.conn_max_lifetime, pool.conn_max_idle_time, pool.health_check_period |
| mysqlclient | host, port, user, password, database, tls, pool.max_conns, pool.max_idle_conns | Settings: params, connect_timeout, read_timeout, write_timeout, pool.conn_max_lifetime, pool.conn_max_idle_time |
| amqpclient | addrs, user, password, vhost, tls | Settings: connect_timeout, heartbeat, reconnect_interval |
| password | memory, max_concurrent | Settings: iterations, parallelism |
| broadcast | mode | Settings: queue_size, heartbeat_interval, heartbeat_timeout |
| queue | mode, concurrency, queues.\<name\>.concurrency | Settings: handler_timeout, max_attempts, retry_delay, retry_max_delay, on_exhausted (global defaults); per handler, a Policy (Decision 8) |
| lock | mode | nothing |
| cache | cache.\<name\>.store, cache.\<name\>.memory.max_size | Settings: default |
| cachetiered | cache.\<name\>.tiered.max_size | the instance's InstanceSettings: under, max_ttl |
| rediscache | cache.\<name\>.redis.key_prefix, cache.\<name\>.redis.client (redisclient's) | nothing |
| redislock, redisbroadcast | key_prefix or channel_prefix, client (redisclient's) | nothing |
| amqpqueue | client (amqpclient's) | Settings: retry_tiers |
| httpbroadcast | publish.service, publish.port, publish.pre_shared_keys, httpclient's under publish, httpserver's under subscribe, subscribe.pre_shared_keys, subscribe.peer_name | Settings: publish.retry_attempts, publish.retry_max_delay, subscribe.body_limit |
| httpratelimit | default, limiters.\<name\>.every, limiters.\<name\>.burst | Settings: store |
| httpauth (jwt) | issuers.\<name\>.jwks_url, issuer, audiences | per issuer, IssuerSettings: leeway |
| httphealth | httpserver's | httpserver's developer keys, at httpserver's defaults |

httpopenapi keeps its operator keys (`server_urls`). `public_endpoint` and `external` stay operator config (Saif, at proposal review): whether a server faces outside traffic follows the operator's ingress, and whether a client's target is outside the system follows its `base_url`, so rule 2 applies before rule 3, as docs/telemetry.md argues. `params` stays developer wiring (Saif): the code relies on values such as `time_zone`, and environments are separated by the operator's `database`, not by schema.

### 5. Declared sets, choices and the name rule

Each module keeps `var wiring = fxwiring.For("<module>")` and re-exports exactly the fxwiring sentinels its errors can carry:

- named-instance modules (httpserver, httpclient, httprouter, grpcserver, httprestclient, the four data clients, httpopenapi): `ErrInvalidName`, `ErrInvalidBuild`;
- lock, broadcast, queue: `ErrInvalidName`, `ErrUndeclared`, `ErrChoiceRequired`, `ErrNothingDeclared`;
- cache and llmclient: all five;
- httpratelimit, httpauth: `ErrInvalidName`, `ErrUndeclared`;
- httphealth: `ErrInvalidName`.

fxwiring's declared groups are its own, and `Choose` takes the declared names as an argument, so each module also keeps the set it reads at runtime or passes to `Choose` in its own registry, fed by the same helpers that call `wiring.Declare`; `wiring.Declare` is there for `CheckNames`. lock, broadcast and queue read their backends from their registration groups, as today, and need no `wiring.Declare` for them.

| Module | Kind | Declared by | Checked or chosen by operator config |
|---|---|---|---|
| lock | store | ProvideStore, ProvideLocal | mode, by Choose |
| broadcast | backend | ProvideBackend, ProvideLocal | mode, by Choose |
| queue | backend | ProvideBackend, ProvideLocal | mode, by Choose |
| queue | handler | ProvideHandler | queues, by CheckNames: an entry must name a queue handled here |
| queue | queue | ProvideHandler, DeclareQueue | Send refuses others |
| cache | store | ProvideStore, ProvideMemory, ProvideDiscard | cache.\<name\>.store, by Choose per instance |
| cache | instance | ProvideInstance, cachetiered.ProvideInstance | the keys under cache, by CheckNames; Settings.Default, by Choose |
| llmclient | provider | ProvideProvider | each client's provider, by Choose |
| httpratelimit | limiter | DeclareLimiter | limiters, by CheckNames; Limiter refuses others |
| httpauth | issuer | DeclareIssuer | issuers, by CheckNames; Verifier refuses others; a declared issuer with no entry fails startup |
| named-instance modules | instance | ProvideX | nothing (instances aren't named in operator config) |

- `ErrUnknownMode`, `ErrUnknownName`, `ErrUnknownQueue`, `ErrUnknownProvider` and `ErrUnknownIssuer` are removed; their cases fail with the fxwiring sentinels, naming the config key and the declared names. `ErrUnknownClient` (httpclient) and `ErrUnknownServer` (httpserver, grpcserver) stay: they catch code naming code, such as middleware for a client nobody provided.
- httpauth adds a sentinel for a declared issuer with no config entry, since its `jwks_url`, `issuer` and `audiences` have no defaults.
- Duplicate registrations keep their module sentinels (`ErrDuplicateStore`, the duplicate-backend errors, `ErrDuplicateHandler`, `ErrDuplicateProvider`), since fxwiring's `Declare` collapses a repeated name rather than refusing it. cache, whose stores and instances become separate, adds `ErrDuplicateInstance` for an instance declared twice and `ErrPinnedStore` for a pinned instance given another store; a layer over a layer keeps `ErrLayeredUnder`.
- A lookup checks a name's form before its declaration, everywhere: `Caches.Cache`, `Limiter` and `Verifier` refuse a name with a capital or a dot with `ErrInvalidName`, as queue's `Send` and `Broadcast` refuse a malformed name before an undeclared one. llmclient's providers are declared under their own kind, not wired as instances, so a client named after its provider (`anthropic`) doesn't collide with it.
- queue's `DeclareQueue` checks its name with `ErrInvalidQueue`, as handlers and `Send` do. A `queues` entry naming a queue with no handler in the app fails with `ErrUndeclared`, naming `queues.<name>`, even for a queue the app sends to.
- `Broadcast` checks a topic's form (`ErrInvalidTopic`, `ErrReservedTopic`) before checking that it's subscribed, and a refused broadcast sends nothing. A subscriber that skips its own process's messages still counts, and so does every subscriber in a graph whose receiver isn't run.
- Limiter and issuer names match exactly; configloader already lowercases map keys, and declared names are lowercase.
- Instance and declared names follow fxwiring's rule (lowercase letters, digits, `-`, `_`). queue's `ErrInvalidQueue` keeps its rule, which is already that one, because backends also return it.
- broadcast topics aren't an fxwiring declared set: the set is the topics the app's subscribers subscribe to, and `Broadcast` refuses any other with `ErrUndeclared`. Topics keep broadcast's rule (letters, digits, `-`, `_`, `.`, with `broadcast.` reserved), because they never reach operator config, which is what fxwiring's lowercase rule protects. broadcast and queue cost one lookup in a set fixed at startup per send.

Alternative for queues only sent to: leave them undeclared and rely on the broker. amqpqueue can't tell a missing queue from a present one, so a misspelt name loses messages without an error; only the memory backend reports `ErrNoRoute`.

### 6. Local backends are options the developer lists

`lock.ProvideLocal()`, `queue.ProvideLocal()`, `broadcast.ProvideLocal()`, `cache.ProvideMemory()` and `cache.ProvideDiscard()` register what each core's `Module` used to register itself. They're functions returning an `fx.Option`, like `queue.ProvideRunner()`, because the names `Local`, `Memory` and `Discard` already belong to the exported types they register; an app upgrading without one fails startup with `ErrNothingDeclared`, naming the module.

### 7. cache's config is keyed by instance

```yaml
cache:
  sessions:
    store: redis
    redis:
      key_prefix: app
      client:
        addrs: [redis:6379]
  limiter:            # store is required here: memory and redis are both wired
    store: memory
    memory:
      max_size: 64MiB
  hot:                # declared in code as tiered over sessions
    tiered:
      max_size: 16MiB
```

```go
type CacheStores struct {
	Redis  rediscache.Config  `mapstructure:"redis"  validate:"-"`
	Tiered cachetiered.Config `mapstructure:"tiered" validate:"-"`
}

type AppConfig struct {
	Cache cache.Config[CacheStores] `mapstructure:"cache"`
}

fx.Options(
	cache.Module, cache.ProvideMemory(), rediscache.Module, cachetiered.Module, redisclient.Module,
	cache.ProvideInstance("sessions"),
	cache.ProvideInstance("limiter"),
	cachetiered.ProvideInstance("hot", cachetiered.InstanceSettings{Under: "sessions", MaxTTL: time.Minute}),
	cache.WithSettings(cache.Settings{Default: "sessions"}),
	cache.ProvideConfig(func(c AppConfig) cache.Config[CacheStores] { return c.Cache }),
)
```

- `cache.Config[S]` maps instance names to an instance config holding `store`, cache's own `memory` section and the app's `S`, squashed. cache can't import its stores, since they import cache, so the struct naming them is the app's, as today's `CacheConfig` is. configvalidator already treats `,squash` on an exported named field as flattening (`config/configvalidator/keys.go:35`), and tier 1's first cache task proves mapstructure and configloader decode it; if they can't, the app embeds a non-generic `cache.InstanceConfig` in its own struct instead, and the rest stands.
- A section for a store the app's `S` doesn't name is an unknown key at load. Store sections carry `validate:"-"` and the chosen store validates its own, as rediscache does today, so an unchosen, incomplete section fails nothing. An instance may keep sections for wired stores it doesn't choose, so environments can differ by `store` alone.
- `cache.ProvideConfig` hands each store its instances' sections, keyed by the `mapstructure` tag of `S`'s fields, in one reflection pass at startup, so the app needs one line, not one projection per store. A field of `S` whose tag names no registered store fails startup with `ErrUndeclared`, naming the field and the registered stores; a field whose type isn't the section type its store takes fails startup with `ErrInvalidBuild`, naming both types; a registered store with no field in `S` is fine, and its instances get zero sections.
- A store registers by name with a constructor returning a factory that builds one instance's Store from the instance's name and its section, absent sections being zero. Every instance's factory runs at startup, building but not opening it, so a check across a store's instances (rediscache's unique key prefixes) fails startup. rediscache and cachetiered stop building one store per entry of their own section (`ProvideStores` goes) and build one per instance that resolves to them.
- `cache.ProvideStore(name, constructor)` registers a store instances may choose; `cache.ProvidePinnedStore(name, constructor)` registers one that serves only instances pinned to it, such as tiered and cachetest's fake, so registering it doesn't make every plain instance name its store. `cache.ProvideInstance(name, cache.PinStore(store))` declares an instance pinned to a store; `cachetiered.ProvideInstance(name, cachetiered.InstanceSettings{Under, MaxTTL})` is that plus the instance's settings.
- cache provides the resolved default as an exported `cache.DefaultInstance` value, holding the default's instance name and its store, from which the default `*cache.Cache` is built. cachetest's fake keeps backing the default cache without the app's config or settings changing, and without adding to the declared instances, which would change how an unset `Default` resolves: it registers a pinned store and decorates `cache.DefaultInstance` to an instance of its own on that store, as it decorates `cache.Config.Default` today. That instance isn't declared, so asking for it by name fails like any undeclared name.
- cache's logs and metrics label a cache with `cache.instance`, renamed from `cache.store` in this release (Saif, at proposal review), since `store` now names the backend; cachetiered's drop counts and logs follow.
- An instance's `store` resolves among the wired stores by `Choose`, at startup for every declared instance whether or not something uses it; a declared instance with no entry resolves the same way with its store's defaults, so an app with only `cache.ProvideMemory()` needs no cache config. Only the chosen store's section waits until the instance opens.
- A tiered instance is declared in code with its store pinned, `under` and `max_ttl` in its InstanceSettings, because they set the staleness bound; its `store`, when given, must be `tiered`, and anything else fails startup. The tiered store serves only instances pinned to it and isn't among a plain instance's choices, so wiring cachetiered doesn't make every plain instance name its store.
- `Settings.Default` resolves like a mode: unset, the only declared instance; with several declared, required; with none declared, startup fails with `ErrNothingDeclared`.
- httpratelimit's `Settings.Store` names a declared instance; unset means the default, as today.

Alternative: one `instances:` map with a `driver` key per instance, or the per-driver sections of today with instance names checked. Keying by instance matches code declaring instances, and makes `store` a per-instance choice resolved like `mode`.

### 8. queue's policy is the handler's

`queue.Settings` holds the global policy defaults; `ProvideHandler[T](queue, constructor, queue.WithPolicy(queue.Policy{...}))` sets one handler's, field by field over the globals, and replaces `WithTimeout`. The operator's per-queue config keeps only `concurrency`, under a type of its own, since `Policy` becomes the developer's. `on_exhausted` becomes a typed developer value with the same two choices.

### 9. The constitution

In the final pull request, openspec/config.yaml:

- drops the bullet "A module moves to the rules above in its family's config change; until then it keeps its current config and wiring, and an unrelated change to it doesn't move it.";
- drops the sentence "A module moves to fxwiring, and to the name rule above, in its family's config change; until then it keeps its own wiring." from the fxwiring bullet;
- in the developer-settings bullet, replaces "takes them in the Spec its constructor returns, beside the operator's Config (httpopenapi.Spec)" with "takes a constructor returning the instance's Spec: the operator's Config in its Config field, beside the module's Settings embedded in it, which a composite module's Settings embeds as its Config embeds the inner Config";
- in "Choosing how to expose a type", item 2, replaces "takes a Config" with "takes a Config, or the Spec holding one";
- in the instance-names bullet, replaces "every name a module declares" with "every name operator config can give", and adds "Names that never reach operator config, such as broadcast topics, keep their module's own rule.";
- in the validation bullet, replaces "fx-wired constructors trust their input." with "fx-wired constructors trust the Config, which was validated where it was loaded, and check the Settings, which nothing else checks."

The tier 1 and tier 2 pull requests leave the transitional sentences in place, so the constitution stays true of what's merged.

## Risks / Trade-offs

- [The proposal and its review are large: about thirty modules, each with a spec delta] → the design is three patterns, one table of keys and one table of declared sets; most deltas apply them mechanically, and review attention goes to Decisions 2, 5, 7 and 8.
- [Tier 1 finds a shape fxwiring can't wire] → an fxwiring minor goes first as its own pull request, and tier 1 waits for its release.
- [A key moves and a service's environment variable for it is ignored silently, while the same key in a file fails at load] → every touched README gets an upgrade note listing the keys it moved and where they went.
- [A service upgrades without listing a local backend, or with a name holding a capital or a dot] → both fail startup loudly, naming the module and the name; the upgrade notes say so.
- [Tuning operators set on a store's client today, such as `lock.redis.client.read_timeout`, has no new home] → the defaults are relaxed (the constitution's timeout rule), and a store gains a client Settings field when a real deployment needs one.
- [Modules release one tier at a time, so for a few days some are on the new rules and some on the old] → a service upgrades once tier 3 is out; the README upgrade notes and the module versions say which release moved.
- [Every Send and Broadcast pays a set lookup] → one map lookup on a set fixed at startup, beside an encode and a network write.
- [An app whose commands build different graphs from one shared config file fails a command whose graph lacks a declaration the shared config names (a sending-only command with `queues.<name>.concurrency`, a cache instance only another command declares, an admin command that broadcasts without listing the subscribers)] → the create-go-project scaffold builds one graph for every command and picks the runners to run (kernelrun), so every command declares the same set; an app that splits its graph declares, in each graph, what the shared config names. The README upgrade notes say so.
- [Checks on settings that used to fail at load now fail only when the instance is built, and an instance is built only where it's injected] → a developer value is the same in every environment, so the app's own tests that build the instance catch it before deployment.

## Migration Plan

1. Tier 1 merges and releases; tier 2 starts on the published versions; then tier 3; then the skill and the constitution edit.
2. A service upgrades every touched module together, then: moves its constructors to return Specs and its developer keys into Settings; lists its local backends; declares its cache instances, sent-to queues, limiters and issuers; reshapes its cache config by instance; renames any name with a capital or a dot; and drops the moved keys from its config files and environment.
3. Rollback is pinning the previous minor of every touched module; no data or wire format changes.

Durable rationale to roll into docs at archive, each into its topic's doc: why cache config is keyed by instance and resolves `store` per instance, with pinned stores (docs/cache.md); why sent-to queues are declared and policy is the handler's (docs/queue.md); why broadcast topics come from subscribers and keep their own rule (docs/broadcast.md); why a Spec embeds Settings and how a composite re-exposes its checked Spec (docs/wiring.md).

## What happened

### Tier 1

- No tier 1 module needed another's new API, so none moved tier (task 1.1); queue keeps requiring broadcast v0.1.1 for its frame test. configloader decodes `cache.Config[S]` with the app's struct squashed into the instance config, so the non-generic fallback wasn't needed (task 8.1).
- Deviation from Decision 3: broadcast's and queue's Modules are `wiring.Singleton` over `NewReceiver` and `NewWorker` directly, with no private resolved-settings value, since only one constructor in each uses the settings (the Broadcaster and the Producer read none). So a command that only sends never builds the Worker and doesn't report bad queue Settings; that's Decision 2's rule for settings checked where the instance is built, not a new gap.
- httpauth: an issuer declared twice fails startup with its own `ErrDuplicateIssuer`, whatever the settings, by Decision 5's rule that duplicate registrations keep module sentinels; fxwiring's `Declare` alone would collapse the repeat and leave two leeways to pick from.
- cache keeps `NewCaches`, `CachesParams` and `NamedStore`, so Caches is built without fx over instances given by name, as httpratelimit's README and tests do; its names follow the same rule (`ErrInvalidName`, `ErrDuplicateInstance`). `StoreGroup` and `ProvideStores` are gone: they were fx internals used only by rediscache and cachetiered, which tier 3 moves to store factories. NewCaches takes only the instances' stores by name, not the default instance: Caches doesn't hold the default, which fx resolves after Caches and a double may replace. The plan for task 18.3 is that httpratelimit takes the default `*cache.Cache` beside Caches, for an unset store setting: Module provides it under fx, and a standalone app passes `caches.Cache(name)`, so a double replacing the default is honoured, as httpratelimit's delta spec's "default cache" requires.
- queue: one queue's operator entry under `queues` is `queue.Limits` (its concurrency), since `Policy` is the developer's; an undeclared send is traced and counted with `error.type` `undeclared`.
- Spec modules report problems in two shapes, each its family's. httpclient joins its Config's and Settings' problems into one error ("validating spec"), as its delta spec requires, and httprestclient and llmclient follow it in tier 2. httpserver and the four data clients check the Config, then the Settings ("validating config", then "validating settings"), and httprouter, grpcserver and httpopenapi follow httpserver.
- Every Settings reload interval refuses a negative value under `Settings.ReloadInterval` (data clients included, matching httpclient's and httpserver's), since a negative setting fails the build whether or not TLS or a password is set.

### Tier 1 review, round 1

- cache: `ProvideConfig` panicked on a constructor returning `*cache.Config[S]`, since the pointer's method set holds the value methods; it now requires a map type and fails with `ErrInvalidBuild`, naming the type.
- httpserver: `Settings` no longer exports `Validate`. Promoted onto `Spec`, it made `configvalidator.Validate(&spec)` skip the Config's own checks, and tier 2's Settings embedding it would have had theirs skipped too. An unexported check the Provider calls keeps `ErrNegativeTimeout`, `ErrNegativeDrainDelay` and `tlsconfig.ErrNegativeReloadInterval` under their `Settings.X` keys. broadcast's singleton `Settings.Validate` stays: nothing embeds it.
- queue: the undeclared-queue and undeclared-handler errors say "none declared" and "none handled" for an empty list; the declared-queue registry uses its own tag, `group:"queue:queue::sendable"`, apart from fxwiring's declared group; the "Attempts beyond the broker's limit" scenario has its test; Local's godoc names ProvideLocal.
- cache's open failures name the instance, "opening cache instance <name>", matching the `cache.instance` label; a store with no instance still reads "opening cache store".
- Comment lines written past 120 columns are rewrapped.

### Tier 1 review, round 2

- cache: the default cache no longer compares stores to tell the resolved default from a double's replacement, which opened and closed a store of a type == can't compare twice, and could panic on one holding an uncomparable value. The DefaultInstance Module resolves carries an unexported mark a replacement's literal leaves unset, and only an unmarked one is a replacement.
- broadcast: whether a Receiver needs heartbeats comes from its backend being Local, not from the mode string, so a Receiver built by hand over Local with no mode stays ready. A Producer, Broadcaster, Receiver or Worker built by hand labels its telemetry with the mode as given; Module resolves an unset one first.
- broadcast: a broadcast refused because no subscriber has its topic is traced and counted under the fixed destination invalid with error.type undeclared, as queue records an undeclared send.
- httpauth: collectDeclarations takes an fx.In Params struct, as the constitution's Params rule asks of every provided constructor.
- queue (Saif's call, two groups): a handler provided straight into HandlerGroup was never declared, so a send to its queue and a `queues` entry for it failed. ProvideHandler now puts its built handlers in a private group only the Worker reads, so they're still built only with the Worker; HandlerGroup holds handlers provided directly, which count as handled queues and are therefore built in every command that lists Module. The handled set is ProvideHandler's registered names plus HandlerGroup members' names: it feeds the Producer's sendable queues, and an Invoke checks the `queues` entries against it while the app is built, failing with ErrUndeclared naming `queues.<name>`, in place of fxwiring's `Declare` and `CheckNames`, which could disagree with what the Worker runs. Reading HandlerGroup in every command was the alternative, at the cost of building every ProvideHandler constructor, and its dependencies, in send-only commands.

### Tier 1 review, round 3

- broadcast: Module resolved its mode only when something needed its Config, so an app with no backend, an undeclared mode, an unset mode among several or a backend name registered twice started cleanly until something injected the Broadcaster or Receiver. Module now selects the backend while the app is built, with an fx.Invoke taking the selected Backend, as lock and queue do.
- queue: the build-time check over the handled queues also checks the form of each HandlerGroup handler's queue name, failing the build with ErrInvalidQueue in every command, since ProvideHandler checks its own names and HandlerGroup's otherwise reached only Send and the Worker.

### Tier 1 review, round 4

- cache: DefaultInstance no longer holds the default's store, which Decision 7 said it did. Module resolves it as the default's name with a nil store, meaning the declared instance's own; a non-nil store is a replacement on that store, whether a double builds a new value or changes the one it's given (round 2's unexported mark ignored the second); a name alone, store nil, makes that declared instance the default, and one naming nothing declared fails startup with ErrUndeclared. Round 2's guarantee holds: an unreplaced default is the named cache, opened and closed once, whatever the store's type. The cache delta's requirement says so.
- cache: memory is reserved for cache's own store, since every instance's entry holds the memory section; ProvideStore or ProvidePinnedStore under it fails startup with ErrInvalidBuild, where a foreign memory store got the wrong section type and panicked in reflect.
- cache: a field of the app's store sections matches a registered store ignoring case, as mapstructure decodes it and configloader lowercases keys, so an untagged Redis field is the redis store's section rather than an ErrUndeclared.

### Tier 1 review, round 5

- cache: sections reached through a struct squashed into the app's store sections were dropped without a word. Of the two fixes offered, walking into squashed structs and failing startup on one, the walk is the simpler for apps and barely more code: such sections are matched, handed to their stores and checked like direct ones, and errors name them by Go path (Shared.Redis).
- cache: PinStore("") pinned nothing, since only a non-empty pin was checked; PinStore now records that it was given, and an empty pin fails startup with ErrInvalidName as its godoc says.
- httpauth: the names constructor CheckNames provides and the configured-issuer check take fx.In Params structs, the declared settings under their static name tag, as the constitution's Params rule asks.

### Tier 1 review, round 6

- broadcast: round 2 decided locality from the backend's type alone, so a Local behind a wrapper, registered as local, waited for heartbeats it never gets. A Receiver now skips heartbeats when its backend is Local or its resolved mode is local, keeping round 2's hand-built case.
- queue: the Producer describes its declared queues once, in NewProducer, instead of sorting them on every refused send, a path input may drive.
- Noted, not acted on: a pointer embedded and squashed in the app's store-sections struct, which the walk into squashed structs leaves out, since section structs are values; broadcast reporting its Settings' tag problems and its cross-field check in two passes, so a tag failure hides the cross-field one; jwt's leeway checked only when its issuer's verifier is built, which Decision 2 accepts for settings; and NewCaches given a nil store, which no caller passes.

### Tier 2

- No tier 2 module needs another tier 2 module's new API, so none moved tier (task 11.1). The only tier 2 sibling any of them requires is testing/locktest, from redislock, and redislock builds against locktest's current release, v0.2.0, with lock v0.4.0 selected.
- The composite pattern works on httprestclient over httpclient as Decision 2 describes, with no fxwiring change (task 11.2): `wiring.Instance` with a build checking the whole Spec under `name:"httprestclient:spec::built:<name>"`, httpclient's ProvideClient converting it through `fx.ParamTags`, and the REST client built by a plain constructor taking that tag and httpclient's. Two details Decision 2 didn't spell out. The inner Settings is embedded with `mapstructure:",squash"`, the one mapstructure tag on a Settings field: nothing decodes it, but configvalidator names a field by it, and without it an embedded field's problem reads Settings.Settings.Timeout rather than the promoted Settings.Timeout the delta specs name. And ProvideClient checks the name itself before wiring, so an invalid name fails once, naming the composite, rather than once per layer.
- httprouter, grpcserver and llmclient follow the same composite shape, with the squash-embedded inner Settings (llmclient's is a named `HTTP` field, so its problems read Settings.HTTP.X) and the name checked before wiring. httprouter's and grpcserver's `Instance` build passes the Spec through unchecked, where httprestclient's checks it: every server built from it goes through the module's own Provider, which checks it whole, while httpclient's client of a REST client's name can be injected without the REST layer. Neither Provider checks the embedded httpserver Settings; httpserver's Provider does when it builds the server.
- httprouter: the CORS and CSRF sections keep their operator fields in Config and gain CORSSettings and CSRFSettings siblings in Settings. The checks spanning both fail the router's build under the setting: `*` with credentials under Settings.CORS.AllowCredentials, SameSite none without csrf.cookie_secure under Settings.CSRF.CookieSameSite. CORS settings are checked only with cors.enabled, CSRF settings only with Settings.CSRF.Enabled, and csrf.trusted_origins whether or not CSRF is on.
- llmclient: providers aren't passed to `wiring.Declare`: their registration group feeds `Choose`, as lock's stores do, and nothing checks operator names against them. Under fx the resolved provider is written into the Spec's Config.Provider before the vendor Provider runs, so the Provider and telemetry see it; a client built without fx labels its telemetry with Config.Provider as given, as tier 1's broadcast does, and New with no Params.Provider fails with ErrNothingDeclared. The HTTP-timeout and embedder checks run only in the client's build, so an app injecting only the httpclient client of an LLM client's name doesn't report them. llmclient doesn't require configloader, so its "developer keys in a config file" scenario is tested over the config's mapstructure keys, as password's is.
- httphealth's checks aren't instances, so it uses only `CheckName` and `NameTag`; the health server runs at httpserver's default Settings. httphealth doesn't require configloader, so its "No developer keys in the config" scenario is tested over the Config's mapstructure keys, as llmclient's is.
- httpbroadcast and amqpqueue reach their backend through broadcast's and queue's `ProvideBackend`, which `wiring.Singleton`'s result can't feed, so each Module is `wiring.Singleton` over a function wrapping the Settings in a private value, beside `ProvideBackend(mode, newBackend)` taking it: Decision 3's private resolved-settings pattern, with one constructor. New takes the Settings and checks them, reporting under Settings.X (Settings.Publish.RetryAttempts, Settings.RetryTiers[i]). The cores build every registered backend, so a bad setting fails startup whichever mode is chosen, where the moved keys used to fail at load or when a half opened.
- redislock, redisbroadcast and amqpqueue: with the clients' tagged keys moved into their Settings, nothing beneath these modules' Configs carries a validate tag, so a tag failure can no longer hide the key prefix's or the tiers' problem; the workaround that re-added it, and the two tests for it, are gone. amqpqueue's tests reconnect quickly through a decorated amqpclient.Provider, since the backend no longer takes a reconnect interval.
- testing/cachetest's Option decorates cache.DefaultInstance to an undeclared instance of its own with the fake as its store, and registers no pinned store, where Decision 7 says it registers one: since tier 1's round 4, a DefaultInstance with a non-nil store is itself the replacement on that store, and a pinned store that no instance pins to would never be built. The fake is registered under no name, so no instance can choose it, which is what the cachetest delta asks.
- testing/queuetest's and broadcasttest's spies accept undeclared queues and unsubscribed topics, which only the cores refuse; their fx examples list ProvideLocal(), since queue's and broadcast's Modules select a backend while the app is built even when a spy replaces the sender.
- testing/locktest is unchanged (task 15.2): its tests pass against lock's tier 1 release in workspace mode, since it uses only lock.Store, lock.ProvideStore and lock.Config.Mode, and its fake selects itself by decorating the mode, so lock.Module no longer registering the local store doesn't reach it.

### Tier 2 review, round 1

- amqpqueue's and httpbroadcast's New take `(s Settings, p Params)`, as broadcast.NewReceiver and queue.NewWorker do and the constitution orders a singleton's inputs, with the Config in Params; amqpqueue's Params holds the Config again, as in 0.2.0. Their private settings carriers share one pair of names, `supply` returning `supplied`. amqpqueue's settings test gains an AsSettings case.
- httpbroadcast's Module godoc and README say broadcast builds every registered backend, so invalid Settings fail startup whichever backend the mode selects, and its README describes PublishConfig, SubscribeConfig and Config.Validate as operator config. TestUnselectedBackendBindsNothing also counts httpclient Provider calls, since the "Not selected" scenario says no client is built.
- llmclient's and httprestclient's READMEs say New and the Provider check the whole Spec, Settings included; llmclient's openai and anthropic Modules say the provider is also chosen by a client whose config names none while it's the only one registered.
- The httprouter delta's "Routers without fx" says the server settings a router's settings embed are checked by httpserver's Provider when it builds the server, as the Provider does.
- httprestclient's duplicate-name test asserts the error names the client; llmclient's constructor-returns-a-config test covers ProvideEmbedder too.
- Noted, not acted on: httprouter and grpcserver report the Config's problems, then the Settings', rather than together, which is tier 1's per-family rule for httpserver's family; and httprouter's Config.Validate is skipped when a tag on its squashed httpserver Config fails, which is configvalidator's existing rule for a Validator above a failed tag.

### Tier 3

- No tier 3 module requires another tier 3 module, so none moved tier (task 17.1). httpopenapi and testing/httproutertest require httprouter v0.15.0 and httpserver v0.11.0; httpratelimit cache v0.6.0, httpserver v0.11.0 and testing/cachetest v0.4.0; cachetiered broadcast v0.5.0, cache v0.6.0, testing/broadcasttest v0.3.0 and testing/cachetest v0.4.0; rediscache cache v0.6.0, redisclient v0.3.0, redislock v0.3.0 and testing/cachetest v0.4.0.
- testing/llmclienttest's code is unchanged (task 19.3): its tests pass against httpclienttest's tier 2 release in workspace mode, since it uses only httpclienttest's answers and Body, which kept their signatures. Its README examples, which llmclient 0.3.0 made stale by putting MaxRetries in Settings and having ProvideClient's constructor return a Spec, move to the Spec as a docs-only patch, 0.1.0 to 0.1.1; both examples compile and pass against llmclient 0.3.0, httpclienttest 0.3.0 and llmclienttest 0.1.0.
- rediscache registers its store through cache.ProvideStore with a factory whose closure records each non-empty prefix's instance, so the duplicate check runs as cache builds the instances resolving to redis, in name order, and names both as cache.<a>.redis and cache.<b>.redis; an instance resolving to another store never reaches it. A section's problems are keyed cache.<name>.redis.<key>, as cache's memory section is keyed. With redisclient's timeouts in its Settings, nothing beneath rediscache's Config carries a validate tag, so the workaround that re-added the prefix's problem after a client tag failure, and its test, are gone, as in redislock.
- cachetiered: ProvideInstance declares the instance through cache.ProvideInstance with PinStore("tiered") and supplies its InstanceSettings in a private group the store's factory reads (review round 1 makes an instance pinned to tiered without ProvideInstance fail startup). An unset, undeclared or layered under still fails when a cache uses the instance, by cache's check of a layer, rather than at build. Drops keep matching the instance beneath ignoring case, so a drop from a replica on an earlier version still lands. The "L2 isn't operator config" scenario is tested over Config's mapstructure tags, since cachetiered doesn't require configloader, and, since its tests don't list rediscache, "A tiered instance needs no store key" with a store of the test's own beside memory, and "Another store for a tiered instance" with memory. The tests' stand-in sender app subscribes to Topic, since broadcast 0.5.0 refuses a topic no subscriber in the app subscribes to.
- httpratelimit: DeclareLimiter feeds wiring.Declare, for CheckNames over limiters, and its own group, group:"httpratelimit:limiter::supplied", which Params.Declared takes as queue's Producer takes its sendable queues; a limiter declared twice counts once, since a limiter carries no settings to disagree on. New takes (s Settings, p Params), with Params.Cache the default *cache.Cache and Params.Caches used only for a set Settings.Store, whose failure wraps cache's ErrUndeclared naming Settings.Store. The "store key fails at load" scenario is tested over the Config's mapstructure keys, as httphealth's is, since httpratelimit doesn't require configloader.
- Deviation from Decision 2: httpopenapi passes its router spec constructor to httprouter.ProvideServer as it is, rather than wiring it through an Instance of its own. httpopenapi stands in for httprouter.ProvideServer and provides that same server, while the composite pattern is for modules that build a different thing over an inner one; httprouter.ProvideServer takes no annotations, so 11.2's inner step couldn't reach it anyway, and httpopenapi's router spec is httprouter's own Spec, so nothing is converted. httprouter's Instance gives the name check, the declared set and ErrInvalidBuild, and httpopenapi re-exports httprouter's ErrInvalidName and ErrInvalidBuild, so a documented server fails startup exactly as httprouter does.
- httproutertest: a duplicate server under NewHandler now fails on fxwiring's instance marker before the server's name tag, so NewHandler's godoc, README and test say "the name is already wired". The root Provider decoration's comment no longer cites httphealth's drain delay.
- Noted, not acted on: under fx, httpratelimit's Module always takes the default *cache.Cache, so with Settings.Store naming another instance the default instance still opens with the app, unused by the limiters; building the replacement cache lazily would need an export from cache, and an app with a default cache it never uses is rare.


### Tier 3 review, round 1

- httpratelimit: a Settings.Store naming no declared cache instance failed only when a handler asked for a limiter, where the delta says it fails startup. Module is now wiring.Singleton over a function carrying the Settings, Decision 3's private resolved-settings pattern, with New behind a provided constructor and an fx.Invoke that asks Caches for a set Store's cache while the app is built, failing with ErrUndeclared in every command, a handler or not. Asking opens that instance with the app, as a handler asking for a limiter would; cache has no way to check a name without handing out its cache.
- cachetiered: an instance pinned to tiered through cache.ProvideInstance, without cachetiered.ProvideInstance, built with zero settings and failed only when used, naming an empty instance beneath. The factory now fails startup for it with cache.ErrUndeclared, naming cachetiered.ProvideInstance.
- cachetiered: InstanceSettings.Under's godoc and the README say cache matches it exactly while drops from other replicas match it ignoring case, so a drop from a replica on an earlier version still lands. The README's fx example lists redisbroadcast's Module, and its lead-in and the note on the subscriber say a broadcast backend must be listed, since broadcast 0.5.0 registers none and fails startup with ErrNothingDeclared.
- cachetiered and rediscache: New checks the instance name by cache's rule, lowercase letters, digits, "-" and "_", through fxwiring's CheckName, failing with cache.ErrInvalidName as cache.NewCaches and ProvideInstance do, where it accepted capitals and dots; the Params godoc and README rows say so.
- rediscache: the store's open test asserts the client is built from a redisclient Spec whose Settings are zero, as the README's "redisclient's default developer settings" says.
- httpopenapi: the package doc and Register's godoc say the Settings' path and middleware, as the README does, and the README's upgrade note points to httprouter 0.15.0's for the router keys that leave a documented server's config.
- Noted, not acted on: httpratelimit still opens the default instance when Settings.Store names another, as recorded above; rediscache gives no way to set its redis client's developer settings, by the non-goal that stores build their clients at their module's defaults; and an unused tiered instance with a bad Under passes startup, as recorded above, since cache checks a layer's instance beneath only when a cache uses it.

### Final review

- Constitution wording added at the final review, beyond Decision 9's edits. The instance-names bullet says queue names follow the same rule but fail with queue's own ErrInvalidQueue, which its backends also return, matching Decision 5, which keeps queue's sentinel. The developer-settings bullet says a helper that declares a name, rather than building a client or server from operator config, takes the name's settings as a value, as the shipped jwt.DeclareIssuer and cachetiered.ProvideInstance do.

### Archive

- The change shipped in four pull requests: tier 1 (#154), tier 2 (#155), tier 3 (#156), and the skill, constitution, docs and this archive in the last.
- The rationale the Migration Plan flags went to each topic's doc: docs/cache.md already carried instance-keyed config and pinned stores after task 21.3; docs/queue.md gained why queues are declared, even ones only sent to; docs/broadcast.md why topics come from subscribers and keep their own rule; docs/wiring.md why a Spec holds the Config and embeds the Settings, and how a composite re-exposes its checked Spec.
- Follow-ups left out on purpose: amqpqueue's passive check that declared queues exist on the broker, broadcast's DeclareTopic for apps that broadcast without subscribers, and a client Settings field on the stores that build their own clients (redislock, rediscache, redisbroadcast, amqpqueue, httpbroadcast); each waits for a real app that needs it.
