# queue

Sends messages to named queues and has each handled at least once by one consumer, so services can hand work to each other durably. An app declares each broker it uses, and the operator picks the backend it's on. The retry, timeout, lease and dead-letter policy is the core's and the same whatever carries the messages: a backend only fetches, settles and renews them on its broker.

## Configuration

The app's queue section holds an entry for each broker the app declares with ProvideBroker, under the broker's name. An entry says which backend carries the broker's messages and how many attempts a process runs at once, which follow the infrastructure the operator runs, and holds a section per backend; the rest of each queue's policy is the developer's (see Settings below). A zero value is unset.

| Field | Type | Description |
|-------|------|-------------|
| backend | string | The backend the broker is on, among those the app lists: memory, or the name of a backend module such as amqp. Unset, it's the only one listed; with several, it's required, and startup fails with ErrChoiceRequired. A name the app doesn't list fails startup with ErrUndeclared, and an app that lists no backend with ErrNothingDeclared, each naming the key, such as queue.main.backend, and the listed backends. |
| concurrency | int | How many attempts at a queue's messages run at once in a process, for each of the broker's queues. Zero means 1. |
| queues | map of queue entries | Per-queue concurrency, by queue name, under queues.<name>.concurrency, falling back to the broker's when unset. An entry naming a queue the app has no handler for on the broker fails building the app with ErrUndeclared, naming the key and the queues with a handler, so a typo shows in every command, before anything starts. |

A negative concurrency fails loading the config under its key, queue.main.concurrency or queue.main.queues.orders.concurrency. An entry naming no declared broker fails startup with ErrUndeclared, and a declared broker with no entry has an empty one.

The app names the sections its backends take in a struct of its own, `queue.Config`'s type parameter, one field per backend, tagged with the backend's name and marked `validate:"-"`:

```go
type QueueBackends struct {
	AMQP amqpqueue.Config `mapstructure:"amqp" validate:"-"`
}

type AppConfig struct {
	Queue queue.Config[QueueBackends] `mapstructure:"queue"`
}
```

```yaml
queue:
  main:
    backend: amqp
    concurrency: 2
    queues:
      renders:
        concurrency: 4
    amqp:
      client:
        addrs: [rabbitmq:5672]
```

Only the picked backend's section is checked, once something asks for the broker's sender or its worker, and a problem there fails startup under its full key, such as `queue.main.amqp.client.addrs`. So an operator can stage the next backend's settings before switching, and environments can differ by `backend` alone. Where the app's field for the whole section carries `validate:"dive"`, a section that isn't marked `validate:"-"` is checked by configloader too, whichever backend is picked. A section for a backend the app doesn't list fails startup with ErrUndeclared, in every command. An app that lists one backend, one that takes no section, needs no config at all.

configloader fills an entry from the environment (`MY_SVC_QUEUE_MAIN_BACKEND`), but creates none from it: the entry has to be in the config file or the app's defaults first, where an empty one (`main:`) will do. Set for a broker in neither, the variable is ignored.

Upgrading to 0.5.0: encoding a frame is a method on the Message, and the function is gone: `queue.MarshalFrame(m)` is now `m.MarshalFrame()`. The bytes are the same.

### Settings

The rest of a queue's policy is the developer's, the same in every environment: Settings holds the global policy, and a handler's own Policy, given with WithPolicy, wins field by field. Each field the handler's policy leaves zero falls back to the Settings' field, then to its default. The Worker checks both when it's built, failing for a negative field or an unknown OnExhausted, naming the field path, such as Settings.Policy.MaxAttempts.

| Field | Type | Description |
|-------|------|-------------|
| HandlerTimeout | time.Duration | How long an attempt runs before its context is cancelled and the message retried. Zero means DefaultHandlerTimeout, 30s. |
| MaxAttempts | int | How many attempts a message gets before it's dead-lettered or dropped. Zero means DefaultMaxAttempts, 5. |
| RetryDelay | time.Duration | The backoff before a message's second attempt, doubled for each later one. Zero means DefaultRetryDelay, 1s. |
| RetryMaxDelay | time.Duration | The cap on the backoff. Zero means DefaultRetryMaxDelay, 5m. |
| OnExhausted | OnExhausted | What happens to a message whose last attempt failed: OnExhaustedDeadLetter or OnExhaustedDrop. Empty means OnExhaustedDeadLetter. |

```go
fx.Options(
	queue.Module,
	queue.WithSettings(queue.Settings{Policy: queue.Policy{MaxAttempts: 8}}),
	queue.ProvideBroker("main"),
	queue.ProvideHandler[*renderv1.Job]("main", "renders", newRenderHandler,
		queue.WithPolicy(queue.Policy{HandlerTimeout: 4 * time.Hour})),
)
```

The Settings are one set for the app, whichever broker a handler is on.

## Exported Members

