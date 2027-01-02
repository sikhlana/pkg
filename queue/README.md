# queue

Sends messages to named queues and has each handled at least once by one consumer, so services can hand work to each other durably. The retry, timeout, lease and dead-letter policy is the core's and the same whatever carries the messages: a backend the operator selects by name only fetches, settles and renews them on its broker.

## Configuration

queue's own keys sit in the app's queue section, beside one section per backend the app registers. They say which backend carries messages and how many attempts a process runs at once, which follow the infrastructure the operator runs; the rest of each queue's policy is the developer's (see Settings below). A zero value is unset.

| Field | Type | Description |
|-------|------|-------------|
| mode | string | The name of the backend that carries messages, among those the app registers: local, when the app lists ProvideLocal, or one registered with ProvideBackend, such as amqp. Unset, it resolves to the only registered backend; with several registered it's required, failing startup with ErrChoiceRequired. A mode naming none fails startup with ErrUndeclared, and no backend at all with ErrNothingDeclared, each naming the registered backends. |
| concurrency | int | How many attempts at a queue's messages run at once in a process. Zero means 1. |
| queues | map of queue entries | Per-queue concurrency, by queue name, under queues.<name>.concurrency, falling back to the global key when unset. An entry naming a queue no handler in the app is registered on fails building the app with ErrUndeclared, naming queues.<name> and the queues with a handler, so a typo shows in every command, before anything starts. |

A negative value fails validation under its key (queues.orders.concurrency for an entry).

Upgrading to 0.5.0: encoding a frame is a method on the Message, and the function is gone: `queue.MarshalFrame(m)` is now `m.MarshalFrame()`. The bytes are the same.

Upgrading to 0.4.0:

- `handler_timeout`, `max_attempts`, `retry_delay`, `retry_max_delay` and `on_exhausted` are no longer operator config, globally or under `queues.<name>`. Set the global ones in `queue.Settings` through `queue.WithSettings`, and a handler's own in a `queue.Policy` given with `queue.WithPolicy`, which replaces `queue.WithTimeout`. on_exhausted is the typed `queue.OnExhaustedDeadLetter` or `queue.OnExhaustedDrop`. Remove the keys from the config file, where they fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_QUEUE_MAX_ATTEMPTS`: a stale variable is ignored without a word. A `queues.<name>` entry keeps only `concurrency`, as a `queue.Limits`.
- Module no longer registers the local backend: list `queue.ProvideLocal()` where `mode: local` is used. mode may be left unset when one backend is registered. `ErrUnknownMode` gives way to `ErrUndeclared`, `ErrChoiceRequired` and `ErrNothingDeclared`; backend names are lowercase letters, digits, - and _, so one with a capital or a dot fails startup with `ErrInvalidName`.
- A send goes only to a queue the app declares: one with a handler, or one listed with `queue.DeclareQueue`. Declare every queue the app only sends to, or the send fails with `ErrUndeclared`. A hand-built Producer lists them in `ProducerParams.Queues`.
- A `queues.<name>` entry naming no queue with a handler now fails building the app, in every command, with `ErrUndeclared`, which replaces `ErrUnknownQueue`; an entry for a queue the app only sends to fails too. An app whose commands build different graphs from one config file declares, in each, the handlers its queues entries name.
- `NewWorker` takes the Settings before its WorkerParams.
- HandlerGroup holds only handlers provided straight into it, which count as handled queues and are built in every command; ProvideHandler's handlers are kept apart and still built only with the Worker.

The app's queue section embeds Config, squashed, and holds each backend's section under the backend's name, marked `validate:"-"`. A backend validates its own section when one of its halves opens, so a section the mode doesn't select is never checked, and an operator can stage the next backend's settings before switching mode:

```go
type MessagingConfig struct {
	queue.Config `mapstructure:",squash"`

	AMQP amqpqueue.Config `mapstructure:"amqp" validate:"-"`
}
```

```yaml
queue:
  mode: amqp
  concurrency: 2
  queues:
    renders:
      concurrency: 4
  amqp:
    client:
      addrs: [rabbitmq:5672]
```

