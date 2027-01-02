# Tasks

"Verify" means the constitution's chain on that module: `make -C <module> fix`, `make -C <module> lint` (the no-fix run), `make -C <module> test` (go test -race ./...) and `make -C <module> vulncheck`, all passing. Every implementation task lands a test for each scenario it changes in the module's delta spec, run with `-run <Test> -v` so it's seen to run. READMEs carry no upgrade notes for this change, and lose the older ones that name what it removes (design.md, Non-Goals). Each tier is a pull request of its own, started once the previous tier's releases are tagged and served by the module proxy.

## 1. Tier 1: fx/fxwiring

- [x] 1.1 Add `Wiring.ProvideConfig`, moving the body cache, filesystem and dialer share, and refusing any type but the module's own config, a pointer to it and a struct that embeds it included (design.md Decision 3); verify with tests for the delta spec's "An app's config is taken in one call" scenarios, over a config that's a struct and one that's a map
- [x] 1.2 Add `Factories.Unnamed`, whose factories take a section and no name (Decision 4); verify with tests for its two scenarios, and that a factory of the wrong shape for either kind fails with ErrInvalidBuild
- [x] 1.3 Reword Choose's godoc, README and tests from `mode` to `backend`; verify `git grep -n -i -w mode -- fx/fxwiring` finds nothing
- [x] 1.4 Update README.md (Exported Members, Usage); verify with its lint and `make check-readmes`
- [x] 1.5 Bump VERSION minor, 0.2.1 to 0.3.0
- [x] 1.6 Verify fx/fxwiring

## 2. Tier 1: config/configvalidator

- [x] 2.1 Add `UnderKey(err, path...)`, giving what filesystem's and dialer's `underKey` give today, a path of any length, and nil for nil (Decision 3); verify with tests for the delta spec's scenarios, a problem whose own key holds an index, and several problems joined
- [x] 2.2 Update README.md (Exported Members, Usage); verify with its lint
- [x] 2.3 Bump VERSION minor, 0.4.3 to 0.5.0
- [x] 2.4 Verify config/configvalidator, then run `make sweep` and verify every module passes

## 3. Tier 2: lock

- [x] 3.1 Replace `Config` with `Config[S]` holding `store`, add `ProvideConfig`, and register stores through an unnamed `FactoriesOf`, resolving the choice and checking the sections in every command and building the picked store only for a `Locker`, its problems under `lock.<store>` (Decisions 3 and 4); remove StoreGroup and re-export ErrInvalidBuild; verify with tests for the delta spec's choice and section scenarios
- [x] 3.2 Rename `ProvideLocal` and `Local` to `ProvideMemory` and `Memory`, registered as `memory`, in memory.go (Decision 6); verify the store's own tests pass under the new name and `git grep -n -i -w local -- lock` finds nothing that means the store
- [x] 3.3 Add `ReplaceStore` (Decision 8); verify with a test for its scenario, and that replacing twice fails startup
- [x] 3.4 Run `make -C lock generate`; verify the mock compiles
- [x] 3.5 Update README.md (Configuration, Exported Members, Usage) and docs/lock.md, whose sections on the mode, on building every store and on `local` change; verify the README's lint
- [x] 3.6 Bump VERSION minor, 0.4.2 to 0.5.0
- [x] 3.7 Verify lock

## 4. Tier 2: broadcast

- [x] 4.1 Replace `Config` with `Config[S]` holding `backend`, add `ProvideConfig`, and register backends through an unnamed `FactoriesOf`, built once for the Broadcaster and the Receiver together and only when either is used (Decisions 3 and 4); remove BackendGroup and re-export ErrInvalidBuild; verify with tests for the delta spec's scenarios, one of them that both halves share one backend
- [x] 4.2 Add `NamedBackend`, and take it in `BroadcasterParams` and `ReceiverParams` in place of `Config` and `Backend`, keeping the system label `broadcast.<backend>` and the local backend's heartbeat rule; verify the telemetry and heartbeat tests pass with the values they had
- [x] 4.3 Run `make -C broadcast generate`; verify the mock compiles and no other generated file changes
- [x] 4.4 Update README.md (Configuration, Exported Members, Usage) and docs/broadcast.md; verify the README's lint
- [x] 4.5 Bump VERSION minor, 0.5.6 to 0.6.0
- [x] 4.6 Verify broadcast