| Name | Description |
|------|-------------|
| Config | queue's operator config, over the app's struct of backend sections: each declared broker's BrokerConfig, by name. |
| BrokerConfig | One broker's entry: the backend it's on, its concurrency, per-queue entries under queues, and the app's backend sections. |
| BrokerConfig.Validate | Returns what's wrong with the entry's concurrency and its queues'. configloader calls it. |
| ProvideConfig | Gives Module the app's Config from a constructor taking anything fx can supply. A constructor returning anything else, or a Config whose sections aren't a struct, fails startup with ErrInvalidBuild, and so does one whose own inputs are missing, with fx's error. Without it, every entry is empty. |
| Limits | One queue's entry under queues: its concurrency. |
| Settings | queue's developer settings: the global Policy, embedded. Each zero field means its default. |
| WithSettings | Supplies the app's Settings to Module. |
| AsSettings | Annotates a Settings value for fx.Supply, or a constructor returning one first for fx.Provide, to provide the app's Settings. Panics on anything else, such as a constructor returning a pointer. |
| Policy | A queue's policy: HandlerTimeout, MaxAttempts, RetryDelay, RetryMaxDelay and OnExhausted. A zero field is unset. |
| Policy.HandlerTimeout | How long an attempt runs before its context is cancelled and it's retried. |
| Policy.MaxAttempts | How many attempts a message gets. |
| Policy.RetryDelay | The backoff before a message's second attempt, doubled for each later one. |
| Policy.RetryMaxDelay | The cap on the backoff. |
| Policy.OnExhausted | What happens to a message whose last attempt failed. |
| OnExhausted | What happens to a message whose last attempt failed. The zero value is unset. |
| OnExhaustedDeadLetter | Dead-letters an exhausted message, the default. |
| OnExhaustedDrop | Acknowledges and discards an exhausted message, logged and counted. |
| WithPolicy | Sets a handler's own Policy, which wins over the Settings field by field. |
| DefaultHandlerTimeout | 30s, the handler timeout when nothing sets one. |
| DefaultConcurrency | 1, the concurrency when nothing sets one. |
| DefaultMaxAttempts | 5, the max attempts when nothing sets them. |
| DefaultRetryDelay | 1s, the first backoff when nothing sets one. |
| DefaultRetryMaxDelay | 5m, the backoff's cap when nothing sets one. |
| SettleTimeout | 5s, the time attempts get to wind down and settle: Stop cuts attempts off that long before its deadline, a lease is renewed that long past its handler's timeout or the cut-off, and no settlement takes longer. Later stop steps are guaranteed about half a second, or half of that when the broker doesn't answer the close either. |
| Module | Provides Brokers over the brokers the app declares, each on the backend its entry picks among those listed, registering none itself. In every command, as the app is built, checks the entries against the declared brokers, the app's backend sections against the listed backends, every broker's backend, the brokers that handlers, declared queues and runners name, and the entries under queues against the queues with a handler, and that no queue on a broker has two; it opens nothing, and builds no handler ProvideHandler registers. The codecs, and the graph's Logger, TracerProvider, MeterProvider and Propagator, are built only in a command that asks for Brokers, even if it then asks for no sender, or for a broker's worker or runner. |
| ProvideBroker | Declares a broker by name, and provides its Worker under WorkerNameTag, built only when something asks for it. An invalid name fails startup with ErrInvalidName, and a name declared twice with fx's error, naming the broker's worker. |
| Brokers | Hands out the senders of the app's brokers, by name. Safe for concurrent use. |
| Brokers.Sender | Returns a broker's sender, the same one each time. Asked for while the app is built, the broker opens for sending before its user starts and closes after it stops. Fails with ErrInvalidName, with ErrUndeclared for a broker no code declares, with the problems in the broker's section, and with ErrStarted while the app runs for a broker that isn't open for sending. |
| NewBrokers | Returns Brokers over the senders it's given, by name, for an app without fx or a test's spies. |
| WorkerNameTag | Returns the name tag a broker's Worker is provided under. |
| ProvideMemory | Registers the backend memory, which gives each broker on it a Memory of its own. No backend is registered unless the app lists one. |
| ProvideRunner | Opts a command in to receiving from a broker, as the kernelrun runner queue:name: opens the broker for sending, then a receiving half per queue with a handler on it, while the app starts, serves them until the runner's context ends, and drains and closes them when the app stops. A broker nobody declares fails startup with ErrUndeclared. |
| Sender | Sends to the queues of one broker, as Producer does. Brokers hands them out. |
| Sender.Send | Sends a value to a named queue. |
| SendOption | An optional property of a sent message. |
| WithID | Sets a message's ID in place of a fresh UUIDv7, so a re-send can be recognised. |
| Producer | Sends values to the named queues of one broker. Safe for concurrent use. |
| NewProducer | Returns a Producer that sends to its Queues and opens the backend's send half when the app starts and closes it when the app stops. Fails when the codec chain can't be built. |
| ProducerParams | NewProducer's input: Lifecycle, the Broker's name, its Backend with its name, the Queues, the Codecs, and optional TracerProvider, MeterProvider and Propagator. |
| ProducerParams.Queues | The queues the Producer sends to. |
| DeclareQueue | Declares a queue on a broker for sending, so the broker's sender sends to it though no handler in the app is on it. A queue with a handler needs none. An invalid queue name fails startup with ErrInvalidQueue, and a broker nobody declares with ErrUndeclared. |
| Producer.Send | Encodes a value, a proto message as binary protobuf and anything else as JSON, and sends it, returning once the broker has it. Fails with ErrInvalidQueue, ErrUndeclared for a queue the app doesn't declare, reaching no backend, ErrEncodeFailed, ErrNotStarted or the backend's error, which wraps ErrNoRoute for a queue the broker doesn't have, where the backend can tell. |
| Worker | Pulls the messages of each of a broker's queues and runs its handler on them, settling each attempt by the queue's policy. Building it opens nothing. |
| NewWorker | Returns a Worker for its handlers, built from Settings and WorkerParams, each queue's policy resolved from its handler's own, then the Settings, then the defaults, and its concurrency from WorkerParams. Checks the Settings and every handler's policy, naming each problem's field path. Fails with ErrInvalidQueue, ErrDuplicateHandler, ErrUndeclared for a handler on another broker, naming both, or a Queues entry naming no queue with a handler, or when the codec chain can't be built. |
| WorkerParams | NewWorker's input: the Broker's name, its Backend with its name, Concurrency and the Queues that override it, the Handlers, the Codecs, and optional Logger, TracerProvider, MeterProvider and Propagator. |
| Worker.Start | Opens a receiving half per queue with a handler. Fails with the backend's error naming the queue, ErrPolicyUnsupported among them, closing what it opened. |
| Worker.Serve | Runs each queue's workers, as many as its concurrency, until its context ends. Attempts in flight carry on until Stop. Fails with ErrNotServing before Start. |
| Worker.Stop | Waits for attempts in flight until SettleTimeout before its context's deadline, then cancels the rest and hands their messages back without counting the attempt, then closes the receiving halves, together and for at most 5s. Settlements still running a second before the deadline are cancelled. Both leave time for later stop steps. |
| Worker.Check | A check that fails with ErrNotServing until Serve receives every queue with a handler, and once it stops. |
| Handler | The handler of a queue on a broker, decoding each message into its own type. |
| NewHandler | Returns a Handler for a queue on a broker that decodes each message into a new T, or the type T points to, and calls a function with it. |
| HandlerOption | An optional behaviour of a handler. |
| ProvideHandler | Registers the handler a constructor builds from the graph on a queue of a broker, and declares the queue for sending and for a queues entry. The constructor may take Brokers, and is built only with the broker's Worker. |
| HandlerGroup | The fx group tag of handlers provided directly, such as one NewHandler builds, annotated into it, whichever broker each is on. Each counts as a queue the app handles on its broker, for a send and for a queues entry, so it's built in every command that lists Module, not only with a Worker; a malformed queue name fails building the app with ErrInvalidQueue, and a broker nobody declares with ErrUndeclared. One that takes Brokers has the codecs and telemetry built in every command too, and one that asks it for a sender as it's built opens that broker for sending. ProvideHandler's handlers aren't in it. |
| DeliveryFrom | Returns the delivery an attempt is handling: its message's ID, broker, queue, attempt and metadata. |
| DeliveryInfo | What DeliveryFrom returns. |
| DeliveryInfo.ID | The message's ID, the same on every attempt. |
| DeliveryInfo.Broker | The broker the message came from, for a handler function that serves one queue name on several. |
| DeliveryInfo.Queue | The queue the message came from. |
| DeliveryInfo.Attempt | The attempt this is, 1 on the first. |
| DeliveryInfo.Metadata | The context carried beside the message's body. |
| Retry | An error a handler returns to have its message retried after exactly the given delay, counted toward the policy's MaxAttempts. |
| ProvideCodec | Adds the codec a constructor builds from the graph to the queue codec chain. The constructor runs only in a command that asks for Brokers or for a broker's worker or runner. |
| CodecGroup | The fx group tag codecs join the queue codec chain through. Binary protobuf, protojson and JSON are always in the chain. |
| NamedBackend | A backend and the name it's registered under, which a Producer and a Worker take. |
| NamedBackend.Name | Labels spans and metrics, as queue.name. |
| NamedBackend.Backend | The backend itself, built and not opened. |
| Backend | Carries messages to and from one broker, through a send half and a receiving half per queue that open separately. Building one opens nothing. |
| Backend.OpenSender | Opens the send half. An error fails startup. |
| Backend.OpenReceiver | Opens receiving for a queue with its ReceiveOptions, returning once it can receive. Fails, wrapping ErrPolicyUnsupported, when the broker can't carry out the queue's policy. |
| ReceiveOptions | A queue's resolved policy as a backend needs it. |
| ReceiveOptions.HandlerTimeout | How long the worker holds a delivered message when its handler honours its timeout, the handler timeout plus SettleTimeout; winding down and settling can add up to SettleTimeout more, so a backend sizing a broker-side timeout from it adds its own margin. |
| ReceiveOptions.Concurrency | How many goroutines call Receive at once, and how many messages a backend may fetch ahead. |
| ReceiveOptions.MaxAttempts | How many attempts the worker gives a message, which the broker mustn't cut short by dead-lettering it natively. |
| Message | A message as it travels: ID, ContentType, Metadata and Body. |
| SendCloser | A backend's open send half. |
| SendCloser.Send | Hands a message to the broker for a queue, returning once the broker has it. Fails, wrapping ErrNoRoute, for a queue the broker has nowhere for, when the backend can tell. |
| SendCloser.Close | Releases what OpenSender acquired. Must return when its context ends. |
| Receiver | A backend's open receiving half for one queue. |
| Receiver.Receive | Returns the queue's next delivery, waiting until its context ends. Called from Concurrency goroutines at once. |
| Receiver.Close | Releases what OpenReceiver acquired, normally once every delivery is settled; a handler ignoring its context may still hold one, whose later settlement must fail cleanly. Must return when its context ends. |
| Delivery | One delivered attempt at a message, settled exactly once. Each settlement fails, wrapping ErrLeaseLost, when the delivery is no longer this consumer's. |
| Delivery.Message | Returns the message. |
| Delivery.Attempt | Returns the attempt this delivery is, 1 on the first. |
| Delivery.Ack | Removes the message from the queue. |
| Delivery.Retry | Delivers the message again, not before a delay, as the next attempt. |
| Delivery.Release | Hands the message back at once without counting the attempt. |
| Delivery.DeadLetter | Moves the message to the queue's dead letters with a reason. |
| Lease | Implemented by a Delivery whose broker locks the message, which the worker renews while an attempt runs. |
| Lease.Expiry | Returns when the lock lapses. |
| Lease.Renew | Extends the lock, returning when it now lapses. Fails, wrapping ErrLeaseLost, once the delivery isn't this consumer's. |
| ProvideBackend | Registers a backend under a name of lowercase letters, digits, - and _. The constructor takes anything fx can supply and returns a factory: a func taking a broker's name and its section and returning the broker's backend, optionally followed by an error, which checks the section and opens nothing. It runs once for each broker in use that's on the backend. Takes fx annotations for the constructor's inputs; one that tags the result fails startup. |
| Memory | An in-memory broker whose backends share its queues, for tests, development and single-binary tools. Ready to use as its zero value; implements Backend itself. |
| Memory.Backend | Returns the Memory, for use without fx. |
| Memory.Factory | Returns what builds a broker's backend on the Memory, for ProvideBackend: every broker on it, in every app that registers it, shares its queues. |
| Memory.DeadLetters | Returns the messages dead-lettered on a queue so far. |
| Memory.OpenSender | Returns a send half that queues each message, failing with ErrNoRoute for a queue no receiver has open. |
| Memory.OpenReceiver | Opens a queue, creating it on the first receiver, and returns a receiving half for it. A queue keeps its messages while no receiver has it open, but sends to it fail with ErrNoRoute. |
| Message.MarshalFrame | Encodes the message as a framepb.Frame, for a backend whose broker has no properties of its own. |
| UnmarshalFrame | Decodes a frame Message.MarshalFrame wrote back into the Message. |
| framepb.Frame | The protobuf frame, at saifmahmud/pkg/queue/v1/frame.proto: id, content_type, metadata and body. |
| ErrInvalidName | A broker's or a backend's name that is empty or holds a character other than a lowercase letter, a digit, - or _. Carries the name. fxwiring's, re-exported. |
| ErrUndeclared | A name nothing declares: a broker named by an entry, a handler, a declared queue, a runner or Brokers.Sender; a backend named by a broker's backend key or a field of the app's sections; a queue with no handler named under queues; or a queue the app doesn't declare on the broker it's sent to. Names it and the declared ones. fxwiring's, re-exported. |
| ErrChoiceRequired | A broker's backend unset with several backends registered. Names the key and the backends. fxwiring's, re-exported. |
| ErrNothingDeclared | A broker declared and no backend registered. Names the broker's backend key. fxwiring's, re-exported. |
| ErrInvalidBuild | A backend constructor that doesn't return a factory of a Backend, a config constructor that doesn't return a Config, or a section of another type than its backend's. Names the types. fxwiring's, re-exported. |
| ErrStarted | Brokers.Sender's failure while the app runs for a broker that isn't open for sending, which would never open. Carries the broker. |
| ErrDuplicateBackend | Two backends registered under one name. Carries the name. |
| ErrInvalidQueue | A queue name that is empty or holds a character other than a lowercase letter, a digit, - or _, from a send, a handler or DeclareQueue, or one a backend refuses at open. Carries the name. |
| ErrDuplicateHandler | Two handlers registered on one queue of one broker. Carries the broker and the queue. |
| ErrNoRoute | What a backend's send wraps when its broker has no destination for the queue and the backend can tell, as the memory backend can. |
| ErrPolicyUnsupported | What a backend's OpenReceiver wraps when its broker can't hold a message for the handler timeout, or would dead-letter it natively before the policy's MaxAttempts. |
| ErrLeaseLost | What a backend's settlement or renewal wraps once the delivery isn't this consumer's. An attempt cancelled by it settles nothing. |
| ErrHandlerTimeout | An attempt's context's cause when it outlasts its handler timeout. The message is retried. |
| ErrHandlerPanic | An attempt's failure when its handler, or decoding its message, panicked. Logged with its stack, and the message retried. Carries the panic value. |
| ErrDrop | Returned by a handler, wrapped or not, to acknowledge and discard a message, logged and counted. |
| ErrDeadLetter | Returned by a handler, wrapped or not, to dead-letter a message on this attempt. |
| ErrNoDecoder | An attempt's failure when no codec decodes the message's media type into the handler's type. The message is dead-lettered. |
| ErrInvalidJSON | An attempt's failure when a JSON or +json body fails to decode: broken JSON; through the standard JSON or protojson codec, a value followed by anything but whitespace; or valid JSON the target can't take, such as the wrong shape or an error from the type's own UnmarshalJSON. A +json codec decides its own strictness about what follows the value. Carries the codec's error. The message is dead-lettered. |
| ErrUnreadableCodec | A codec in the chain writes a media type no codec in the chain claims. Carries the codec, named as written rather than as the Ordered wrapping it, and the media type. |
| ErrEncodeFailed | Producer.Send's failure when the chosen codec can't encode the value. Carries the value's type and the codec's error. |
| ErrNotStarted | A send while the send half isn't open. |
| ErrNotServing | The Worker's check while it isn't serving, and Worker.Serve before Worker.Start. |

