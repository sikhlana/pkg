# Design

## Context

See proposal.md for why. Seven modules resolve an operator's choice among parts the code lists, all through `fxwiring.Wiring.Choose`:

| module | key today | its word for the part | what an app has |
|---|---|---|---|
| lock | `mode` | store | one |
| broadcast | `mode` | backend | one |
| queue | `mode` | backend | one |
| dialer | `dialers.<name>.mode` | backend | several, named by the operator |
| cache | `cache.<name>.store` | store | several, and a default |
| filesystem | `filesystem.<name>.driver` | driver | several |
| llmclient | `provider` | provider | several clients |

Two ways of handing config over exist:

- cache, filesystem and dialer have a generic `Config[S]`, whose `S` is the app's struct of sections, and a `ProvideConfig` that takes it in one call. Their parts are registered through `fxwiring.FactoriesOf`: a factory builds one from a name and its section, and the app's sections are checked against what's registered.
- lock, broadcast and queue have a plain `Config` the app's section embeds. Each backend takes its section from the graph through an `fx.Provide` the app writes per backend, every registered backend is built whether it's picked or not, and each validates its own section in `Open` behind a wrapper struct that names its key.

## Goals / Non-Goals

**Goals:**

- One rule decides the shape of a module's config and the name of the key, so the next module needs no judgment.
- An app hands each module its whole section in one call, and a section for a part it doesn't list fails startup everywhere.
- An app can reach several brokers.

**Non-Goals:**

- llmclient, which needs its `options` map redesigned as typed sections and follows in its own change.
- Named lock or broadcast instances (Decision 1).
- A queue that one app moves between brokers by config alone: code names a queue's broker, and what the broker is differs per environment.
- Changing when cache's stores check their sections. They do it as they open, and keep doing so.
- Upgrade notes in the READMEs: nothing outside this repo uses the changed parts yet.

## Decisions

### 1. An entry, and two shapes

An entry is the key that picks, the entry's own settings if it has any, and a section per part under the part's name:

```yaml
broadcast:            # one entry
  backend: redis
  redis: { ... }

cache:                # entries by name
  sessions:
    store: redis
    redis: { ... }
```

A module takes one entry when an app has one of what it provides, and a map when an app can have several. What settles it is **whether the name has a part of its own, or is an address inside one**. A cache and a disk are each their own storage. A topic is an address inside broadcast's one backend, a lock's name one inside lock's one store, and a queue's name one on a broker. So the thing queue has several of is brokers, not queues.

broadcast and lock stay single because what they coordinate is one service's own replicas: nobody else brings a backend to them. A queue carries work between services, and the other service may run its own broker.

The constitution gets this as a rule, with its sibling: what an app can have several of is always asked for by name, with no unnamed default; what it has one of has no name.

Alternative for queue: entries by queue name, `queue.orders.backend`. It repeats the broker's address and login for every queue, in the file, the environment and the secrets; makes a new queue in code need config in every environment first; and gives each queue a sending connection of its own where a broker's queues share one. Alternative: keep queue single. An app that reaches a partner's broker, or moves from one broker to another while the old one drains, would wire the second by hand, outside operator config.

### 2. The key is the noun

The key is called what it picks, the noun in the module's `ProvideX`: `store`, `backend`, `driver`. Where docs and fxwiring speak of any of them, the word is "choice", which `Choose` and `ErrChoiceRequired` already use. lock and cache share `store`, and broadcast, queue and dialer `backend`. One word for all seven, `mode` or `driver`, was turned down: it would be right for some and say nothing in the others, and the module's own errors and README use the noun anyway.

### 3. Config[S] and ProvideConfig everywhere