## 5. Tier 2: queue

- [x] 5.1 Add `Config[S]` and `BrokerConfig[S]`, with a `Validate` method on the entry for its concurrency and its queues', and `ProvideConfig` (Decision 3); verify by loading `queue.main.concurrency` and `queue.main.queues.orders.concurrency` through configloader from the file, and from the environment over an entry the file leaves empty, with no `dive` tag on the app's field, and that -1 in either fails naming its key
- [x] 5.2 Add `ProvideBroker`, and the checks of the brokers that config, handlers, declared queues and runners name, resolving every declared broker's backend in every command (Decision 5); register backends through `FactoriesOf`, each built per broker in use with its problems under `queue.<broker>.<backend>`; remove BackendGroup and re-export ErrInvalidBuild; verify with tests for the delta spec's broker, choice and section scenarios, and that a broker declared twice fails with an error naming it
- [x] 5.3 Add `Brokers`, `Brokers.Sender`, `NewBrokers` and `ErrStarted`, over an unexported registry that builds a broker's Producer the first time it's asked for and appends its hook then, and stop providing `*Producer` and `Sender`; verify with tests for the sender scenarios, and that a broker opens before its user's start hook and closes after its stop hook
- [x] 5.4 Take the broker in `NewHandler`, `ProvideHandler` and `DeclareQueue`, keep each broker's `ProvideHandler` handlers in a group only its worker reads and HandlerGroup one constant whose handlers carry their broker, and keep HandlerGroup's queues out of what the senders depend on; verify with tests that a command that only sends builds no `ProvideHandler` handler, that a handler of either kind can send to its own broker and to another, that two brokers can each handle `orders`, that a handler on an undeclared broker fails startup whichever way it's provided, and that two brokers' workers each run only their own of the handlers in HandlerGroup
- [x] 5.5 Provide each broker's `*Worker` under `WorkerNameTag(broker)`, and run it with `ProvideRunner(broker)` as `queue:<broker>`, both taking the broker's producer and backend from the registry and never from `*Brokers`, removing DefaultRunnerName; verify with tests for the runner and check scenarios, that each worker stops and drains on its own, and that a worker settles through the real send half while `*Brokers` is decorated with other senders
- [x] 5.6 Take `Broker` and `NamedBackend` in `ProducerParams` and `WorkerParams`, with `Concurrency` and `Queues` in the latter, in place of `Config` and `Backend`; add `DeliveryInfo.Broker`, the `queue.broker` attribute on every span and metric and `broker` on every log record; have `NewWorker` refuse a handler on a broker other than its own with ErrUndeclared; verify with tests that sends, attempts, retries, dead letters, drops and lost leases on two brokers are told apart, and that a worker built by hand with such a handler fails, naming both brokers
- [x] 5.7 Replace `ProvideLocal` and `Local` with `ProvideMemory`, giving each broker a `Memory` of its own, and add `Memory.Factory` for one shared across brokers and apps (Decisions 6 and 8); verify with tests for the memory scenarios
- [x] 5.8 Run `make -C queue generate`; verify the mock compiles and no other generated file changes
- [x] 5.9 Update README.md (overview, Configuration, Exported Members, Usage for one broker, for two, and for moving from one to another, with the note that an entry has to be in the file or the defaults before the environment can fill it) and docs/queue.md; verify the README's lint
- [x] 5.10 Bump VERSION minor, 0.5.0 to 0.6.0
- [x] 5.11 Verify queue

## 6. Tier 2: cache