Forgetting `validate:"-"` on a backend section makes configloader check it whatever the mode, so a staged, incomplete section fails startup.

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
	queue.ProvideHandler[*renderv1.Job]("renders", newRenderHandler,
		queue.WithPolicy(queue.Policy{HandlerTimeout: 4 * time.Hour})),
)
```

## Exported Members

| Name | Description |
|------|-------------|
| Config | queue's operator config: mode, the global concurrency and per-queue entries under queues. |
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
| Module | Provides one Producer, as itself and as Sender, and one Worker, built with the app's Settings, over the backend Config.Mode resolves to among those registered. Registers no backend itself. Takes Config from the graph. Fails startup with ErrNothingDeclared, ErrChoiceRequired, ErrUndeclared or ErrDuplicateBackend for a mode that selects no single backend, opening nothing; with ErrUndeclared for a queues entry naming no queue with a handler; and with ErrDuplicateHandler without building any handler. |
| ProvideLocal | Registers Local as the local backend, for mode local. No backend is registered unless the app lists one. |
| ProvideRunner | Opts a command in to receiving, as the kernelrun runner DefaultRunnerName: opens a receiving half per queue with a handler while the app starts, serves them until the runner's context ends, and drains and closes them when the app stops. |
| DefaultRunnerName | queue, the runner name ProvideRunner registers. |
| Sender | The interface consumers inject to send, which Producer implements. |
| Sender.Send | Sends a value to a named queue. |
| SendOption | An optional property of a sent message. |
| WithID | Sets a message's ID in place of a fresh UUIDv7, so a re-send can be recognised. |
| Producer | Sends values to named queues through the selected backend. Safe for concurrent use. |
| NewProducer | Returns a Producer that sends to its Queues and opens the backend's send half when the app starts and closes it when the app stops. Fails when the codec chain can't be built. |
| ProducerParams | NewProducer's input: Lifecycle, Config, the selected Backend, the declared Queues, the Codecs group, and optional TracerProvider, MeterProvider and Propagator. |
| ProducerParams.Queues | The queues the Producer sends to: under fx, those the app declares by ProvideHandler or DeclareQueue. |
| DeclareQueue | Declares a queue for sending, so the Producer sends to it though no handler in the app is on it. A queue with a handler needs none. An invalid name fails startup with ErrInvalidQueue. |
| Producer.Send | Encodes a value, a proto message as binary protobuf and anything else as JSON, and sends it, returning once the broker has it. Fails with ErrInvalidQueue, ErrUndeclared for a queue the app doesn't declare, reaching no backend, ErrEncodeFailed, ErrNotStarted or the backend's error, which wraps ErrNoRoute for a queue the broker doesn't have, where the backend can tell. |
| Worker | Pulls each queue's messages and runs its handler on them, settling each attempt by the queue's policy. Building it opens nothing. |
| NewWorker | Returns a Worker for its handlers, built from Settings and WorkerParams, each queue's policy resolved from its handler's own, then the Settings, then the defaults, and its concurrency from Config. Checks the Settings and every handler's policy, naming each problem's field path. Fails with ErrInvalidQueue, ErrDuplicateHandler, ErrUndeclared for a queues entry naming no queue with a handler, or when the codec chain can't be built. |
| WorkerParams | NewWorker's input: Config, the selected Backend, the Handlers and Codecs groups, and optional Logger, TracerProvider, MeterProvider and Propagator. |
| Worker.Start | Opens a receiving half per queue with a handler. Fails with the backend's error naming the queue, ErrPolicyUnsupported among them, closing what it opened. |
| Worker.Serve | Runs each queue's workers, as many as its concurrency, until its context ends. Attempts in flight carry on until Stop. Fails with ErrNotServing before Start. |
| Worker.Stop | Waits for attempts in flight until SettleTimeout before its context's deadline, then cancels the rest and hands their messages back without counting the attempt, then closes the receiving halves, together and for at most 5s. Settlements still running a second before the deadline are cancelled. Both leave time for later stop steps. |
| Worker.Check | A check that fails with ErrNotServing until Serve receives every queue with a handler, and once it stops. |
| Handler | A queue's handler, decoding each message into its own type. |
| NewHandler | Returns a Handler for a queue that decodes each message into a new T, or the type T points to, and calls a function with it. |
| HandlerOption | An optional behaviour of a handler. |
| ProvideHandler | Registers the handler a constructor builds from the graph on a queue, and declares the queue for sending and for a queues entry. The constructor is built only with the Worker. |
| HandlerGroup | The fx group tag of handlers provided directly, such as one NewHandler builds, annotated into it. Each counts as a queue the app handles, for Send and for a queues entry, so it's built in every command that lists Module, not only with the Worker, and a malformed queue name fails building the app with ErrInvalidQueue. One that takes the Producer or Sender builds that in every command too, which opens the backend's send half. ProvideHandler's handlers aren't in it. |
| DeliveryFrom | Returns the delivery an attempt is handling: its message's ID, queue, attempt and metadata. |
| DeliveryInfo | What DeliveryFrom returns. |
| DeliveryInfo.ID | The message's ID, the same on every attempt. |
| DeliveryInfo.Queue | The queue the message came from. |
| DeliveryInfo.Attempt | The attempt this is, 1 on the first. |
| DeliveryInfo.Metadata | The context carried beside the message's body. |
| Retry | An error a handler returns to have its message retried after exactly the given delay, counted toward the policy's MaxAttempts. |
| ProvideCodec | Adds the codec a constructor builds from the graph to the queue codec chain. |
| CodecGroup | The fx group tag codecs join the queue codec chain through. Binary protobuf, protojson and JSON are always in the chain. |
| Backend | Carries messages to and from a broker, through a send half and a receiving half per queue that open separately. Building one opens nothing. |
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
| ProvideBackend | Registers the backend a constructor builds from the graph under a name of lowercase letters, digits, - and _, for mode to select. Takes fx annotations for the constructor's inputs and hooks; one that converts or tags the result fails startup. |
| BackendGroup | The fx group tag backends are registered in. |
| Memory | An in-memory broker whose backends share its queues, for tests, development and single-binary tools. Ready to use as its zero value; implements Backend itself. |
| Memory.Backend | Returns the Memory, for ProvideBackend. |
| Memory.DeadLetters | Returns the messages dead-lettered on a queue so far. |
| Memory.OpenSender | Returns a send half that queues each message, failing with ErrNoRoute for a queue no receiver has open. |
| Memory.OpenReceiver | Opens a queue, creating it on the first receiver, and returns a receiving half for it. A queue keeps its messages while no receiver has it open, but sends to it fail with ErrNoRoute. |
| Local | The backend ProvideLocal registers as local, over a Memory of its own. |
| Local.Memory | The Memory Local runs over. |
| Message.MarshalFrame | Encodes the message as a framepb.Frame, for a backend whose broker has no properties of its own. |
| UnmarshalFrame | Decodes a frame Message.MarshalFrame wrote back into the Message. |
| framepb.Frame | The protobuf frame, at saifmahmud/pkg/queue/v1/frame.proto: id, content_type, metadata and body. |
| ErrInvalidName | A backend name that is empty or holds a character other than a lowercase letter, a digit, - or _. Carries the name. fxwiring's, re-exported. |
| ErrUndeclared | A mode naming no registered backend, or a queues entry naming no queue with a handler, failing startup with the key and the declared names; or a send to a queue the app doesn't declare, naming the queue. fxwiring's, re-exported. |
| ErrChoiceRequired | mode unset with several backends registered. Names them. fxwiring's, re-exported. |
| ErrNothingDeclared | No backend registered, whatever mode says. fxwiring's, re-exported. |
| ErrDuplicateBackend | Two backends registered under one name. Carries the name. |
| ErrInvalidQueue | A queue name that is empty or holds a character other than a lowercase letter, a digit, - or _, from a send, a handler or DeclareQueue, or one a backend refuses at open. Carries the name. |
| ErrDuplicateHandler | Two handlers registered on one queue. Carries the queue. |
| ErrNoRoute | What a backend's send wraps when its broker has no destination for the queue and the backend can tell, as the local backend can. |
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

A Config built by hand skips configloader's validation, so pass it through configvalidator.Validate first: the constructors trust it. NewWorker checks its Settings and the handlers' policies itself.

```go
cfg := queue.Config{Mode: "local"}