## Usage

### Standalone

A Producer and a Worker are each built over one broker, by name, and take the same backend: a Memory here, or what a backend module's constructor returns. The Producer opens its send half through a lifecycle; the Worker is started, served and stopped by hand, as ProvideRunner would. NewWorker checks its Settings and the handlers' policies itself.

```go
backend := queue.NamedBackend{Name: "memory", Backend: &queue.Memory{}}

w, err := queue.NewWorker(queue.Settings{Policy: queue.Policy{MaxAttempts: 8}}, queue.WorkerParams{
	Broker:      "main",
	Backend:     backend,
	Concurrency: 2,
	Handlers:    []queue.Handler{queue.NewHandler("main", "orders", handleOrder)},
})
if err != nil {
	return err
}

p, err := queue.NewProducer(queue.ProducerParams{
	Lifecycle: lc,
	Broker:    "main",
	Backend:   backend,
	Queues:    []string{"orders"},
})
if err != nil {
	return err
}

if err := lc.Start(ctx); err != nil {
	return err
}

if err := w.Start(ctx); err != nil {
	return errors.Join(err, lc.Stop(context.WithoutCancel(ctx)))
}

serveCtx, cancel := context.WithCancel(ctx)
served := make(chan error, 1)

go func() { served <- w.Serve(serveCtx) }()

err = p.Send(ctx, "orders", Order{ID: 42})

// ... until it's time to stop, then:

cancel()

stopCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
defer stop()

return errors.Join(err, <-served, w.Stop(stopCtx), lc.Stop(stopCtx))
```