- [x] 6.1 Remove Settings, WithSettings, AsSettings, DefaultInstance and the provided `*Cache`, with default.go and settings.go, and let an app with no instance start (Decision 7); verify with tests for "A cache is asked for by its instance's name" and the new scenario on declaring instances
- [x] 6.2 Add `ReplaceStore` (Decision 8) and `Caches.CheckName` (Decision 7); verify with tests for their scenarios, a pinned and a tiered instance replaced included
- [x] 6.3 Take the config through fxwiring's `ProvideConfig`; verify the config tests pass unchanged
- [x] 6.4 Update README.md (Exported Members, Usage) and docs/cache.md, whose paragraph on the default goes; verify the README's lint
- [x] 6.5 Bump VERSION minor, 0.8.0 to 0.9.0
- [x] 6.6 Verify cache

## 7. Tier 2: dialer and filesystem

- [x] 7.1 dialer: rename `EntryConfig.Mode` to `Backend`, key `backend`, and take the config through fxwiring's `ProvideConfig` and the problems through `configvalidator.UnderKey` (Decisions 3 and 9); verify with tests for the delta spec's scenarios
- [x] 7.2 filesystem: adopt the same two helpers; verify its tests pass unchanged
- [x] 7.3 Update dialer's README.md; verify its lint, and that `git grep -n -i -w mode -- dialer ':!dialer/socks5dialer'` finds nothing
- [x] 7.4 Bump VERSION minor: dialer 0.1.3 to 0.2.0, filesystem 0.1.2 to 0.2.0, whose requirements rise by a minor
- [x] 7.5 Verify dialer and filesystem

## 8. Tier 2: cmd/pkg and the repo's own files

- [x] 8.1 Reword `pkg docs`' placement recipe for the new names (`lock.ProvideMemory`, `queue.ProvideMemory`, `queue.ProvideBroker`, the picking keys) and run `make gowork`; verify `make check-generated` passes and the recipe's tests hold the new text
- [x] 8.2 Apply design.md Decision 11's text to openspec/config.yaml; verify `grep -n -i 'mode-\|mode key\|mode rule' openspec/config.yaml` finds nothing and `openspec instructions proposal --change unify-backend-config --json` still loads it
- [x] 8.3 Update docs/config.md (its section on modes and the one on what code declares), docs/layout.md (Stores and backends), docs/llm.md ("resolved like a mode") and docs/wiring.md, and the root README's rows for lock and queue; verify no doc uses "mode" for a choice
- [x] 8.4 Name the broker in the queue consumer example of llm/llmclient's README.md; verify by compiling the example in scratch against the branch's queue
- [x] 8.5 Bump VERSION patch: cmd/pkg 0.1.16 to 0.1.17, llm/llmclient 0.5.0 to 0.5.1
- [x] 8.6 Verify cmd/pkg and llm/llmclient, and run `make check-readmes` and `make lint-ci`; verify all pass
- [x] 8.7 Run `make sweep`; verify only the modules tiers 3 and 4 move fail, and list them in the pull request

## 9. Tier 3: the doubles

Needs tier 2's releases.

- [ ] 9.1 testing/locktest: back `Fake.Option` with `lock.ReplaceStore`; verify with tests for the delta spec's scenarios
- [ ] 9.2 testing/cachetest: take the instance in `Fake.Option`, backed by `cache.ReplaceStore`; verify with tests for the delta spec's scenarios
- [ ] 9.3 testing/queuetest: show the spy swapped in through `queue.NewBrokers` and the hub registered as `hub` through `hub.Factory`; verify with tests for the delta spec's spy scenarios and the hub's existing ones, one of them in an app that also lists `queue.ProvideMemory`
- [ ] 9.4 testing/broadcasttest: add `Hub.Factory`, and register the hub as `hub` with it; verify the hub's existing scenarios pass
- [ ] 9.5 Update the four READMEs; verify their lint
- [ ] 9.6 Bump VERSION minor: locktest 0.3.0 to 0.4.0, cachetest 0.7.0 to 0.8.0, queuetest 0.3.0 to 0.4.0, broadcasttest 0.3.0 to 0.4.0
- [ ] 9.7 Verify testing/locktest, testing/cachetest, testing/queuetest and testing/broadcasttest