if err := configvalidator.Validate(&cfg); err != nil {
	return err
}
```

A Producer opens its send half through a lifecycle; a Worker is started, served and stopped by hand, as ProvideRunner would. Both take the same Backend: a Memory here, or what a backend module's constructor returns.

```go
var broker queue.Memory

w, err := queue.NewWorker(queue.Settings{Policy: queue.Policy{MaxAttempts: 8}}, queue.WorkerParams{
	Config:   cfg,
	Backend:  &broker,
	Handlers: []queue.Handler{queue.NewHandler("orders", handleOrder)},
})
if err != nil {
	return err
}

p, err := queue.NewProducer(queue.ProducerParams{Lifecycle: lc, Config: cfg, Backend: &broker, Queues: []string{"orders"}})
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

### With fx

List the Module and its backends everywhere, and the runner only in the commands that consume. Module registers no backend itself: list ProvideLocal for local mode, and a backend module for each other mode the operator may choose. Take Config from the app's config:

```go
fx.Options(
	queue.Module,
	queue.ProvideLocal(),
	amqpqueue.Module,
	fx.Provide(func(c AppConfig) queue.Config { return c.Queue.Config }),
	fx.Provide(func(c AppConfig) amqpqueue.Config { return c.Queue.AMQP }),
)

// In the worker command only:
queue.ProvideRunner()
```