`lc` is an `fx.Lifecycle` you start and stop yourself: starting it opens the backend's send half, and stopping it closes it once the sends in flight have returned, or shortly before its context's deadline, when it cancels those still running. In a test, pass `fxtest.NewLifecycle(t)`; outside one, a type that keeps the hooks it's given, runs each OnStart in order to start and each OnStop in reverse to stop, will do.

What asks for its senders by name, as it does under fx, takes `queue.NewBrokers(map[string]queue.Sender{"main": p})`.

### With fx

List the Module, each broker and the backends the operator may pick everywhere, and the runner only in the commands that consume. Module registers no backend itself: list ProvideMemory for memory, and a backend module for each other. Hand over the queue section whole:

```go
fx.Options(
	queue.Module,
	queue.ProvideConfig(func(c AppConfig) queue.Config[QueueBackends] { return c.Queue }),
	queue.ProvideBroker("main"),
	queue.ProvideMemory(),
	amqpqueue.Module,
)

// In the worker command only:
queue.ProvideRunner("main")
```

A command without the runner still sends, but opens no receiving and calls no handler; it doesn't even build them. A broker that can't be reached fails the startup of a command that uses it, one that asks for its sender or runs its worker; any other command starts.

An app with one broker calls it what it likes; main will do.

#### Several brokers

