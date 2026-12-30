# amqp/amqpqueue

A [queue](../../queue/README.md) backend over RabbitMQ, on queues the operator provisions: sends are confirmed and persistent, retries wait on the broker in one retry queue per delay tier, dead letters move to the queue's dead-letter queue with their reason, and a long handler keeps its message through a per-consumer acknowledgement timeout. It declares nothing.

## Configuration

amqpqueue's section sits under the app's queue section, at amqp, marked `validate:"-"` so it's checked only when the mode selects it.

| Field | Type | Description |
|-------|------|-------------|
| client | amqpclient.Config | The RabbitMQ connection, as amqpclient configures one: addresses, user, password, TLS. Each half builds its own connection from it, named queue-send and queue-receive, at amqpclient's default developer settings, so its connect timeout, heartbeat and reconnect interval are amqpclient's defaults. |

Problems are reported under amqp. when a half opens, every one at once, such as amqp.client.addrs for a missing address.

The retry tiers follow the queue policy's retry delays, which are code, so they're the developer's Settings, given through WithSettings or AsSettings, with no mapstructure keys:

| Field | Type | Description |
|-------|------|-------------|
| RetryTiers | []time.Duration | The delays a retry can wait, each a positive whole number of seconds and each a retry queue the operator provisions. A retry waits on the shortest tier at or above its delay, and on the longest when its delay is longer. Empty means the powers of two from 1s to 512s. |

New checks the Settings, failing with ErrInvalidRetryTier under Settings.RetryTiers[1] for a tier that isn't a positive whole number of seconds. queue builds every registered backend, so under fx invalid Settings fail startup whichever backend the mode selects.

Upgrading to 0.3.0: `retry_tiers` is no longer operator config: it's `Settings.RetryTiers`, set in code through `amqpqueue.WithSettings` or `amqpqueue.AsSettings`. Remove it from config files, where it now fails startup as an unknown key unless the app allows unknown keys, and from the environment, such as `MY_SVC_QUEUE_AMQP_RETRY_TIERS`: a stale variable is ignored without a word, and the backend falls back to the default tiers, which must then match the retry queues provisioned. The client section's connect_timeout, heartbeat and reconnect_interval, which amqpclient 0.2.0 moved to its Settings, have no home here: both halves run at amqpclient's defaults. `New` takes the Settings before its Params, `New(s, p)`, and returns an error; `Config.Validate` is gone. queue 0.4.0 registers no local backend, so an app that also runs queues in memory lists `queue.ProvideLocal()`.

```go
type QueueConfig struct {
	queue.Config `mapstructure:",squash"`

	AMQP amqpqueue.Config `mapstructure:"amqp" validate:"-"`
}
```

```yaml
queue:
  mode: amqp
  amqp:
    client:
      addrs: [rabbitmq:5672]
      user: orders
      password: file:///run/secrets/rabbitmq-password
```

The longest tier should reach the queue policy's RetryMaxDelay (5m by default, which the default 512s tier covers). A longer delay, from the backoff or a handler's queue.Retry(d), waits on the longest tier instead, and the queue logs "queue retry delay capped at the longest retry tier" once: amqpqueue's one exception to a retry waiting no less than it asked.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Registers the backend, built by New with the Settings WithSettings or AsSettings give, or the defaults without them, as amqp for queue's mode. Takes Config and an amqpclient.Provider from the graph, so the app lists amqpclient.Module too. Built but not selected, it connects to nothing. |
| Config | The backend's section: Client. |
| Settings | The backend's developer settings: RetryTiers, described under Configuration. The zero Settings mean the defaults. |
| WithSettings | Supplies the app's Settings, which Module's backend is built with. |
| AsSettings | Annotates a Settings value for fx.Supply, or a constructor returning one first for fx.Provide, to provide the app's Settings. Panics on anything else. |
| DefaultRetryTiers | Returns the powers of two from 1s to 512s, the tiers an empty Settings.RetryTiers stands for. |
| Backend | The amqp backend. Building it connects to nothing; each half validates the Config and builds its own connection, at amqpclient's default developer settings, when it opens. |
| New | Returns a Backend over the Settings and Params, as New(s, p). Checks the Settings, failing with ErrInvalidRetryTier for an invalid tier; the Config is validated when a half opens. |
| Params | New's input from the graph: the Config, the amqpclient Provider, and an optional Logger for go-rabbitmq's lines and capped retry delays. |
| Backend.OpenSender | Validates the Config and opens the send half: the queue-send connection and a confirming publisher. |
| Backend.OpenReceiver | Validates the Config and starts a consumer on the queue that declares nothing, on the queue-receive connection, returning once it consumes. Fails with ErrSendNotOpen before the send half opens, and naming the queue when it doesn't exist. |
| ErrInvalidRetryTier | A tier that isn't a positive whole number of seconds, under Settings.RetryTiers[i]. |
| ErrSendNotOpen | A receiving half opened while the send half isn't, since its settlements republish through it, or a send or republish after the send half has closed. |
| ErrUnconfirmed | A publish that got no confirmation, on a channel whose confirm mode isn't back on after a reconnect; retried until its context ends. |
| ErrNacked | A send or a republish that kept getting a negative confirmation until its context ended. |