A command without the runner still sends, but opens no receiving and calls no handler; it doesn't even build them.

#### Sending

A send goes only to a queue the app declares: one a handler in the app is on, or one listed with DeclareQueue, as when another service consumes it. A send to any other fails with ErrUndeclared without reaching the backend, so a misspelt queue fails at once instead of being dropped by a broker that can't tell.

```go
queue.DeclareQueue("orders") // consumed by the fulfilment service
```

Inject Sender, so a test can swap in a spy:

```go
func NewCheckout(s queue.Sender) *Checkout { return &Checkout{sender: s} }

func (c *Checkout) Place(ctx context.Context, o Order) error {
	return c.sender.Send(ctx, "orders", o, queue.WithID("order-"+o.ID))
}
```

A backend may keep trying while its broker is unreachable, as amqpqueue does, so Send can wait for the broker until its context ends: give it a context with a deadline. Queue names are lowercase letters, digits, - and _ (orders-created, orders_v2): configloader lowercases map keys and reads a dot as nesting, so only such names can have an entry under queues. A nil error means the broker has the message. A send to a queue the broker doesn't have fails with an error matching ErrNoRoute where the backend can tell, as local mode does; amqpqueue can't, and the broker drops such a message, so its README asks for every queue to be provisioned first.

#### Handling

A handler's constructor takes what it needs from the graph and returns its handler. One handler per queue: a second fails startup with ErrDuplicateHandler, since two consumers of one queue compete for its messages rather than each getting every one.