```go
// lock
type Config[S any] struct {
	Store  string `mapstructure:"store"`
	Stores S      `mapstructure:",squash"`
}

// broadcast
type Config[S any] struct {
	Backend  string `mapstructure:"backend"`
	Backends S      `mapstructure:",squash"`
}

// queue
type Config[S any] map[string]BrokerConfig[S]

type BrokerConfig[S any] struct {
	Backend     string            `mapstructure:"backend"`
	Concurrency int               `mapstructure:"concurrency" validate:"gte=0"`
	Queues      map[string]Limits `mapstructure:"queues" validate:"dive"`
	Backends    S                 `mapstructure:",squash"`
}
```

`BrokerConfig` has a `Validate` method that checks its concurrency and its queues'. Tags inside a map's entries are only reached through a `dive` tag on the app's own field, which an app could leave out: without either, `concurrency: -1` loads without an error, and the worker then starts no goroutine for the queue while its check passes. A `Validate` method on an entry runs either way, and keeps the full key, `queue.main.concurrency` or `queue.main.queues.orders.concurrency`. It hands `configvalidator.Validate` a struct of its own holding the two fields with their tags. `ValidateField` wouldn't do: on an int it checks nothing, since the tag sits on the field of the struct around it.

configloader reaches those keys from the file and the environment, but creates no map entry from the environment alone. An app that sets only `MY_SVC_QUEUE_MAIN_BACKEND` needs `main` in its file or its defaults, an empty one will do, where `MY_SVC_QUEUE_MODE` needed nothing. cache, filesystem and dialer have the same limit, and queue's README says so as theirs do.

dialer's `EntryConfig.Mode` becomes `EntryConfig.Backend`. Each field of `S` is tagged with its part's name and `validate:"-"`, as today. An app with no section to give, listing one part that takes none, gives no config at all.

The body of `ProvideConfig` is the same in cache, filesystem and dialer: check the constructor's shape, check that `S` is a struct, provide the result under a private tag, and ask for it once so a missing input fails startup rather than reading as no config. It moves to fxwiring:

```go
func (w Wiring) ProvideConfig[C any](
	constructor any,
	sections func(C) reflect.Type,
	anns ...fx.Annotation,
) fx.Option
```

`C` is the module's own unexported interface, which its `Config[S]` implements, and `sections` a method expression on it, `configSource.sectionsType`, which gives the `S` the config was made with. The method is unexported, so none joins a module's `Config`, and fxwiring needn't know the config's shape.

The constructor has to return the module's own `Config[S]` and nothing else. Implementing `C` isn't enough: a struct that embeds a `Config[S]` implements it by promotion, which is how an app declares its lock, broadcast and queue sections today. Its own `Redis` field beside the embedded config would be ignored, and startup would fail on a key its file does set. The kind check the three modules have catches that only where the config is a map. So fxwiring refuses outright, whatever the config's kind, a pointer, whose method set holds the value's methods too, an interface, and a struct with an embedded field that implements `C`. Those are the only ways a type of the app's can have the interface's unexported method, so what's left is the module's own `Config`. The result is tagged `name:"<module>:config::provided"`, as the three have it. Each module keeps its own exported `ProvideConfig`, which consumers call.

`underKey`, with its `sectionProblem` type, is the same in filesystem and dialer, and lock, broadcast and queue need it too. It moves to configvalidator, which owns keys:

```go
func UnderKey(err error, path ...string) error
```

It returns err's problems each under path's segments, a key err names itself kept beneath them, and an error that carries no key whole, as `Validate` reports one from a `Validate` method. A nil err gives nil. fxwiring keeps depending on no sibling.

### 4. Parts are factories, built when they're used

lock's, broadcast's and queue's parts register through `fxwiring.FactoriesOf`, as the other three's do. A queue backend is built per broker, `func(name string, section C) (Backend, error)`. A lock store and a broadcast backend have no instance to name, so `Factories` gains a variant for them:

```go
// Unnamed returns f for a module an app has one instance of: its factories take a section and no name.
func (f Factories[T]) Unnamed() Factories[T]
```

Passing them an empty name instead was turned down: every author of a store would write and ignore it.

What follows:

- In every command, as the app is built, the choice is resolved and the app's sections are checked against what's listed, whether or not anything uses the module.
- Only the part picked is built, and only once something uses it: a `Locker`, a `Broadcaster` or `Receiver`, a broker's sender or worker. A part that isn't picked isn't built at all, where today it's built and never opened. Building still connects to nothing.
- A factory checks its section with configvalidator and returns what's wrong as it is. The module puts it under the full key: `lock.redis.key_prefix`, `broadcast.http.publish.tls.server_name`, `queue.main.amqp.client.addrs`. The sections are called `lock`, `broadcast` and `queue` in errors, whatever the app calls them. The wrapper structs in redislock, redisbroadcast, httpbroadcast and amqpqueue go. httpbroadcast's check that peers must authenticate stays where it is, as the subscribe half opens, since an app that only sends needs no keys.
- A section problem now fails building the app rather than starting it. Both are startup to an operator.
- `StoreGroup` and both `BackendGroup` constants go, since nothing outside fxwiring reads the group.
- The backends' constructors take the section, and return its problems, in the order `sshdialer.New` has: `redislock.New(cfg, p)`, `redisbroadcast.New(cfg, p)`, `httpbroadcast.New(cfg, s, p)` and `amqpqueue.New(broker, cfg, s, p)`, whose first argument names its connections.
- amqpqueue's and httpbroadcast's `Settings` are still checked in every command, whichever backend is picked. That held because every backend was built. Now the constructor that returns the factory checks them, which fxwiring calls for every backend listed, as sshdialer's does. Otherwise a bad retry tier would pass wherever `backend` is `memory` and first fail in production.

broadcast's spans and metrics name the backend, which `Params.Config.Mode` gave them. `BroadcasterParams` and `ReceiverParams` lose `Config`, and their `Backend` field becomes a `NamedBackend{Name, Backend}`, as `cache.NamedStore` is. queue's `ProducerParams` and `WorkerParams` take the same, with `Broker` beside it; `WorkerParams` also takes `Concurrency` and `Queues`, which the broker's entry holds.

### 5. queue hands out brokers

```go
queue.ProvideBroker("main")
queue.ProvideBroker("partner")

queue.ProvideHandler[Order]("main", "orders", newOrderHandler)
queue.DeclareQueue("partner", "invoices")
queue.ProvideRunner("main")

func NewCheckout(brokers *queue.Brokers) (*Checkout, error) {
	sender, err := brokers.Sender("partner")
	...
}
```