Declare a broker for each message broker the app reaches, its own and a partner's say. Each has an entry of its own, so a backend, an address and a concurrency of its own, and the same queue name on two of them is two queues:

```go
fx.Options(
	queue.ProvideBroker("main"),
	queue.ProvideBroker("partner"),
	queue.ProvideHandler[Order]("main", "orders", newOrderHandler),
	queue.DeclareQueue("partner", "orders"),
)
```

```yaml
queue:
  main:
    backend: amqp
    amqp: {client: {addrs: [rabbitmq:5672]}}
  partner:
    backend: amqp
    amqp: {client: {addrs: [mq.partner.example:5671]}}
```

Each broker has a worker of its own, which a command opts in to with `queue.ProvideRunner("partner")`, so two can run in one command or in two, and one that's down holds back nothing of the other's. A handler may send to another broker than its own. Spans, metrics and logs say which broker they're about.

#### Moving to another broker

Declare the new broker beside the old, send on the new one, and handle the queue on both while the old one drains:

```go
fx.Options(
	queue.ProvideBroker("main"),
	queue.ProvideBroker("legacy"),
	queue.ProvideHandler[Order]("main", "orders", newOrderHandler),
	queue.ProvideHandler[Order]("legacy", "orders", newOrderHandler),
)

// In the worker command:
queue.ProvideRunner("main")
queue.ProvideRunner("legacy")
```