## 10. Tier 4: stores and backends

Needs tier 3's releases.

- [ ] 10.1 redis/redislock: register a factory, and take the section in `New`, which checks it (Decision 4); verify with tests for the delta spec's scenarios
- [ ] 10.2 redis/redisbroadcast: the same; verify with tests for the delta spec's scenarios
- [ ] 10.3 http/httpbroadcast: the same, checking its Settings in the constructor that returns the factory and keeping the check that peers must authenticate as the subscribe half opens; verify with tests for the delta spec's scenarios, that an app that only broadcasts needs no keys, and that invalid Settings fail startup with another backend picked
- [ ] 10.4 amqp/amqpqueue: the same, with its connections named `queue.<broker>.send` and `queue.<broker>.receive` (Decision 5) and its Settings checked in the constructor that returns the factory; verify with tests for the delta spec's scenarios, two brokers on one RabbitMQ among them, and that invalid Settings fail startup with another backend picked
- [ ] 10.5 redis/rediscache, cache/tieredcache, dialer/socks5dialer and ssh/sshdialer: move tests, READMEs and comments to the new names; verify `git grep -n -i -w -E 'mode|DefaultInstance|cache\.WithSettings'` over the four finds nothing but Redis's own cluster mode
- [ ] 10.6 Update redislock's, redisbroadcast's, httpbroadcast's and amqpqueue's READMEs (Configuration, Exported Members, Usage); verify their lint
- [ ] 10.7 Bump VERSION minor: redislock 0.3.1 to 0.4.0, redisbroadcast 0.3.2 to 0.4.0, httpbroadcast 0.4.3 to 0.5.0, amqpqueue 0.3.6 to 0.4.0, rediscache 0.6.0 to 0.7.0, tieredcache 0.3.0 to 0.4.0, socks5dialer 0.1.0 to 0.2.0, sshdialer 0.1.0 to 0.2.0
- [ ] 10.8 Verify the eight modules

## 11. Tier 4: httpratelimit and schedule

- [ ] 11.1 http/httpratelimit: replace `Settings.Store` with `Settings.Cache`, required, with `ErrCacheRequired`, remove `Params.Cache`, and check the name with `Caches.CheckName` (Decision 7); verify with tests for the delta spec's scenarios, and that a cachetest fake named by the setting holds the buckets
- [ ] 11.2 schedule: move tests and README to lock's memory store; verify its tests pass otherwise unchanged
- [ ] 11.3 Update http/httpratelimit's README.md and docs/rate-limiting.md; verify the README's lint
- [ ] 11.4 Bump VERSION minor: httpratelimit 0.5.0 to 0.6.0, schedule 0.1.3 to 0.2.0
- [ ] 11.5 Verify http/httpratelimit and schedule

## 12. The whole

- [ ] 12.1 Run one app, built in scratch against the branch, with lock and broadcast on Redis, two caches, two disks, a dialer and two RabbitMQ brokers that both have an `orders` queue, from one config file; verify each part picks its backend, that changing only the picking keys to the in-process ones starts the same app with no server running, and that stopping one broker leaves the other's messages flowing
- [ ] 12.2 Run `make sweep`, `make check-readmes` and `make check-generated`; verify all pass, every module included
- [ ] 12.3 Search the repo outside the archive for the old names (`mode:` as a choice, `ProvideLocal` in lock and queue, `Settings.Default`, `DefaultInstance`, `StoreGroup`, `BackendGroup`); verify nothing is left

## 13. Tier 1: review rounds 1 and 2

design.md, "Review fixes", says what changed and why.