## Usage

### Provisioning

amqpqueue declares no queue, so the operator creates every queue it uses before any service sends to or consumes from it. For each handler's queue q:

- q: durable, quorum, with x-dead-letter-exchange set to the empty string, x-dead-letter-routing-key q.dlq, x-dead-letter-strategy at-least-once, x-overflow reject-publish, and x-delivery-limit at or above the queue policy's MaxAttempts (20 in the example), so a message the broker's own delivery limit gives up on lands in the dead-letter queue and that hop can't lose it.
- q.dlq: durable, quorum.
- q.retry.seconds, one per tier (q.retry.1, q.retry.2, ... q.retry.512 with the default tiers): durable, quorum, with x-message-ttl at the tier in milliseconds, x-dead-letter-exchange the empty string, x-dead-letter-routing-key q, x-dead-letter-strategy at-least-once and x-overflow reject-publish, so a retried message returns to q once its tier has passed, without being lost on the way.

The quorum queue's delivery limit is an exception to the core's policy. RabbitMQ counts a redelivery after a consumer crashed or lost its channel, and dead-letters the message natively once the count passes x-delivery-limit (20 when unset), without an x-dead-letter-reason header and without the worker deciding; a message whose handler keeps crashing its process can reach it before MaxAttempts. Keep x-delivery-limit at or above MaxAttempts. Retries, releases and requeues on stop aren't counted against it; a settlement whose copy can't be published is.

Provisioning every tier and the dead-letter queue is mandatory: a retry or dead letter republished to one that doesn't exist is confirmed by the broker and lost. A missing q itself fails opening the receiver, naming it.

These definitions provision orders with the default tiers; import them with `rabbitmqctl import_definitions` or the management UI, replacing orders with the queue's name. The module's tests import the same file, testdata/definitions.json.

```json
{
  "queues": [
    {"name": "orders", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish", "x-dead-letter-routing-key": "orders.dlq", "x-delivery-limit": 20}},
    {"name": "orders.dlq", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum"}},
    {"name": "orders.retry.1", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish", "x-message-ttl": 1000, "x-dead-letter-routing-key": "orders"}},
    {"name": "orders.retry.2", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish", "x-message-ttl": 2000, "x-dead-letter-routing-key": "orders"}},
    {"name": "orders.retry.4", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish", "x-message-ttl": 4000, "x-dead-letter-routing-key": "orders"}},
    {"name": "orders.retry.8", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish", "x-message-ttl": 8000, "x-dead-letter-routing-key": "orders"}},
    {"name": "orders.retry.16", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish", "x-message-ttl": 16000, "x-dead-letter-routing-key": "orders"}},
    {"name": "orders.retry.32", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish", "x-message-ttl": 32000, "x-dead-letter-routing-key": "orders"}},
    {"name": "orders.retry.64", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish", "x-message-ttl": 64000, "x-dead-letter-routing-key": "orders"}},
    {"name": "orders.retry.128", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish", "x-message-ttl": 128000, "x-dead-letter-routing-key": "orders"}},
    {"name": "orders.retry.256", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish", "x-message-ttl": 256000, "x-dead-letter-routing-key": "orders"}},
    {"name": "orders.retry.512", "vhost": "/", "durable": true, "auto_delete": false, "arguments": {"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish", "x-message-ttl": 512000, "x-dead-letter-routing-key": "orders"}}
  ]
}
```

The connection's user needs write permission on the default exchange, amq.default, which every send and republish goes through, and read permission on q. It needs no configure permission, since it declares nothing.

### Standalone

Build the backend over an amqpclient Provider and hand it to queue's Producer and Worker as their Backend:

```go
backend, err := amqpqueue.New(amqpqueue.Settings{}, amqpqueue.Params{
	Config:   amqpqueue.Config{Client: clientConfig},
	Provider: amqpclient.NewProvider(amqpclient.ProviderParams{Logger: logger}),
	Logger:   logger,
})
if err != nil {
	return err
}

p, err := queue.NewProducer(queue.ProducerParams{Lifecycle: lc, Config: cfg, Backend: backend, Queues: []string{"orders"}})
```

The Worker's receiving halves open only once the Producer's send half has: every settlement but an acknowledgement republishes through it.

### With fx

List the Module beside queue's and amqpclient's, and take the sections from the app's config:

```go
fx.Options(
	queue.Module,
	amqpclient.Module,
	amqpqueue.Module,
	fx.Provide(func(c AppConfig) queue.Config { return c.Queue.Config }),
	fx.Provide(func(c AppConfig) amqpqueue.Config { return c.Queue.AMQP }),
)

// In the worker command only:
queue.ProvideRunner()
```