```go
queue.ProvideHandler[Order]("orders", func(db *sql.DB) func(context.Context, Order) error {
	return func(ctx context.Context, o Order) error {
		return fulfil(ctx, db, o)
	}
})

queue.ProvideHandler[*renderv1.Job]("renders", newRenderHandler,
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

When the runner's context ends, the worker takes no more messages. Attempts in flight carry on while the app stops: the worker waits for them until SettleTimeout before the stop deadline, then cancels the rest and hands their messages back at once, without counting the attempt, so a deploy can't use up a long job's attempts and another replica picks it up straight away. Those 5s (SettleTimeout) go to winding down and settling the cut-off attempts; the app's later stop steps, closing the send half and flushing telemetry, are guaranteed about half a second of what's left, and get more when attempts settle sooner. Every settlement is bounded by SettleTimeout, and one still running a second before the stop deadline is cancelled, so a broker that blocks a settlement can't take the rest of the stop with it. A delivery's lease keeps being renewed for up to SettleTimeout after a handler's timeout or Stop's cut-off, so a handler winding down keeps its lock; one still running after that lets the lock lapse, which counts as a lost lease. A handler that ignores its context can't be stopped: half a second before the stop deadline Stop returns anyway, logging each attempt it leaves running at Error with its queue and message ID, so the app's later stop steps still run. The Producer keeps to the same reserve: it waits for the sends still in flight until a second before the stop deadline, or halfway to it when less is left, then cancels them and closes the send half before the deadline, so a send the broker is blocking can't use up the time of the steps after it. Closing is bounded too, since a broker that's down never answers it: the receiving halves close together, for at most 5s, then the send half for at most 5s, each ending before the stop deadline. The stop then fails with the close's error, and the steps after it still run. A handler that returns nil once cancelled has its message acknowledged, a deliberate ErrDrop, ErrDeadLetter, queue.Retry or permanent fault follows the table above, and any other failure, in whatever form its client reports the cancellation, is handed back; give long handlers a stop timeout to match (kernelrun's Options.StopTimeout).

#### Codecs

The chain always holds the binary protobuf, protojson and JSON codecs. A proto message is sent as binary protobuf and anything else as JSON. On receipt, the content type and the handler's type pick the decoder: JSON into a proto message goes through protojson, JSON into a struct through encoding/json, so a handler takes its typed value whatever its producer sent, a service in another language included. Add codecs with ProvideCodec; one that writes a media type no codec in the chain claims fails startup with ErrUnreadableCodec. A JSON body decoded by the protojson or standard JSON codec must hold exactly one value; a +json codec decides its own strictness about what follows the value.

#### Local mode

The local backend, registered by ProvideLocal, keeps messages in memory and delivers them to the process's own handlers, with the full policy. A send to a declared queue the process doesn't receive fails with ErrNoRoute, so a forgotten queue fails loudly. Nothing survives a restart and dead letters are kept without bound: it's for development and single-binary tools, not production, which is why it's registered only where the app lists it. A send succeeds only while the receiving side has its queue open, from the runner's start until the worker stops, so in a single binary an OnStart hook that sends must run after the runner's hooks.

#### Checks

Worker.Check fails until the runner receives every queue with a handler; add it to readiness so a replica isn't ready before it consumes, in the commands that list ProvideRunner only, since a command without the runner never receives and its check never passes. It covers the runner's lifecycle, not the broker's health: it keeps passing while receiving fails, so one broker outage doesn't take every replica out of readiness at once. The queue's "queue receive failing" warning, logged once per outage, and the connection's own check report the broker:

```go
httphealth.ProvideCheck("queue", func(w *queue.Worker) httphealth.CheckFunc { return w.Check() })
```

#### Instrumentation

With a trace.TracerProvider, metric.MeterProvider or propagation.TextMapPropagator in the graph, each send, a failed one included, records a producer span, send <queue>, whose context travels in the message's metadata, and each attempt a consumer span, process <queue>, parented on it, with queue.attempt and queue.settlement attributes. Metrics follow OpenTelemetry's messaging conventions, labelled with messaging.system queue.<mode>, the mode as resolved, and the queue as messaging.destination.name, or invalid for a send to an invalid or undeclared queue: messaging.client.sent.messages, messaging.client.consumed.messages and messaging.process.duration, with error.type on failed sends and attempts (not_started, not_serving, invalid_queue, undeclared, encode_failed, no_route, no_decoder, invalid_json, handler_panic, handler_timeout, lease_lost, drop, dead_letter or retry, for a handler's queue.Retry, for queue's own failures, and OpenTelemetry's reading of the error's type otherwise), plus queue.retried.messages, queue.dead_lettered.messages and queue.dropped.messages with queue.reason (requested, undecodable, permanent or exhausted), and queue.lease.lost. Without them nothing is recorded, and OpenTelemetry's globals are never read.

#### Writing a backend

A backend does broker mechanics only: the policy, retries' timing, timeouts, decoding and telemetry are the core's. Register it under a name for mode to select, taking its config and any Providers from the graph:

```go
queue.ProvideBackend("sqs", func(cfg sqsqueue.Config) queue.Backend {
	return &sqsBackend{cfg: cfg}
})
```

Every registered backend is built, so its constructor only keeps its inputs; OpenSender and OpenReceiver build clients and validate the backend's section, reporting each problem under the backend's name (sqs.region).

- OpenReceiver fails with an error wrapping ErrPolicyUnsupported when the broker can't carry out ReceiveOptions: hold a message for HandlerTimeout, which already includes the SettleTimeout the worker renews a winding-down attempt for (SQS beyond 12 hours), or reach MaxAttempts before its own delivery limit dead-letters natively (Service Bus' MaxDeliveryCount, an SQS redrive's maxReceiveCount). It may refuse a queue name its broker can't take with ErrInvalidQueue.
- Receive is called from Concurrency goroutines at once; fetch no more than Concurrency messages ahead, since a fetched message's lock runs while it waits. A push client adapts through a channel.
- Map Message onto the broker's own properties where it has them, so a dead letter reads in the broker's console. A broker with none, or too few, carries Message.MarshalFrame's bytes.
- Retry delivers the message again no sooner than its delay, counting an attempt; a backend that republishes to retry carries the count itself. Release hands it back at once without counting. DeadLetter moves it aside with the reason.
- A delivery whose broker locks it implements Lease: the worker renews it at two-thirds of the time left, giving each Renew until the lock lapses, and cancels the attempt when Renew fails with ErrLeaseLost or the lock lapses first. Renew should honour its context, which ends when the attempt settles or Stop gives up. Settling a delivery that's no longer this consumer's fails with an error wrapping ErrLeaseLost.
- Send fails with an error wrapping ErrNoRoute when the broker has nowhere for the queue and the backend can tell; a backend that can't says so in its README.
- Send and both halves' Close return when their context ends, whatever the broker does. It ends before the app's stop, and a Close that outlasts it takes the time of the stop hooks still to run. Leave what's unfinished to the background.

## Test Helpers

[testing/queuetest](../testing/queuetest/README.md) holds two doubles. Spy is a Sender that records what the code under test sends and fails sends on demand; swap it in with an fx.Decorate that takes no Sender, so the real Producer and its backend are never built. Hub is an in-memory broker whose backend, registered with ProvideBackend and selected by mode, links several apps in one test as services through this module's real core and policy, with the dead letters a test can read. The receiving app starts before the first send, as in local mode.

```go
spy := &queuetest.Spy{}

fx.Decorate(func() queue.Sender { return spy })
```

```go
hub := &queuetest.Hub{}

queue.ProvideBackend("memory", hub.Backend) // the only backend, so mode can stay unset
```