Every sender asks for main. Once legacy's queues are empty, drop its declaration, its handlers, its runner and its entry. A message may be handled once on each while services move over one by one, so the handler keys on the message's ID as always.

#### Sending

A send goes only to a queue the app declares: one a handler in the app is on, or one listed with DeclareQueue, as when another service consumes it. A send to any other fails with ErrUndeclared without reaching the backend, so a misspelt queue fails at once instead of being dropped by a broker that can't tell.

```go
queue.DeclareQueue("main", "orders") // consumed by the fulfilment service
```

Take Brokers and ask for the broker's sender in the constructor, so the broker opens before what sends starts and closes after it stops. One first asked for while the app runs fails with ErrStarted, unless the command runs the broker's worker:

```go
func NewCheckout(brokers *queue.Brokers) (*Checkout, error) {
	sender, err := brokers.Sender("main")
	if err != nil {
		return nil, err
	}

	return &Checkout{sender: sender}, nil
}

func (c *Checkout) Place(ctx context.Context, o Order) error {
	return c.sender.Send(ctx, "orders", o, queue.WithID("order-"+o.ID))
}
```

A backend may keep trying while its broker is unreachable, as amqpqueue does, so Send can wait for the broker until its context ends: give it a context with a deadline. Queue names are lowercase letters, digits, - and _ (orders-created, orders_v2): configloader lowercases map keys and reads a dot as nesting, so only such names can have an entry under queues. A nil error means the broker has the message. A send to a queue the broker doesn't have fails with an error matching ErrNoRoute where the backend can tell, as the memory backend does; amqpqueue can't, and the broker drops such a message, so its README asks for every queue to be provisioned first.

#### Handling

A handler's constructor takes what it needs from the graph and returns its handler. One handler per queue on a broker: a second fails startup with ErrDuplicateHandler, since two consumers of one queue compete for its messages rather than each getting every one.

```go
queue.ProvideHandler[Order]("main", "orders", func(db *sql.DB) func(context.Context, Order) error {
	return func(ctx context.Context, o Order) error {
		return fulfil(ctx, db, o)
	}
})

queue.ProvideHandler[*renderv1.Job]("main", "renders", newRenderHandler,
	queue.WithPolicy(queue.Policy{HandlerTimeout: 4 * time.Hour}))
```

Delivery is at least once and in no guaranteed order: a retry, a lost lease or a crash can run a handler on the same message again. Make handlers idempotent, keying on the message's ID, which every attempt sees:

```go
info, _ := queue.DeliveryFrom(ctx)

if done, err := store.Seen(ctx, info.ID); err != nil || done {
	return err
}
```

What a handler returns decides how its message is settled, by the first row that applies:

| Attempt result | Settlement |
|---|---|
| its lease was lost, whatever the handler returned | none: the broker has handed it back |
| nil | acknowledged |
| an error wrapping ErrDrop | acknowledged, logged and counted as dropped |
| an error wrapping ErrDeadLetter | dead-lettered |
| queue.Retry(d) | retried after d |
| a body no codec decodes into the handler's type | dead-lettered, without calling the handler |
| an error faults classifies as constraint, input, missing or denied | dead-lettered |
| any other error, an explicit unknown category, a panic or the timeout, from an attempt Worker.Stop cut off | released, without counting the attempt |
| any other error, an explicit unknown category, a panic or the timeout | retried after the backoff |