- [x] 13.1 Refuse, in `Wiring.ProvideConfig`, every struct with an embedded field that has the module's own methods; verify with the test row "a struct embedding a wrapper and a pointer", which panicked before
- [x] 13.2 Give `Choose`'s tests a key that differs from the kind; verify they fail with the two swapped in its errors
- [x] 13.3 Link the symbols `UnderKey`'s godoc names
- [x] 13.4 Verify fx/fxwiring and config/configvalidator again, then run `make sweep`, `make check-readmes` and `make check-generated`; verify all pass
- [x] 13.5 Take only the sections' type in `Wiring.ProvideConfig`, as `sections func(C) reflect.Type`, and drop the comparison with the config's; verify every row of `TestConfigConstructorReturningAnotherTypeFailsStartup` passes with the error it had, and that README.md's example compiles
- [x] 13.6 Verify fx/fxwiring again, then run `make sweep`, `make check-readmes`, `make check-generated` and `openspec validate --strict`; verify all pass
- [x] 13.7 Correct docs/wiring.md's sentence on where `ProvideConfig` lives; verify with `make check-readmes`, `make check-generated` and `openspec validate --strict`

## 14. Tier 2: review round 1

design.md, "Review fixes", says what changed and why.

- [x] 14.1 Have the workers of one command stop together, whichever fx reaches first, each before its own broker closes for sending; verify with the tests design.md names, which fail with the workers stopped in turn
- [x] 14.2 Say in docs/queue.md's paragraph on stopping that workers drain together, and why
- [x] 14.3 Rename cache's `TestStoreSelectedByDefault`
- [x] 14.4 Verify queue and cache again, then run `make sweep`, `make check-readmes`, `make check-generated` and `openspec validate --strict`; verify all pass but the sweep, which fails only on the modules tiers 3 and 4 move

## 15. Tier 2: review round 2

design.md, "Review fixes", says what changed and why.

- [x] 15.1 Have the brokers of one command close for sending together, each refusing sends from its own hook on, and everything hooked before the first of them running after them all; verify with the tests design.md names, which fail with the halves closed in turn
- [x] 15.2 Say so in docs/queue.md's paragraphs on stopping, and in `ProvideBackend`'s godoc and queue's README what a backend may hook where
- [x] 15.3 Correct queue's README on `validate:"-"` and docs/config.md on cache's stores, and rewrap the constitution's paragraph on Validate tags, changing no word
- [x] 15.4 Verify queue again, then run `make sweep`, `make check-readmes`, `make check-generated` and `openspec validate --strict`; verify all pass but the sweep, which fails only on the modules tiers 3 and 4 move

## 16. Tier 2: review round 3

design.md, "Review fixes", says what changed and why.

- [x] 16.1 Have queue's Module build the codecs, the Logger and the telemetry providers only in a command that asks for `*Brokers` or for a broker's worker or runner; verify with the test design.md names, which fails while the registry takes them
- [x] 16.2 Say so in `Module`'s, `HandlerGroup`'s and `ProvideCodec`'s godoc and in queue's README, with the two limits
- [x] 16.3 Say in cache's `ReplaceStore` godoc and README row that the stores the app's sections name must still be listed, and in lock's godoc that they needn't be; verify with a test of each
- [x] 16.4 Verify queue, cache and lock again, then run `make sweep`, `make check-readmes`, `make check-generated` and `openspec validate --strict`; verify all pass but the sweep, which fails only on the modules tiers 3 and 4 move

## 17. Tier 2: review round 4

design.md, "Review fixes", says what changed and why.

- [x] 17.1 Link the symbols that the comments this change adds or edits mention, in lock, broadcast, queue, cache, dialer and filesystem; verify `make lint` and `make test` on each module touched, `make check-readmes`, `make check-generated` and `openspec validate --strict`

## Workflow follow-up

- At archive, reword the Purpose lines a delta can't reach: queue's, for brokers the code names, each on a backend the operator picks.
- Roll the rationale design.md's Migration Plan lists into docs.