The default tiers cover queue's default policy. A policy with a longer RetryMaxDelay gives tiers reaching it, and the operator provisions a retry queue for each:

```go
amqpqueue.WithSettings(amqpqueue.Settings{RetryTiers: []time.Duration{
	time.Second, 10 * time.Second, time.Minute, 10 * time.Minute, time.Hour,
}})
```

### Sending

A send is persistent, published to the default exchange with the queue's name as its routing key, and returns once the broker confirms it. It carries the message's ID as message-id, its content type and a timestamp as properties, and its metadata as headers, so any AMQP consumer reads them.

Send waits for the broker until its context ends: while the broker is unreachable, blocks publishing or won't confirm, it keeps trying, so bound the context it's given. When its context ends it returns, even in the middle of a message the broker has stopped reading, as it does under a memory alarm. That message may still be sent once the broker reads again, and until then the sends behind it fail as their own contexts end. When the broker closes the channel with an exception retrying can't fix, such as PRECONDITION_FAILED for a message over its size limit, any send on it may be the cause, so each is tried once more on a channel of its own. The one the broker refuses fails with the exception, as faults.ErrAccessDenied when the user may not write to the default exchange, and the others go through. A send that runs out of context reports the exception the channel last closed with beside its own failure. Metadata keys travel as headers under their own names, x- prefixed ones such as B3's included; only the broker's and amqpqueue's own headers are left out of a delivery's metadata. A send to a queue that doesn't exist succeeds: the broker confirms the message and drops it. amqpqueue can't tell, since go-rabbitmq's return handler races the confirm, so provision every queue before any service sends to it.

### Retries, dead letters and attempts

A retry republishes the message, with its confirm, to the retry queue for the shortest tier at or above its delay, then acknowledges the original; the retry queue's message lifetime returns it to its queue. A retry with no delay goes straight back. Each tier is its own queue because RabbitMQ only expires a message at a queue's head, so a short delay would otherwise wait behind a long one. A dead letter is republished to q.dlq with its reason in the x-dead-letter-reason header. A copy keeps the message's properties, another producer's content-encoding, correlation-id, reply-to, type, app-id and priority included, all but user-id, which the broker checks against the publishing connection's user. Its headers stay too, except the broker's own and another producer's CC, which would have RabbitMQ route the copy to the queues it names as well. A message handed back on stop is republished straight to q without using up an attempt.

The attempt number counts both amqpqueue's own retries, in the x-attempt header it writes, and the broker's redeliveries after a crash or a lost channel or connection, from RabbitMQ's x-delivery-count, each once. x-acquired-count isn't read, since RabbitMQ raises it for every assignment, so the requeue of a prefetched message when a receiver closes doesn't use up an attempt; a receiver cancels its consumer as it starts closing, once a delivery has shown its channel, and before handing prefetched messages back, so the broker sends it nothing more and they aren't delivered straight back to it. Republishing drops the broker's headers, so nothing is counted twice.

A settlement on a delivery whose channel has dropped fails with queue.ErrLeaseLost, publishing no copy: the broker has already handed the message back, and the worker settles nothing more. A channel that drops after a retry's or dead letter's copy is confirmed but before the original is acknowledged leaves both alive: the copy in its retry queue or the DLQ and the redelivered original. Both carry the same message ID, so idempotent handlers absorb the repeat, but replaying a dead letter may repeat work the original has since done. A retry, release or dead letter whose copy can't be published hands the delivery back to the queue with basic.reject, so it doesn't hold a prefetch slot, and its next delivery counts as a redelivery, so a settlement that keeps failing, under a broker alarm say, still uses up attempts and reaches the dead-letter queue rather than spinning. A publish is tried again, every 100ms until its context ends, while its channel reconnects, while the broker blocks the connection or slows the channel, and after a negative confirmation, which amqp091 also reports for confirms outstanding when a channel shuts down; a copy the broker did take is a duplicate, which at-least-once allows. go-rabbitmq reports no reconnect, so a handler whose channel dropped runs to its end first.

### Long handlers

Each consumer asks RabbitMQ, through the x-consumer-timeout consumer argument, not to take back a message for twice the worker's hold on it (the handler timeout plus queue's SettleTimeout) plus a minute. The argument needs RabbitMQ 4.3; an older broker ignores it, so set a consumer-timeout policy on the queues to at least twice the longest handler timeout plus a minute instead. RabbitMQ 4.3 cancels a consumer whose message outlasts its timeout and returns the message to the queue; go-rabbitmq resumes the consumer on a new channel, closing the old one, so the held message's settlement then fails with queue.ErrLeaseLost and the message is handled again from the queue.

Prefetch and the number of goroutines handing deliveries to the worker both equal the queue's concurrency, so a fetched message normally has a worker free to take it at once. After a dropped channel it can wait: the consumer fetches again while the workers still run the handlers whose messages the drop took back. Its timeout runs meanwhile, for one hold at most, which is why the consumer timeout allows for two. When its own channel drops as it waits, the broker takes it back too, and the worker never sees it.