A retry on the policy's last attempt, MaxAttempts, dead-letters the message, or acknowledges it when OnExhausted is OnExhaustedDrop, logged and counted as exhausted. The backoff for attempt n is RetryDelay times 2 to the n-1, capped at RetryMaxDelay, without jitter.

A missing fault dead-letters at once. A handler that can race its producer, reading through a lagging replica say, asks for a retry itself instead:

```go
order, err := repo.Order(ctx, msg.OrderID)
if errors.Is(err, faults.ErrNoRows) {
	return queue.Retry(5 * time.Second)
}
```

An upstream's 429 with Retry-After is the other use of queue.Retry. A panic is recovered and logged with its stack at Error, whatever the attempt's settlement, then retried; the worker keeps going.

Each attempt runs under its handler's timeout, resolved from the handler's own Policy, then the Settings, then 30s. Its context is cancelled when it runs out, with ErrHandlerTimeout as the cause; a handler doing CPU-bound work checks ctx.Err() between steps, since nothing can stop it otherwise.

#### Stopping

When the runner's context ends, the worker takes no more messages. Attempts in flight carry on while the app stops: the worker waits for them until SettleTimeout before the stop deadline, then cancels the rest and hands their messages back at once, without counting the attempt, so a deploy can't use up a long job's attempts and another replica picks it up straight away. Those 5s (SettleTimeout) go to winding down and settling the cut-off attempts; the app's later stop steps, closing the send half and flushing telemetry, are guaranteed about half a second of what's left, and get more when attempts settle sooner. Every settlement is bounded by SettleTimeout, and one still running a second before the stop deadline is cancelled, so a broker that blocks a settlement can't take the rest of the stop with it. A delivery's lease keeps being renewed for up to SettleTimeout after a handler's timeout or Stop's cut-off, so a handler winding down keeps its lock; one still running after that lets the lock lapse, which counts as a lost lease. A handler that ignores its context can't be stopped: half a second before the stop deadline Stop returns anyway, logging each attempt it leaves running at Error with its queue and message ID, so the app's later stop steps still run. The sender keeps to the same reserve: it waits for the sends still in flight until a second before the stop deadline, or halfway to it when less is left, then cancels them and closes the send half before the deadline, so a send the broker is blocking can't use up the time of the steps after it. Closing is bounded too, since a broker that's down never answers it: the receiving halves close together, for at most 5s, then the send half for at most 5s, each ending before the stop deadline. The stop then fails with the close's error, and the steps after it still run. A handler that returns nil once cancelled has its message acknowledged, a deliberate ErrDrop, ErrDeadLetter, queue.Retry or permanent fault follows the table above, and any other failure, in whatever form its client reports the cancellation, is handed back; give long handlers a stop timeout to match (kernelrun's Options.StopTimeout).

#### Codecs

The chain always holds the binary protobuf, protojson and JSON codecs. A proto message is sent as binary protobuf and anything else as JSON. On receipt, the content type and the handler's type pick the decoder: JSON into a proto message goes through protojson, JSON into a struct through encoding/json, so a handler takes its typed value whatever its producer sent, a service in another language included. Add codecs with ProvideCodec; one that writes a media type no codec in the chain claims fails startup with ErrUnreadableCodec. A JSON body decoded by the protojson or standard JSON codec must hold exactly one value; a +json codec decides its own strictness about what follows the value.

#### The memory backend

The memory backend, registered by ProvideMemory, keeps each broker's messages in the process and delivers them to its own handlers, with the full policy. A send to a declared queue the process doesn't receive fails with ErrNoRoute, so a forgotten queue fails loudly. Nothing survives a restart and dead letters are kept without bound: it's for development and single-binary tools, not production, which is why it's registered only where the app lists it. A send succeeds only while the receiving side has its queue open, from the runner's start until the worker stops, so in a single binary an OnStart hook that sends must run after the runner's hooks.

#### Checks

Worker.Check fails until the broker's runner receives every queue with a handler on it; add it to readiness so a replica isn't ready before it consumes, in the commands that list ProvideRunner only, since a command without the runner never receives and its check never passes. It covers the runner's lifecycle, not the broker's health: it keeps passing while receiving fails, so one broker outage doesn't take every replica out of readiness at once. The queue's "queue receive failing" warning, logged once per outage, and the connection's own check report the broker:

```go
httphealth.ProvideCheck("queue-main", func(p struct {
	fx.In

	Worker *queue.Worker `name:"queue:worker:main"` // what queue.WorkerNameTag("main") returns
}) httphealth.CheckFunc {
	return p.Worker.Check()
})
```

#### Instrumentation

With a trace.TracerProvider, metric.MeterProvider or propagation.TextMapPropagator in the graph, each send, a failed one included, records a producer span, send <queue>, whose context travels in the message's metadata, and each attempt a consumer span, process <queue>, parented on it, with queue.attempt and queue.settlement attributes. Metrics follow OpenTelemetry's messaging conventions, labelled with messaging.system queue.<backend> and the queue as messaging.destination.name, or invalid for a send to an invalid or undeclared queue: messaging.client.sent.messages, messaging.client.consumed.messages and messaging.process.duration, with error.type on failed sends and attempts (not_started, not_serving, invalid_queue, undeclared, encode_failed, no_route, no_decoder, invalid_json, handler_panic, handler_timeout, lease_lost, drop, dead_letter or retry, for a handler's queue.Retry, for queue's own failures, and OpenTelemetry's reading of the error's type otherwise), plus queue.retried.messages, queue.dead_lettered.messages and queue.dropped.messages with queue.reason (requested, undecodable, permanent or exhausted), and queue.lease.lost. Every span and metric carries the broker's name as queue.broker, and every log record as broker, since two brokers may have a queue of one name. Without providers nothing is recorded, and OpenTelemetry's globals are never read.

#### Writing a backend

A backend does broker mechanics only: the policy, retries' timing, timeouts, decoding and telemetry are the core's. Register it under a name with a constructor that takes what it needs from the graph and returns its factory, which builds a broker's backend from the broker's name and its section:

```go
queue.ProvideBackend("sqs", func(logger *slog.Logger) func(string, sqsqueue.Config) (queue.Backend, error) {
	return func(broker string, cfg sqsqueue.Config) (queue.Backend, error) {
		if err := configvalidator.Validate(&cfg); err != nil {
			return nil, err
		}

		return &sqsBackend{broker: broker, cfg: cfg, logger: logger}, nil
	}
})
```

The factory runs once for each broker in use that's on the backend. It checks its section and returns what configvalidator reports as it is, so queue can put each problem under its full key (queue.main.sqs.region), and it opens nothing: OpenSender and OpenReceiver build clients and dial.

- OpenReceiver fails with an error wrapping ErrPolicyUnsupported when the broker can't carry out ReceiveOptions: hold a message for HandlerTimeout, which already includes the SettleTimeout the worker renews a winding-down attempt for (SQS beyond 12 hours), or reach MaxAttempts before its own delivery limit dead-letters natively (Service Bus' MaxDeliveryCount, an SQS redrive's maxReceiveCount). It may refuse a queue name its broker can't take with ErrInvalidQueue.
- Receive is called from Concurrency goroutines at once; fetch no more than Concurrency messages ahead, since a fetched message's lock runs while it waits. A push client adapts through a channel.
- Map Message onto the broker's own properties where it has them, so a dead letter reads in the broker's console. A broker with none, or too few, carries Message.MarshalFrame's bytes.
- Retry delivers the message again no sooner than its delay, counting an attempt; a backend that republishes to retry carries the count itself. Release hands it back at once without counting. DeadLetter moves it aside with the reason.
- A delivery whose broker locks it implements Lease: the worker renews it at two-thirds of the time left, giving each Renew until the lock lapses, and cancels the attempt when Renew fails with ErrLeaseLost or the lock lapses first. Renew should honour its context, which ends when the attempt settles or Stop gives up. Settling a delivery that's no longer this consumer's fails with an error wrapping ErrLeaseLost.
- Send fails with an error wrapping ErrNoRoute when the broker has nowhere for the queue and the backend can tell; a backend that can't says so in its README.
- Send and both halves' Close return when their context ends, whatever the broker does. It ends before the app's stop, and a Close that outlasts it takes the time of the stop hooks still to run. Leave what's unfinished to the background.
- An app that uses several brokers closes their send halves at the same time, and their receiving halves too. Hook what the backend's brokers share, such as a client, into the lifecycle in the constructor, not in the factory: it then closes after every broker's halves, where a hook the factory adds may run while they close.

## Test Helpers

[testing/queuetest](../testing/queuetest/README.md) holds two doubles. Spy is a Sender that records what the code under test sends and fails sends on demand; swap it in with an fx.Decorate that returns Brokers over it, so the real sender and its backend are never built in a command that doesn't run the broker's worker. Hub is an in-memory broker whose backend, registered with ProvideBackend, links several apps in one test as services through this module's real core and policy, with the dead letters a test can read. The receiving app starts before the first send, as on the memory backend.

```go
spy := &queuetest.Spy{}

fx.Decorate(func() *queue.Brokers { return queue.NewBrokers(map[string]queue.Sender{"main": spy}) })
```

```go
hub := &queuetest.Hub{}

queue.ProvideBackend("hub", hub.Factory) // picked by backend: hub, or by being the only one listed
```