- **`ProvideBroker(name)`** declares a broker. "Broker" is the word queue's docs already use, `Memory` being "an in-memory broker", while "backend" stays the kind a broker is. A name declared twice fails startup with fx's error, which names the broker's worker, as an instance wired twice does in every module that provides one under a name tag. A sentinel can't be had: fx refuses the second worker before any check runs. An entry under the queue section naming no declared broker, and a handler, a declared queue or a runner on one, fail with `ErrUndeclared`. Queue names keep their rule and `ErrInvalidQueue`; broker names follow the repo's rule for names, with `ErrInvalidName`.
- **`Brokers.Sender(name)`** returns the broker's `Sender`, the same one each time, building its producer the first time it's asked. Ask in a constructor: the producer's hook is then appended before its user's, as today, so a broker opens before what sends through it and closes after. While the app runs, a broker that isn't open for sending fails with a new `ErrStarted`, as in cache and filesystem; one that its own runner opened is handed out. Module stops providing `*Producer` and `Sender`.
- **Without fx**, `NewBrokers(map[string]Sender)` hands out the senders it's given, each a `Producer` built by hand or a test's spy.
- **A worker per broker.** `Worker` keeps working over one backend. `ProvideBroker` provides the broker's `*Worker` under the tag `WorkerNameTag(name)` gives, built only when something asks for it, and `ProvideRunner(name)` runs it as `queue:<name>`, which is the constitution's rule for a module whose loops are named. `DefaultRunnerName` goes. The worker and its runner take the broker's producer and backend from an unexported registry, which `Brokers` hands senders out of too, and never from `*Brokers`. A backend may settle deliveries through its send half, as amqpqueue does, so a runner has to open the real one even where a test has decorated `*Brokers` with a spy. An app can so receive from one broker in one command and another elsewhere, and a broker's check covers that broker alone. One worker over every broker was turned down: a command couldn't choose, and one broker's queues would hold back the others' check.
- **A `Handler` carries its broker**, which `NewHandler[T](broker, queue, handle, ...)` and `ProvideHandler` take first. `ProvideHandler`'s are kept in a private group per broker, which only that broker's worker reads, so a command that only sends still builds none; their brokers and queues are registered apart, by name. `HandlerGroup` stays one constant for handlers provided straight into it, which are still built in every command, so one check sees every broker they name. A group per broker was turned down for those: nothing would read the group of a mistyped broker, fx can't list groups, and its handlers would never run without a word.
- **A worker takes its own broker's handlers and no others.** Every broker's worker is given the whole of `HandlerGroup`, so the module picks out its broker's before it calls `NewWorker`, once the check above has passed. `NewWorker` picks nothing out: it fails with `ErrUndeclared` for a handler that names another broker than `WorkerParams.Broker`, naming both, so a worker built by hand doesn't drop one without a word either.
- A handler may itself take `*Brokers`. The senders can't depend on `HandlerGroup`, whose members may depend on them, so its queues are declared to each broker's producer after both are built, as `directQueues` does today.
- **Settings** stay one set for the app. The policy is the developer's, and a handler's own wins field by field.
- **`DeliveryInfo`** gains `Broker`, since one handler function may serve the same queue on two.
- **Telemetry** gains the attribute `queue.broker` on every span and metric, and `broker` on every log record. The queue's name stays `messaging.destination.name`, which two brokers may share.
- amqpqueue names its connections `queue.<broker>.send` and `queue.<broker>.receive`, as rediscache names its clients `cache.<instance>`, so the broker's own list tells them apart.

**An unreachable broker stops the app from starting**, as today. With two, a partner's outage stops a command that uses the partner's broker, a restart during the outage included. That's the rule for every dependency here, and starting without one would need a queue half that isn't open yet but reports itself as working. Only the brokers a command uses are opened, so one that doesn't use the partner's starts. Once running, an outage affects only that broker's sends and deliveries, which wait and reconnect as they do now.

### 6. `memory` in lock and queue

`local` names three different things: a directory that survives a restart in filesystem, this process's memory in lock and queue, and nothing leaving the process in broadcast. cache and filesystem already call the second `memory`, and it tells an operator what matters, that it's lost on a restart. So `lock.ProvideLocal` and `lock.Local` become `ProvideMemory` and `Memory`, in `memory.go`, and `queue.ProvideLocal` becomes `ProvideMemory`, giving each broker that resolves to it a `Memory` of its own. `queue.Local`, a `Memory` by another name, goes.

broadcast's keeps its name. It holds nothing, so `memory` would mislead, and `local` says that nothing leaves.

### 7. No default cache

`Settings`, `WithSettings`, `AsSettings`, `DefaultInstance` and the provided `*Cache` go, and `default.go` and `settings.go` with them. A consumer takes `*cache.Caches` and asks by name, as it takes `*filesystem.Disks`. `cache.New` stays, for one cache built by hand.

With a default, an app with one instance stops starting the day it declares a second, until someone sets `Settings.Default`. And its consumers are the ones whose code doesn't say which cache they use. What's lost is injecting a `*cache.Cache` straight into a one-cache app, which costs its consumer a line and an error to return.

An app that lists cache's Module and declares no instance starts, as one with no disks does. It failed only because there was no default to resolve.

httpratelimit falls back to the default cache today. Its `Settings.Store` always named a cache instance, not a store, so it becomes `Settings.Cache`, and an empty one fails building the app with a new `ErrCacheRequired`. `Params.Cache` goes. Falling back to the only instance declared was turned down, as that's a default again.

