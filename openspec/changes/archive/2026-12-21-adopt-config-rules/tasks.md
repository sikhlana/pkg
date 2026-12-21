# Tasks

Each module's implementation task follows design.md (Decisions 2 to 8 and the tables) and the module's delta spec, adds `go.saifmahmud.name/pkg/fx/fxwiring v0.1.0` to its requires where it wires through fxwiring, keeps every moved key's default, and lands tests for each changed scenario, run with `-run <Test> -v` so they're seen to run. "Verify" means the constitution's chain on that module: `make -C <module> fix`, `make -C <module> lint` (the no-fix run), `make -C <module> test` (go test -race ./...) and `make -C <module> vulncheck`, all passing. Each tier is its own pull request; tiers 2 and 3 start only once the previous tier's releases are tagged and served by proxy.golang.org.

## 1. Tier 1: confirm the tier

- [x] 1.1 Confirm from each tier 1 module's go.mod requires that none needs another tier 1 module's new API (design.md Decision 1), and record any module moved down a tier in design.md

## 2. Tier 1: http/httpserver

- [x] 2.1 Wire ProvideServer through fxwiring.Instance with a Spec (Config, an embedded Settings holding read_timeout, read_header_timeout, write_timeout, idle_timeout and, from today's Options and Spec field, DrainDelay, TLSReloadInterval and UnencryptedHTTP2, and the Handler), make the Provider take the Spec, keep public_endpoint in Config, re-export the sentinels design.md Decision 5 lists for it, check names through fxwiring and keep ErrUnknownServer; verify with tests for the delta spec's scenarios, including a name with a capital or a dot failing with ErrInvalidName
- [x] 2.2 Update README.md: Configuration without the moved keys, Exported Members (Spec, Settings, sentinels), Usage, and an upgrade note listing each moved key and where it went; verify every table row has the header's column count and no backticks in cells
- [x] 2.3 Bump VERSION minor, 0.10.0 to 0.11.0
- [x] 2.4 Verify http/httpserver

## 3. Tier 1: http/httpclient

- [x] 3.1 Wire ProvideClient through fxwiring.Instance with a Spec (Config plus Settings holding every timeout and connection limit and, from today's WithReloadInterval, ReloadInterval), make the Provider take the Spec, keep external in Config, re-export the sentinels Decision 5 lists for it, check names through fxwiring and keep ErrUnknownClient; verify with tests for the delta spec's scenarios
- [x] 3.2 Update README.md (Configuration, Exported Members, Usage, upgrade note); verify the tables as in 2.2
- [x] 3.3 Bump VERSION minor, 0.4.0 to 0.5.0
- [x] 3.4 Verify http/httpclient

## 4. Tier 1: data clients

- [x] 4.1 redis/redisclient: Spec with Settings holding connect_timeout, read_timeout, write_timeout, pool.conn_max_lifetime, pool.conn_max_idle_time and ReloadInterval (today's WithReloadInterval); Provider takes the Spec; fxwiring wiring and Decision 5's sentinels; verify with tests for the delta spec's scenarios
- [x] 4.2 postgres/postgresclient: Spec with Settings holding params, connect_timeout, pool.conn_max_lifetime, pool.conn_max_idle_time, pool.health_check_period and ReloadInterval; Provider takes the Spec; fxwiring wiring and Decision 5's sentinels; verify with tests for the delta spec's scenarios
- [x] 4.3 mysql/mysqlclient: Spec with Settings holding params, connect_timeout, read_timeout, write_timeout, pool.conn_max_lifetime, pool.conn_max_idle_time and ReloadInterval; Provider takes the Spec; fxwiring wiring and Decision 5's sentinels; verify with tests for the delta spec's scenarios
- [x] 4.4 amqp/amqpclient: Spec with Settings holding connect_timeout, heartbeat, reconnect_interval and ReloadInterval; Provider takes the Spec; fxwiring wiring and Decision 5's sentinels; verify with tests for the delta spec's scenarios
- [x] 4.5 Update the four READMEs (Configuration, Exported Members, Usage, upgrade note); verify the tables as in 2.2
- [x] 4.6 Bump VERSION minor: redisclient 0.2.0 to 0.3.0, postgresclient 0.2.0 to 0.3.0, mysqlclient 0.2.0 to 0.3.0, amqpclient 0.1.1 to 0.2.0
- [x] 4.7 Verify redis/redisclient, postgres/postgresclient, mysql/mysqlclient and amqp/amqpclient

## 5. Tier 1: lock

- [x] 5.1 Stop Module registering the local store, add ProvideLocal(), resolve mode by Choose over the stores registered in its group (design.md Decision 5), re-export Decision 5's sentinels in place of ErrUnknownMode, check store names through fxwiring; verify with tests for the delta spec's scenarios (unset mode with one store, several stores and no mode, no store at all, an undeclared mode)
- [x] 5.2 Run `make -C lock generate` if the mocked Store interface changed, and verify the mock compiles
- [x] 5.3 Update README.md (Configuration, Exported Members, Usage, upgrade note naming ProvideLocal); verify the tables as in 2.2
- [x] 5.4 Bump VERSION minor, 0.3.0 to 0.4.0
- [x] 5.5 Verify lock

## 6. Tier 1: broadcast

- [x] 6.1 Stop Module registering the local backend, add ProvideLocal(), declare backends, resolve mode by Choose, move queue_size and the heartbeats into Settings through wiring.Singleton (design.md Decision 3), make Broadcast refuse a topic no subscriber in the app subscribes to with ErrUndeclared while topics keep their rule; verify with tests for the delta spec's scenarios
- [x] 6.2 Run `make -C broadcast generate` if a generated input changed, and verify the generated files are unchanged otherwise
- [x] 6.3 Update README.md (Configuration, Exported Members, Usage, upgrade note); verify the tables as in 2.2
- [x] 6.4 Bump VERSION minor, 0.4.0 to 0.5.0
- [x] 6.5 Verify broadcast

## 7. Tier 1: queue

- [x] 7.1 Stop Module registering the local backend, add ProvideLocal(), declare backends, resolve mode by Choose, re-export Decision 5's sentinels in place of ErrUnknownMode and ErrUnknownQueue; verify with tests for the mode scenarios
- [x] 7.2 Move the global policy keys into Settings through wiring.Singleton, add the per-handler Policy through WithPolicy replacing WithTimeout, keep concurrency (global and per queue) as operator config under its own type, make on_exhausted a typed developer value; verify with tests that a handler's Policy overrides the globals field by field and that the defaults are unchanged
- [x] 7.3 Declare queues from ProvideHandler and DeclareQueue, make Send refuse an undeclared queue with ErrUndeclared, and fail building the app for a queues entry naming no handled queue; verify with tests for both, and that a handled queue needs no DeclareQueue
- [x] 7.4 Run `make -C queue generate` if a mocked interface changed, and verify the mock compiles
- [x] 7.5 Update README.md (Configuration, Exported Members, Usage, upgrade note); verify the tables as in 2.2
- [x] 7.6 Bump VERSION minor, 0.3.0 to 0.4.0
- [x] 7.7 Verify queue

## 8. Tier 1: cache

- [x] 8.1 Prove that mapstructure and configloader decode an instance config with the app's struct squashed into a generic field (design.md Decision 7) with a test loading YAML through configloader into cache.Config[S]; if they can't, switch to the embedded non-generic InstanceConfig fallback and record it in design.md
- [x] 8.2 Add cache.Config[S], ProvideInstance with PinStore, ProvideConfig, ProvideStore and ProvidePinnedStore as store-factory registrations, and DefaultInstance holding the default's instance name and store, which a double can replace without declaring an instance (design.md Decision 7); stop Module registering memory and discard, add ProvideMemory() and ProvideDiscard(); resolve each instance's store by Choose, check the keys under cache against declared instances by CheckNames, check the app's store-sections struct against the registered stores, and build every instance's store at startup; add ErrDuplicateInstance and ErrPinnedStore; verify with tests for the delta spec's scenarios (unknown instance key, instance with no entry, unset store with one and with several stores, pinned stores, unchosen section ignored, unknown store section failing at load, a sections field naming no store or of the wrong type, an instance declared twice, a replaced DefaultInstance with one declared instance and no default set)
- [x] 8.3 Rename cache's log and metric label cache.store to cache.instance; verify with the instrumentation tests
- [x] 8.4 Move default into Settings, resolved like a mode; re-export Decision 5's sentinels in place of ErrUnknownName; verify with tests for one instance, several instances with and without Default, and an undeclared Default
- [x] 8.5 Run `make -C cache generate` if the mocked Store or Layered interface changed, and verify the mock compiles
- [x] 8.6 Update README.md (Configuration by instance with a YAML example, Exported Members, Usage, upgrade note); verify the tables as in 2.2
- [x] 8.7 Bump VERSION minor, 0.5.0 to 0.6.0
- [x] 8.8 Verify cache

## 9. Tier 1: password and http/httpauth

- [x] 9.1 password: move iterations and parallelism into Settings through wiring.Singleton, WithSettings and AsSettings, with New taking Settings beside Config; verify with tests that zero Settings keep the defaults and that memory and max_concurrent stay operator config
- [x] 9.2 http/httpauth (jwt): add DeclareIssuer with IssuerSettings (leeway), check issuers against declared names by CheckNames, make Verifier refuse an undeclared name with ErrUndeclared, match names exactly, fail startup for a declared issuer with no entry under its own sentinel, remove ErrUnknownIssuer; verify with tests for the delta spec's scenarios
- [x] 9.3 Update both READMEs (Configuration, Exported Members, Usage, upgrade note); verify the tables as in 2.2
- [x] 9.4 Bump VERSION minor: password 0.2.0 to 0.3.0, httpauth 0.1.0 to 0.2.0
- [x] 9.5 Verify password and http/httpauth

## 10. Tier 1: sweep

- [x] 10.1 Run `make sweep` (go test -short across every module in go.work), which is expected to fail only in the tier 2 and tier 3 modules that call a changed tier 1 API; repeat the touched modules' verification and the sweep until everything else passes

## 10b. Tier 1: review fixes, round 1

- [x] 10b.1 cache: ProvideConfig refuses a constructor returning a pointer to a Config, or any non-map type, with ErrInvalidBuild naming the type, instead of panicking; verify with a test case
- [x] 10b.2 httpserver: replace the exported Settings.Validate, which Spec and tier 2's embedding Settings would inherit, with an unexported check the Provider calls, keeping its sentinels and Settings.X keys; verify that validating a whole Spec still runs the Config's checks
- [x] 10b.3 queue: name an empty list in the undeclared-queue and undeclared-handler errors ("none declared", "none handled"); verify with tests
- [x] 10b.4 queue: test the delta's "Attempts beyond the broker's limit" scenario with a fake that refuses more attempts than its delivery limit
- [x] 10b.5 queue: Local's godoc says ProvideLocal registers it
- [x] 10b.6 queue: give the declared-queue registry a tag of its own, group:"queue:queue::sendable", apart from fxwiring's declared group
- [x] 10b.7 cache: wrap open failures as "opening cache instance <name>", keeping "opening cache store" for a store with no instance; update the test
- [x] 10b.8 Rewrap the comment lines this change wrote past 120 columns
- [x] 10b.9 Verify cache, queue, http/httpserver and http/httpauth, then make sweep

## 10c. Tier 1: review fixes, round 2

- [x] 10c.1 cache: mark the DefaultInstance Module resolves and treat only an unmarked one as a replacement, comparing no stores; verify that a default on a store type == can't compare is the named cache, opened and closed once
- [x] 10c.2 queue: handlers provided straight into HandlerGroup count as handled queues, for Send and for a queues entry, while ProvideHandler's handlers go in a private group only the Worker reads, so they're still built only with the Worker (Saif: two groups); verify that a HandlerGroup handler with queues.emails.concurrency 4 starts and takes sends, and that a graph that never builds the Worker never builds a ProvideHandler constructor
- [x] 10c.3 broadcast: decide whether a Receiver needs heartbeats from its backend's type, not the mode string, and document that a hand-built Producer, Receiver or Worker labels telemetry with the mode as given; verify with a hand-built local Receiver with no mode
- [x] 10c.4 broadcast: trace and count a broadcast refused for an unsubscribed topic under the fixed destination invalid, with error.type undeclared; verify with a test
- [x] 10c.5 httpauth: collectDeclarations takes an fx.In Params struct with the group-tagged field
- [x] 10c.6 Verify cache, broadcast, queue and http/httpauth, then make sweep

## 10d. Tier 1: review fixes, round 3

- [x] 10d.1 broadcast: Module selects the backend while the app is built, with an fx.Invoke taking the selected Backend as lock and queue do, so no backend, an undeclared mode, an unset mode among several and a name registered twice fail with nothing injected; verify with tests that inject nothing
- [x] 10d.2 queue: the build-time check refuses a HandlerGroup handler on a malformed queue name with ErrInvalidQueue; verify with a test in a command without the Worker
- [x] 10d.3 Verify broadcast and queue, then make sweep

## 10e. Tier 1: review fixes, round 4

- [x] 10e.1 cache: Module resolves DefaultInstance as the default's name with a nil store, meaning the declared instance's own; a non-nil store is a replacement on it, by literal or by changing the resolved value, and a name alone, store nil, makes that declared instance the default; verify the copy idiom, a rename to another declared instance and to an undeclared one, and round 2's one Open and Close; align the cache delta's wording
- [x] 10e.2 cache: memory is reserved for ProvideMemory's store, so ProvideStore or ProvidePinnedStore under it fails startup with ErrInvalidBuild instead of panicking; verify both
- [x] 10e.3 cache: a store-sections field's key matches a registered store's name ignoring case, as configloader decodes it; verify with an untagged field
- [x] 10e.4 Verify cache, then make sweep

## 10f. Tier 1: review fixes, round 5

- [x] 10f.1 cache: walk into squashed structs of the app's store sections, so their sections are matched, handed to their stores and checked like direct ones; verify a squashed section reaches its store and an unregistered one fails startup naming its Go path
- [x] 10f.2 cache: PinStore("") fails startup with ErrInvalidName instead of pinning nothing; verify with a test
- [x] 10f.3 httpauth: the issuer names constructor and the configured-issuer check take fx.In Params structs, the declared map under its static name tag
- [x] 10f.4 Verify cache and http/httpauth, then make sweep

## 10g. Tier 1: review fixes, round 6

- [x] 10g.1 broadcast: a Receiver skips heartbeats when its backend is Local or its resolved mode is local, so a Local behind a wrapper registered as local stays ready; verify with a test
- [x] 10g.2 queue: the Producer describes its declared queues once, in NewProducer, rather than sorting them on every refused send
- [x] 10g.3 Verify broadcast and queue, then make sweep

## 11. Tier 2: confirm the tier and take tier 1's releases

- [x] 11.1 Waits for tier 1's releases. Confirm each tier 2 module's tier from its go.mod requires (design.md Decision 1), record any module moved, and require the tier 1 releases each one uses
- [x] 11.2 Prove the composite pattern (design.md Decision 2) on httprestclient over httpclient before the other composites: a wrong consumer constructor fails with ErrInvalidBuild, an invalid name with ErrInvalidName, and the client is injectable under both modules' tags with httpclient's middleware applied; verify with those tests, and record any deviation in design.md

## 12. Tier 2: http/httprouter and grpc/grpcserver

- [x] 12.1 httprouter: Spec whose Settings embeds httpserver.Settings and holds body_limit, context_timeout and the CORS and CSRF contract keys the design moves; operator Config keeps cors.enabled, cors.allow_origins, csrf.cookie_domain, csrf.cookie_secure and csrf.trusted_origins; ProvideServer composing httpserver's by 11.2's pattern, its handler group as today; Provider takes the Spec; Decision 5's sentinels; verify with tests for the delta spec's scenarios
- [x] 12.2 grpcserver: Spec whose Settings embeds httpserver.Settings and holds max_message_size and max_call_duration, reflection staying operator config; ProvideServer composing httpserver's by 11.2's pattern, its service group as today; Decision 5's sentinels, ErrUnknownServer kept; verify with tests for the delta spec's scenarios
- [x] 12.3 Run `make -C grpc/grpcserver generate` if a mocked interface changed, and verify the mock compiles
- [x] 12.4 Update both READMEs (Configuration, Exported Members, Usage, upgrade note); verify the tables as in 2.2
- [x] 12.5 Bump VERSION minor: httprouter 0.14.0 to 0.15.0, grpcserver 0.2.0 to 0.3.0
- [x] 12.6 Verify http/httprouter and grpc/grpcserver

## 13. Tier 2: http/httprestclient and llm/llmclient

- [x] 13.1 httprestclient: Spec whose Settings embeds httpclient.Settings and holds the retry keys, base_url staying operator config; composes httpclient's Spec by 11.2's pattern; fxwiring wiring and Decision 5's sentinels; verify with tests for the delta spec's scenarios
- [x] 13.2 llmclient: Spec with Settings holding timeout, max_retries, max_output_tokens and an HTTP httpclient.Settings; the vendor Provider takes the Spec; providers declared by ProvideProvider and each client's provider resolved by Choose, removing ErrUnknownProvider; composes httpclient's Spec by 11.2's pattern; Decision 5's sentinels; verify with tests for the delta spec's scenarios, including an unset provider with one and with several providers wired
- [x] 13.3 Run `make -C llm/llmclient generate` if a mocked interface changed, and verify the mock compiles
- [x] 13.4 Update both READMEs (Configuration, Exported Members, Usage, upgrade note); verify the tables as in 2.2
- [x] 13.5 Bump VERSION minor: httprestclient 0.5.0 to 0.6.0, llmclient 0.2.0 to 0.3.0
- [x] 13.6 Verify http/httprestclient and llm/llmclient

## 14. Tier 2: httphealth, the backends and stores

- [x] 14.1 httphealth: build the health server from an httpserver Spec with default Settings, its Config keeping httpserver's operator keys; names through fxwiring; verify with tests that httpserver's developer keys are no longer accepted and its checks keep working
- [x] 14.2 httpbroadcast: Settings holding publish.retry_attempts, publish.retry_max_delay and subscribe.body_limit, its client and server built at their modules' default developer settings; verify with tests for the delta spec's scenarios
- [x] 14.3 amqpqueue: Settings holding retry_tiers, its client built from an amqpclient Spec with default Settings; verify with tests for the delta spec's scenarios
- [x] 14.4 redislock and redisbroadcast: build their clients from a redisclient Spec with default Settings and register under the declared-backend rules; verify with tests for their delta specs' scenarios and their conformance suites
- [x] 14.5 Update the five READMEs (Configuration, Exported Members, Usage, upgrade note), including httphealth's example that decorates httpserver's Provider with WithDrainDelay, which becomes the server's Settings; verify the tables as in 2.2
- [x] 14.6 Bump VERSION minor: httphealth 0.3.0 to 0.4.0, httpbroadcast 0.3.0 to 0.4.0, amqpqueue 0.2.0 to 0.3.0, redislock 0.2.0 to 0.3.0, redisbroadcast 0.2.0 to 0.3.0
- [x] 14.7 Verify http/httphealth, http/httpbroadcast, amqp/amqpqueue, redis/redislock and redis/redisbroadcast

## 15. Tier 2: testing doubles

- [x] 15.1 testing/cachetest, broadcasttest, queuetest and httpclienttest: move each to its core's new API (local backends listed, Specs, Settings, declared names, cachetest's fake on a pinned store and DefaultInstance) and to its delta spec; verify with each double's own tests and the conformance suites it runs
- [x] 15.2 testing/locktest: run its tests against lock's tier 1 release in workspace mode; it uses only lock.Store, lock.ProvideStore and lock.Config.Mode, so change it, and bump its VERSION minor (0.2.0 to 0.3.0), only if that release requires it, and record the outcome in design.md
- [x] 15.3 Update the doubles' READMEs where their exports or usage changed, say in queuetest's and broadcasttest's that their spies accept undeclared queues and unsubscribed topics, which only the real cores refuse, and say in cachetest's that the fake covers only the default cache, so with several stores listed a test's config still sets each declared instance's store, and every section in the app's store-sections struct still needs its store's module listed; verify the tables as in 2.2
- [x] 15.4 Bump VERSION minor: cachetest 0.3.0 to 0.4.0, broadcasttest 0.2.0 to 0.3.0, queuetest 0.2.0 to 0.3.0, httpclienttest 0.2.0 to 0.3.0
- [x] 15.5 Verify the four doubles, and locktest if it changed

## 16. Tier 2: sweep

- [x] 16.1 Run `make sweep`, which is expected to fail only in the tier 3 modules that call a changed tier 1 or tier 2 API; repeat the touched modules' verification and the sweep until everything else passes

## 16b. Tier 2: review fixes, round 1

- [x] 16b.1 amqpqueue and httpbroadcast: New takes (s Settings, p Params), as broadcast.NewReceiver and queue.NewWorker do, with Config staying in Params; the private settings carriers share one pair of names in both modules; add an AsSettings case to amqpqueue's settings test; update both READMEs' Usage and Exported Members
- [x] 16b.2 httpbroadcast: Module's godoc and README row say broadcast builds every registered backend, so invalid Settings fail startup whichever backend the mode selects; the README describes PublishConfig, SubscribeConfig and Config.Validate as operator config
- [x] 16b.3 httpbroadcast: TestUnselectedBackendBindsNothing counts httpclient.Provider calls and asserts none, as the "Not selected" scenario says no client is built
- [x] 16b.4 llmclient and httprestclient READMEs say New and the Provider check the whole Spec, Settings included; llmclient's openai and anthropic Module godoc says the provider is chosen when a client's config names none and it's the only one registered
- [x] 16b.5 Reword the httprouter delta's "Routers without fx" so the embedded httpserver Settings are checked by httpserver's Provider when it builds the server; verify with `openspec validate adopt-config-rules --strict`
- [x] 16b.6 httprestclient's TestProvideClientTwiceFailsStartup asserts the error names the client; llmclient's constructor-returns-a-spec test gains a ProvideEmbedder case
- [x] 16b.7 design.md's tier 2 record: httphealth's "No developer keys in the config" scenario tested over the Config's keys, and, as not acted on, httprouter and grpcserver reporting config then settings, and httprouter's Config.Validate skipped when a squashed tag fails
- [x] 16b.8 Verify amqp/amqpqueue, http/httpbroadcast, llm/llmclient and http/httprestclient, then make sweep

## 17. Tier 3: confirm the tier and take tier 2's releases

- [x] 17.1 Waits for tier 2's releases. Confirm each tier 3 module's tier from its go.mod requires, record any module moved, and require the tier 1 and tier 2 releases each one uses

## 18. Tier 3: the cache stores and httpratelimit

- [x] 18.1 rediscache: register the redis store as a factory building one store per instance whose store resolves to redis, from that instance's section, removing its own section and ProvideStores use; keep its key-prefix uniqueness check across instances; verify with tests for the delta spec's scenarios and cachetest's conformance suite
- [x] 18.2 cachetiered: register the tiered store with ProvidePinnedStore and add cachetiered.ProvideInstance(name, InstanceSettings{Under, MaxTTL}) declaring an instance pinned to it, max_size read from the instance's tiered section; label its drop counts and logs cache.instance; verify with tests for the delta spec's scenarios, including a store other than tiered given for a tiered instance (ErrPinnedStore) and a tiered instance over a tiered one (ErrLayeredUnder)
- [x] 18.3 httpratelimit: add DeclareLimiter, check limiters against declared names by CheckNames, make Limiter refuse an undeclared name, match names exactly, move store into Settings naming a declared cache instance; take the default *cache.Cache beside Caches for an unset store (Module provides it under fx; a standalone app passes caches.Cache(name)), in place of today's cache.Config default (design.md, What happened); verify with tests for the delta spec's scenarios
- [x] 18.4 Update the three READMEs (Configuration, Exported Members, Usage, upgrade note); verify the tables as in 2.2
- [x] 18.5 Bump VERSION minor: rediscache 0.3.0 to 0.4.0, cachetiered 0.4.0 to 0.5.0, httpratelimit 0.2.0 to 0.3.0
- [x] 18.6 Verify redis/rediscache, cache/cachetiered and http/httpratelimit

## 19. Tier 3: httpopenapi and the remaining doubles

- [x] 19.1 httpopenapi: ProvideServer's first constructor returns an httprouter.Spec, passed to httprouter.ProvideServer as it is, so httprouter's own Instance checks the name and the build (design.md, What happened, Tier 3); its doc Spec's developer fields move into an embedded httpopenapi.Settings (design.md Decision 2); Decision 5's sentinels, re-exported from httprouter; verify with tests for the delta spec's scenarios
- [x] 19.2 testing/httproutertest: move to httprouter's and httpserver's new API; verify with its own tests
- [x] 19.3 testing/llmclienttest: run its tests against httpclienttest's tier 2 release in workspace mode; change its code only if that release requires it, bumping VERSION minor (0.1.0 to 0.2.0) only then; move its README examples, which llmclient 0.3.0 made stale, to Spec-returning constructors and Settings.MaxRetries as a docs-only patch, VERSION 0.1.0 to 0.1.1; record the outcome in design.md; verify testing/llmclienttest
- [x] 19.4 Update the READMEs of httpopenapi and httproutertest (Exported Members, Usage, upgrade note); verify the tables as in 2.2
- [x] 19.5 Bump VERSION minor: httpopenapi 0.2.0 to 0.3.0, httproutertest 0.2.0 to 0.3.0
- [x] 19.6 Verify http/httpopenapi and testing/httproutertest, and testing/llmclienttest if it changed

## 19b. Tier 3: review fixes, round 1

- [x] 19b.1 httpratelimit: check a set Settings.Store against cache's declared instances while the app is built, failing with ErrUndeclared; verify with a test that has no rate-limited handler
- [x] 19b.2 cachetiered: the README's fx example lists a broadcast backend (redisbroadcast's Module), and its lead-in and the subscriber note say one must be listed
- [x] 19b.3 cachetiered: the factory fails startup for an instance pinned to tiered without cachetiered.ProvideInstance, naming it; verify with a test
- [x] 19b.4 cachetiered: InstanceSettings.Under's godoc and the README say drops match the instance beneath ignoring case
- [x] 19b.5 cachetiered and rediscache: New checks the name by cache's rule, failing with cache.ErrInvalidName; update the Params godoc and README rows; verify with a test each
- [x] 19b.6 rediscache: assert in the store's open test that the client's redisclient.Spec has zero Settings
- [x] 19b.7 httpopenapi: the package doc and Register's godoc say the Settings' path and middleware; the README's upgrade note points to httprouter 0.15.0's
- [x] 19b.8 Verify http/httpratelimit, cache/cachetiered, redis/rediscache and http/httpopenapi, then make sweep

## 20. Tier 3: sweep

- [x] 20.1 Run `make sweep`; if it fails, fix and repeat the touched modules' verification and the sweep until it passes

## 21. The skill, the constitution and the docs

- [x] 21.1 Waits for tier 3's releases. Update skills/create-go-project/SKILL.md to the new releases and shapes (Specs returned by constructors, developer keys out of the generated config, the drain delay set in each API server's Settings instead of by decorating httpserver's Provider, local backends listed, declared names); verify by scaffolding each variant and layout it offers into .scratch/ from SKILL.md alone and running the scaffold's own gates until a run from the final text passes
- [x] 21.2 Edit openspec/config.yaml as design.md Decision 9 says; verify with `openspec validate --specs --strict` and by searching the file for "family's config change", which must match nothing
- [x] 21.3 Rewrite the rationale this change makes false: docs/cache.md (per-driver maps, built-in memory and discard, a required default, names ignoring case), docs/queue.md (the retry tiers and policy as operator config), docs/password.md (iterations and lanes from operator config), docs/data-clients.md (the operator raising read_timeout), docs/config.md (body_limit as an operator size key), docs/llm.md (a Provider as a function of a client's Config), docs/openapi.md (its docConfig description and developer fields directly on Spec) and docs/http.md (WithDrainDelay closing the gap, and httproutertest's root decoration justified by httphealth's README decorating the Provider for a drain delay); verify by rereading each named passage against design.md and by searching docs/ for "ErrUnknownMode", "ErrUnknownName" and "cache.store", which must match nothing
- [x] 21.4 Edit the Purpose of openspec/specs/cache, httpratelimit, password, httpclient, httprestclient, httpauth, httpserver, redisclient, postgresclient, mysqlclient and amqpclient, which deltas can't change, so none says the operator declares cache instances, names the limiter's cache, tunes every cost parameter, configures timeouts, connection lifetimes or retry policy, or names the identity providers; verify with `openspec validate --specs --strict`
- [x] 21.5 Rewrite the rationale this change makes false outside 21.3's list: docs/rate-limiting.md (limiters declared with DeclareLimiter, an entry naming no declared limiter failing startup with ErrUndeclared, names matched exactly) and docs/grpc.md (the call cap as the developer's Settings.MaxCallDuration, not an operator cap), and any other passage in docs/ that still describes a moved key as operator config or a local or in-memory backend as registered implicitly; verify by searching docs/ once more and with `openspec validate --specs --strict` and `openspec validate adopt-config-rules --strict`

## Workflow follow-up

- Archive the change on the final pull request's branch after its review, rolling design.md's flagged rationale into each topic's doc (design.md, Migration Plan), and record what happened in design.md.