httpratelimit checks the name in every command that lists it. It does so today by asking for the cache, which opens the instance as the app starts, but only where `Store` is set. With the name required, a migration command would stop starting while the cache's Redis is down. So `*cache.Caches` gains `CheckName(name string) error`, which fails as `Cache` does for a malformed or undeclared name and uses nothing, and the instance opens only in a command whose handlers ask for a limiter. Its operator config keeps the key `default`, which is a limit to fall back to and not a thing asked for by name.

### 8. Doubles replace by name

cachetest decorated `DefaultInstance` and locktest decorated `lock.Config`; neither is left. Each module gets a helper its double calls:

```go
func ReplaceStore(instance string, s Store) fx.Option // cache
func ReplaceStore(s Store) fx.Option                  // lock
```

A replaced instance resolves no choice, and has no section checked and no store built, so a test needs none of its config. The other instances stay as they were. One nothing declares fails with `ErrUndeclared`, and one replaced twice fails startup. They're ordinary exported helpers, documented as being for tests, since a double lives in a module of its own and can reach nothing unexported. A decorator couldn't do it: fx allows one decoration of a type per scope, and decorating `*Caches` would replace every instance at once.

`Fake.Option` takes the instance's name in cachetest, and nothing in locktest as today.

queue needs no such helper. A test swaps the spy in with `fx.Decorate`, returning `queue.NewBrokers(map[string]queue.Sender{"main": spy})`, and no producer is built in a command that doesn't run that broker's worker (Decision 5).

`queuetest.Hub` and `broadcasttest.Hub` are registered with `ProvideBackend("memory", hub.Backend)`, which now wants a constructor that returns a factory. Each gains `Factory`, so the call becomes `ProvideBackend("hub", hub.Factory)`; every broker or app that resolves to it shares the hub. The name shown is `hub` now, since `memory` is the one `queue.ProvideMemory` takes, and an app that lists that in its shared modules couldn't add the hub beside it. `Backend` stays, for use without fx.

### 9. What moves without changing

filesystem and cache adopt fxwiring's `ProvideConfig`, and filesystem and dialer `configvalidator.UnderKey`, with no change to what they do. cache's `configTag` already matches the tag fxwiring gives.

### 10. Releases

No module's own tests need a double of it, so the tiers follow the requirements: fxwiring and configvalidator; then the cores, with filesystem and cmd/pkg; then the four doubles; then what builds on the cores and tests with the doubles. Each tier is one pull request, on the previous tier's published versions. Between tiers 2 and 4 the workspace sweep fails on the modules not moved yet, which build against published versions in CI; each tier's pull request lists which.

### 11. The constitution's wording

Under "Choosing how to expose a type", item 3 becomes:

```text
  3. A choice among backends: an entry of operator config picks one of
     the implementations the developer listed (see the entry rules
     below). The implementations stay exported and directly
     constructible.
```

Under "Config vs developer-time wiring", "A mode key picks one of the declared backends..." becomes:

```text
  - A module that picks one of several backends takes an entry: a key
    naming the backend, the entry's own settings, and a section per
    backend under the backend's name. A module an app has one of takes
    one entry (lock, broadcast); one an app can have several of takes
    a map of entries by name (cache, filesystem, queue, dialer). A
    name stands for something with a backend of its own, not for an
    address inside one (a topic, a lock's name, a queue on a broker).
  - The key is called what it picks, the noun of the module's ProvideX
    (store, backend, driver). Unset, it resolves to the only one
    declared; with several declared it's required, and with none
    startup fails.
  - A module takes its entry or entries in one ProvideConfig call, and
    fails startup for a section whose backend isn't listed. A section
    is checked only once something uses the backend it's for, and its
    problems are reported under their full key. llmclient's options
    map predates this, and follows in a change of its own.
  - What an app can have several of is always asked for by name, and
    no module has an unnamed default. What an app has one of has no
    name.
```

In the rule on validate tags, "A mode-dispatching Config marks each mode-specific field..." becomes:

```text
    An entry's sections are tagged validate:"-", so the tag pass never
    reaches one that isn't picked. A Config that's a map checks its
    entries' own settings in a Validate method on the entry, since
    tags beneath a map are reached only through a dive tag on the
    app's field. A Validate method that checks a struct field on its
    own, or a map of structs, does so with
    configvalidator.ValidateField, returning the result directly or
    joined. Fields whose own tags matter, such as an int's, go to
    configvalidator.Validate in a struct that carries the tags, and a
    map beside them may go with them.
```

## Risks / Trade-offs

- [An old environment variable, such as `MY_SVC_LOCK_MODE=redis`, is ignored without a word, so a file whose `store` is `memory` would keep locks in the process] → Nothing is deployed on these keys. An old key in the file fails at load.
- [queue's wiring is the riskiest part: per-broker groups, producers built on demand, and handlers that send] → Producer and Worker stay as they are, over one backend each, and only what builds them changes. Tests cover a handler that sends to its own broker and to another, a command that only sends building no handler, a spy beside a running worker, and hooks running in today's order.
- [A broker can't be configured from the environment alone, as queue could] → An empty entry in the file or the defaults is enough (Decision 3), and queue's README says so beside the example.
- [A one-broker app pays for the second: one more declaration, one more level of config, and the broker's name on each handler and runner] → Taken, so one app or several read alike and adding a broker changes nothing already written.
- [`ReplaceStore` can be called from code that isn't a test] → So can `fx.Decorate`. Its godoc says what it's for.

## Migration Plan

1. Tier 1 merges and releases, then each later tier on the published versions.
2. The change is archived on the last tier's branch.
3. Rollback is pinning the previous minor of every touched module together. No data or wire format changes: lock keys, frames, messages and cached values are as they were.

Durable rationale to roll into docs at archive, each into its topic's file: an entry, the two shapes, what settles between them, and the noun rule (docs/config.md); brokers, a worker per broker, and why an unreachable one stops startup (docs/queue.md); why there's no default cache (docs/cache.md); why lock and broadcast have one (docs/lock.md, docs/broadcast.md); the shared `ProvideConfig` and unnamed factories (docs/wiring.md).

## Review fixes

Round 1 of tier 1's implementation review, 2027-01-02.

1. **`ProvideConfig` panicked for a struct that embeds the config twice**, once inside a wrapper by value and once as a pointer (Decision 3). It looked for a nil pointer behind the first embedded field that had the module's methods, while Go promotes the shallowest, here the nil pointer's. It now refuses any struct with an embedded field that has them, without looking further down or asking the value for its types: a module's own config declares them itself. Test: the row "a struct embedding a wrapper and a pointer" in `TestConfigConstructorReturningAnotherTypeFailsStartup`, which panicked before.
2. **`Choose`'s tests gave the same word as the kind and the key**, so they'd have passed with the two swapped in its errors. The key is now `broadcast.backend`. No behaviour changed.
3. **`UnderKey`'s godoc named symbols without linking them.** It now links `Validate`, `Validator` and `Errors`.
4. **`ProvideConfig` no longer asks a module for its config's type** (Decision 3, which said the constructor's type was compared with it). Once fix 1 refused an embedded config outright, no app's type could reach the comparison, and no test did. Its second parameter is now `sections func(C) reflect.Type` in place of `types func(C) (config, sections reflect.Type)`, which also spares each module half its method. Changed now because it would break callers once 0.3.0 is out. Every type the tests refuse is still refused, with the same error.

Round 2, 2027-01-02.

5. **`docs/wiring.md` said that `ProvideConfig` stays in each module**, which this tier makes false. It now says that fxwiring checks and provides the config, and that each module keeps a thin `ProvideConfig` over it. The rest of task 8.3, and the rationale the Migration Plan lists, stay where they were.

Noted and left: an unnamed factory of type `func(string) T` is read as taking a string section, which an app could really have, and a constructor that returns a nil factory panics in `Build`, as it did before.
