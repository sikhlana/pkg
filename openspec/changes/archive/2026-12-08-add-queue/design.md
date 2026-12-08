# Design

## Context

See proposal.md for why. The decisions below were settled with Saif in explore on 2026-12-07; where a default was proposed and not argued over, it says so.

go-modules' `messaging` (read from idio/go-modules origin/main) is the prior art, ported as an idea, not as code:

- `Config.Mode` switched between Azure Storage Queue, Azure Service Bus (queue and topic), AMQP and a file backend, each implementation hard-wired in the module.
- Handlers returned `ErrDropMessage` or `ErrDeadLetter`; anything else was transient, and what "transient" did differed per backend: Storage Queue let the visibility timeout lapse, Service Bus abandoned, AMQP nacked with requeue, which redelivers at once, so a failing handler spun.
- Storage Queue and Service Bus renewed the message's lock while a handler ran; AMQP had no answer for a handler outlasting RabbitMQ's consumer timeout.
- A permanent-failure hook fired at the dead-letter decision.

The brokers the connector interface has to fit, two of which (Service Bus, Storage Queue) upstream projects use, and SQS for good measure:

| | RabbitMQ | Service Bus | Storage Queue | SQS |
|---|---|---|---|---|
| Retry later | none native | schedule a copy, complete the original | UpdateMessage with a visibility | ChangeMessageVisibility |
| Attempt count | x-delivery-count, x-acquired-count (quorum) | DeliveryCount | DequeueCount | ApproximateReceiveCount |
| Dead letter now | publish to a DLQ, or reject with a DLX | DeadLetter, native | copy to a poison queue, delete | send to the DLQ, delete |
| Lock | none; consumer timeout, 30 min default | up to 5 min, renewable | up to 7 days, renewable | up to 12 h from receive |
| Metadata | headers | application properties | none | 10 attributes |

Laravel Go's queue (`go.laravel.com/queue` v0.2.0) has the same split this design arrives at: drivers store opaque payloads, the worker owns retries, timeouts and failures, renews a reservation every `Heartbeat` against a `Lease`, and settles through a handle whose `Renew`, `Delete` and `Release` report whether the worker still owns the job.

What this repo has to build on (origin/main):

- `codec` 0.1.0: `Chain`, `JSON` (claims `application/json`, decodes anything), `codec/protobuf`'s `Codec` (binary, proto messages only) and `JSONCodec` (protojson, `application/json`, proto messages only). The chain picks a decoder by media type, then by target, so both JSON codecs coexist.
- `faults` 0.1.0: `CategoryOf` and `Category.Transient`.
- `amqp/amqpclient` 0.1.0: `Provider func(Config, ...Option) (*rabbitmq.Conn, error)`, building nothing until called. `amqp/amqpfaults` 0.1.0: `From`, `FromReturn`, `ErrNoRoute`.
- go-rabbitmq v0.16.1: a consumer with `Manual` acknowledgement, `Concurrency`, `QOSPrefetch`, quorum queues, queue and consumer arguments; a publisher with confirms (`PublishWithDeferredConfirmWithContext`) and `NotifyReturn`. It exposes no reconnect notification, and no channel: it declares a queue only as it starts consuming it, so it can't declare a dead-letter or retry queue, which must have no consumer; and its return handler runs on its own goroutine, so a send can see its confirm before the return for the same message is handled (found implementing amqpqueue).
- RabbitMQ 4.3: the per-consumer `x-consumer-timeout` argument on quorum queues, and `x-acquired-count`. Queue arguments can't change after declaration; a consumer argument can, per consumer.
- `broadcast` 0.1.1: the connector, config, codec and telemetry shapes this module follows.
- `github.com/google/uuid` v1.6.0, already in the repo's dependency graph.

## Goals / Non-Goals

**Goals:**

- One policy whatever the connector: what a handler's result means, how many attempts, how long between them, what happens at the end.
- A connector, ours or an upstream project's, implements broker mechanics only: fetch, settle, renew, and where metadata goes.
- Nothing outside the selected connector opens, dials or reads a file.

**Non-Goals:**

- Fan-out: `broadcast` covers a service's replicas, and fan-out across services isn't this module's job.
- Ordering keys (Service Bus sessions, SQS FIFO groups, single active consumer), delayed sends, large bodies through claim-check, and a transactional outbox.
- Laravel's `RetryFor` and `MaxErrors`, and a backoff list: `max_attempts` and an exponential backoff cover the callers we know.
- Topology in the core. Declaring queues is a connector's business.
- Several queue systems per graph; a second can be built by hand.

## Decisions

### 1. Modules and names

`queue` sits at the repo root, as `broadcast` does. The connector is `amqp/amqpqueue`, the double `testing/queuetest`. The module is named for what it is, a work queue: one consumer per message, leases, attempts, dead letters (Saif chose `queue` over the working name `messagebus`). The vocabulary follows: `Sender.Send`, `ProvideHandler`, `Worker`. Parameters naming a queue are called `name`, so they don't shadow the package.

### 2. One queue system per graph

`queue.Module` provides a `*Worker` and a `*Producer`, the latter as itself and as `Sender` (`Send(ctx, name, v, opts...) error`), the interface consumers inject and `queuetest.Spy` satisfies. `queue.ProvideRunner()` opts a command in under `DefaultRunnerName` (`queue`). `Worker.Start`, `Serve`, `Stop` and `Check` are exported, so a hand-built Worker runs without fx, as broadcast's Receiver does.

### 3. The connector interface

```go
type Connector interface {
	OpenSender(ctx context.Context) (SendCloser, error)
	OpenReceiver(ctx context.Context, name string, opts ReceiveOptions) (Receiver, error)
}

type ReceiveOptions struct {
	HandlerTimeout time.Duration
	Concurrency    int
	MaxAttempts    int
}

type Message struct {
	ID          string
	ContentType string
	Metadata    map[string]string
	Body        []byte
}

type SendCloser interface {
	Send(ctx context.Context, name string, m Message) error // returns once the broker has it
	Close(ctx context.Context) error
}

type Receiver interface {
	Receive(ctx context.Context) (Delivery, error) // called by Concurrency goroutines at once; returns when ctx ends
	Close(ctx context.Context) error
}

type Delivery interface {
	Message() Message
	Attempt() int // 1 on the first delivery
	Ack(ctx context.Context) error
	Retry(ctx context.Context, after time.Duration) error // not before after; later is allowed; counts an attempt
	Release(ctx context.Context) error                    // back now, without counting an attempt
	DeadLetter(ctx context.Context, reason string) error
}

type Lease interface { // optional, on a Delivery whose broker locks it
	Expiry() time.Time
	Renew(ctx context.Context) (time.Time, error)
}
```

- Registration, selection and halves follow broadcast's Decision 3: `ProvideConnector(name, constructor, anns...)` into `ConnectorGroup` (`group:"queue:connector"`), the name checked (`ErrInvalidName`), selection by `Config.Mode` (`ErrUnknownMode`, `ErrDuplicateConnector`), constructors taking Providers and Config so an unselected connector costs nothing. The send half opens in the Producer's OnStart. Receive halves open in hooks `ProvideRunner`'s constructor appends, one per queue with a handler, so a command without the runner opens none.
- Receiving is pull, unlike broadcast's push: the core's workers call `Receive`, so the core owns concurrency, and on stop it simply stops calling. A push broker adapts with a channel. A connector fetches no more than `Concurrency` messages ahead, since a prefetched message's lock or consumer timeout runs while it waits.
- `OpenReceiver` fails with `ErrPolicyUnsupported` when the broker can't carry out the queue's policy: hold a message for `HandlerTimeout`, which the worker passes as the handler's timeout plus `SettleTimeout`, the longest it renews a winding-down attempt's lease (Decision 6) (SQS beyond 12 hours, for one), or reach `MaxAttempts` before its own delivery limit dead-letters natively (Service Bus' `MaxDeliveryCount`, an SQS redrive's `maxReceiveCount`). The mismatch fails startup rather than turning into duplicates or early dead letters.
- `Release` exists for attempts the worker cut off itself on stop (Decision 7), so a deploy doesn't use up a message's attempts: Service Bus abandons, amqpqueue republishes with the count unchanged.
- Settling and renewing return `ErrLeaseLost` when the delivery is no longer this consumer's, Laravel's ownership report.
- A message whose broker has nowhere for metadata goes through the exported frame (Decision 8). A connector that republishes to retry (Service Bus' scheduled copy, amqpqueue's retry queues) carries the attempt count itself.

The alternative of opaque frame bytes, as in broadcast, was rejected: queues cross service boundaries, and a dead letter readable in the broker's console, or a queue another language's consumer can read, needs the broker's own properties.

### 4. Config: policy in the core, per-queue overrides, sections in the app

```go
type Config struct {
	Mode   string            `mapstructure:"mode" validate:"required"`
	Policy `mapstructure:",squash"`
	Queues map[string]Policy `mapstructure:"queues" validate:"dive"`
}

type Policy struct {
	HandlerTimeout time.Duration `mapstructure:"handler_timeout" validate:"gte=0"`
	Concurrency    int           `mapstructure:"concurrency" validate:"gte=0"`
	MaxAttempts    int           `mapstructure:"max_attempts" validate:"gte=0"`
	RetryDelay     time.Duration `mapstructure:"retry_delay" validate:"gte=0"`
	RetryMaxDelay  time.Duration `mapstructure:"retry_max_delay" validate:"gte=0"`
	OnExhausted    string        `mapstructure:"on_exhausted" validate:"omitempty,oneof=dead_letter drop"`
}
```

- A zero field is unset. For each queue, a field resolves from `queues.<name>`, then the global policy, then the default (`DefaultHandlerTimeout` 30s, `DefaultConcurrency` 1, `DefaultMaxAttempts` 5, `DefaultRetryDelay` 1s, `DefaultRetryMaxDelay` 5m, `on_exhausted` `dead_letter`). The handler timeout has one more step, between the queue's key and the global one: the developer's `WithTimeout` on `ProvideHandler`, since the developer knows a handler is CPU-heavy (Saif asked for a per-handler timeout; the operator override is the proposed shape he confirmed). There's no unbounded timeout: every broker's lock arithmetic needs a bound.
- `on_exhausted` is a string rather than a `dead_letter` bool so that zero can mean "unset" in a per-queue override.
- A `queues` key naming no registered handler fails starting the runner with `ErrUnknownQueue`, catching a typo; commands without the runner don't check. An app whose worker commands each register only their own handlers keeps a `queues` block per command (Saif kept the failure in review over a warning).
- Connector sections live in the app's struct, embedding the core's Config squashed and marked `validate:"-"`, and each connector validates its own section when a half opens, exactly as broadcast's Decision 4 (Saif decided the shape for both modules).

### 5. Handlers and the outcome of an attempt

`ProvideHandler[T](name, constructor, opts...)` registers into `HandlerGroup` (`group:"queue:handler"`); the constructor returns `func(context.Context, T) error`. One handler per queue: two consumers of one queue would compete for its messages rather than each getting every one, so a second registration fails startup with `ErrDuplicateHandler`. Queue names are lowercase letters, digits, `-` and `_` (`ErrInvalidQueue`): configloader runs on viper, which lowercases map keys and reads a dot as nesting, so a `queues.<name>` entry could never reach a queue named with an uppercase letter or a dot (Saif's call in implementation review). A connector may refuse more at open. `queue.DeliveryFrom(ctx)` gives a handler the message's ID, queue, attempt and metadata, for idempotency keys and logs.

Each attempt ends in exactly one settlement, decided in this order:

| Attempt result | Settlement |
|---|---|
| the attempt's context cause is `ErrLeaseLost`, whatever the handler returned | none: the broker has re-queued it |
| nil | Ack |
| wraps `ErrDrop` | Ack, logged and counted as dropped |
| wraps `ErrDeadLetter` | DeadLetter |
| a `queue.Retry(d)` error | Retry after `d`, counted against `max_attempts` |
| a body no codec decodes (`ErrNoDecoder`, `ErrInvalidJSON`) | DeadLetter |
| `faults.CategoryOf` reports a category (its bool true) other than `Unknown` whose `Transient()` is false: `Constraint`, `Input`, `Missing`, `Denied` | DeadLetter |
| any other error (no category, or an explicit `Unknown`), a panic (`ErrHandlerPanic`, with its stack), or the timeout (`ErrHandlerTimeout`), when `Worker.Stop` cut the attempt off | Release |
| any other error (no category, or an explicit `Unknown`), a panic (`ErrHandlerPanic`, with its stack), or the timeout (`ErrHandlerTimeout`) | Retry after the backoff |

A retry on the last attempt (`Attempt() >= max_attempts`) becomes DeadLetter, or Ack when `on_exhausted` is `drop`, logged and counted as exhausted. The backoff for attempt n is `retry_delay * 2^(n-1)`, capped at `retry_max_delay`, without jitter, so a connector that implements delays with fixed queues sees few distinct values (Saif chose exponential over a list). `queue.Retry(d)` borrows Laravel's `Release`: a handler that hit an upstream 429 with Retry-After asks for exactly that wait. Panics are retried, as in Laravel, rather than broadcast's log-and-count, since the message is durable. An unknown error is transient: misclassifying a permanent failure costs `max_attempts` tries; the reverse loses the message. `Missing` stays permanent, as `faults` documents it (Saif's call in review): a handler that can race its producer's write, through a lagging replica say, returns `queue.Retry(d)` itself, which the README shows.

### 6. Timeouts and leases

- Each attempt runs under `context.WithTimeoutCause(ctx, timeout, ErrHandlerTimeout)`. A CPU-bound handler has to check its context; the README says so.
- When the delivery implements `Lease`, the core renews it at two-thirds of the time left before `Expiry`, re-reading the expiry each time. A failed renewal before expiry is retried with a short backoff; `ErrLeaseLost`, or reaching the expiry without a renewal, cancels the handler's context with `ErrLeaseLost` as the cause, logs once and counts `queue.lease.lost`. Renewal belongs to the attempt, which ends at its timeout: renewals run on a context detached from the attempt's cancellation, so a handler winding down after its timeout or Stop's cut-off keeps its lock for up to `SettleTimeout` more, but then renewing stops, and a handler still running when the lock lapses has lost its lease and settles nothing. Each Renew may take until the current expiry; reaching it counts as the lease lost. Renewing ends quietly, without counting a loss, when Stop gives up on settlements. The worker stops renewing before it judges the lease, so a loss reported after the timeout fired, or as the handler returns, still settles nothing (found in implementation review). The core drives it rather than each connector because only the core knows when the handler finishes, and only the core can cancel it (Saif asked for a heartbeat to the broker; the core-driven lease is the shape he confirmed after reading Laravel's).
- The interval comes from the broker's lock length, not from config, so it can't drift from it. Laravel fixes both because it sets the reservation itself; Service Bus' lock length is a property of the queue, not of the receive.

### 7. Workers, draining and stopping

- Per queue, `concurrency` worker goroutines loop on `Receive`, decode, run the handler, and settle. A failing `Receive` is logged once per episode and retried with backoff until the context ends.
- When the runner's context ends, workers stop calling `Receive` and `Serve` returns, leaving attempts in flight: kernelrun runs OnStop only after every runner returns, so the draining happens in `Worker.Stop(ctx)`, bounded by fx's stop context. Stop waits for attempts in flight until `SettleTimeout` (5s) before its context's deadline (or until the context ends, when it has none), then cancels the rest and settles each with `Release`, so another replica takes it at once rather than after its lock lapses, then closes the receivers. Every settlement, inside Stop or not, is bounded by `SettleTimeout`, and Stop cancels any still running a second (`stopReserve`) before its deadline, so a broker blocking a settlement can't hold a worker slot forever or eat the rest of the stop (found in implementation review). Reserving that margin matters: fx checks the stop context before each later OnStop hook and skips them all once it has ended, which would leave the send half, telemetry's flush and the connections unclosed (found in review). A released attempt doesn't count, so deploys can't use up a long job's attempts (Saif's call in review).
- `Worker.Check()` fails with `ErrNotServing` until every receiver is serving, as broadcast's `Receiver.Check()`; `ErrNotStarted` stays the Producer's. It covers the runner's lifecycle, not the broker's health, and keeps passing while `Receive` fails, so one broker outage doesn't take every replica out of readiness (as broadcast decided for its heartbeat); the queue's receive-failing warning and the connection's own check report the broker.

### 8. Messages, IDs and the frame

- The Producer encodes the value through the chain, sets the content type, injects the trace context into `Metadata`, and takes the ID from `WithID(id)` or a fresh UUIDv7 (`google/uuid`: time-sortable, already in the graph, and not worth hand-rolling). A deterministic `WithID` lets brokers with duplicate detection (Service Bus, SQS FIFO) drop a re-send.
- A generated protobuf message at the proto path `saifmahmud/pkg/queue/v1/frame.proto` (the buf module root sits above `saifmahmud/`), proto package `saifmahmud.pkg.queue.v1`, Go package `queue/framepb`, holds `id`, `content_type`, `metadata` and `body`. `queue.MarshalFrame(Message)` and `queue.UnmarshalFrame([]byte)` are exported for connectors whose broker has no properties (Storage Queue) or too few (SQS beyond 10 attributes). Generated through `go:generate` with buf (`buf.gen.yaml` with `opt: module=go.saifmahmud.name/pkg/queue/framepb`, so the Go file lands in `framepb/` despite the nested proto path), and covered by `make check-generated`. The path matters: protobuf-go's global registry panics at init when two generated files share a path, and broadcast's frame is registered as plain `frame.proto`, so a queue frame at the same path would crash every binary importing both (found in review). A test imports both framepb packages.

### 9. Codecs

`CodecGroup` (`group:"queue:codec"`) with `ProvideCodec`, collected into a chain that always holds `protobuf.Codec`, `protobuf.JSONCodec` and `codec.JSON`. A proto message encodes as binary protobuf, anything else as JSON. On receipt, the content type and the handler's type pick the decoder: JSON into a proto message goes through protojson, JSON into a struct through `encoding/json`, so a handler gets its typed value whatever the producer sent and never unmarshals bytes itself (Saif asked for JSON beside protobuf for producers that send it). The core imports `codec/protobuf` for that. broadcast's two checks carry over: `ErrUnreadableCodec` at build, `json.Valid` before decoding a JSON or `+json` body (`ErrInvalidJSON`).

### 10. The local connector and the in-memory broker

`queue.Memory` is an in-memory broker exported by the core, whose `Connector()` registers as a connector. `queue.Local` is the connector `queue.Module` registers as `local`, over a `Memory` of its own.

- A send to a queue some receiver has opened is queued; a send to any other queue fails with `ErrNoRoute`, so a forgotten mode or queue fails loudly rather than vanishing. amqpqueue can't tell (Decision 11), so the guarantee is the local connector's, not every connector's.
- `Retry(after)` re-queues on a timer, with the attempt counted. `DeadLetter` keeps the message, readable through `Memory.DeadLetters(name)`. No lease: nothing else can take a message.
- Nothing survives a restart, and dead letters are kept without bound, so `local` is for development and single-binary tools, not production; it's one reason `mode` has no default.
- A send succeeds only once the receiving side has opened its queue, so in a test or a single binary the receiving app starts first, and an OnStart hook that sends runs after the runner's hooks; the queue and queuetest READMEs say so.
- `queuetest.Hub` is `queue.Memory` under an alias, so several apps in a test sharing one act as services on one broker; it's the same code as `local`, not a second implementation.

### 11. The amqp connector

Saif's decision in implementation (2026-12-08): operators provision every queue, and the mandatory-return guarantee for sends is dropped. go-rabbitmq exposes no channel to declare on, declaring a queue only as it starts consuming it, and its return handler races the confirm, so neither declaring the topology nor failing a send to a missing queue could be done on it; changing amqpclient to hand out a raw amqp091 connection was the alternative, rejected as an extra module change and pull request.

- `amqpqueue.Config` holds `Client` (`client`, an `amqpclient.Config`) and `RetryTiers` (`retry_tiers`, a list of durations, each positive; empty means `DefaultRetryTiers`, the powers of two from 1s to 512s, which cover the core's default 5m `retry_max_delay`). Each half builds its own connection through `amqpclient.Provider` when it opens, named `queue-send` and `queue-receive`: RabbitMQ blocks a publishing connection under memory pressure, which mustn't stall acknowledgements.
- Every republish (`Retry`, `Release`, `DeadLetter`) goes through a publisher on the send connection, with confirms, never on `queue-receive`. So the receive half needs the send half open: the core's runner takes the Producer as a dependency, as broadcast's runner takes the Broadcaster, so the send half opens first and closes last.
- The names amqpqueue uses (`<q>.dlq`, `<q>.retry.<seconds>`) hold a dot, which no queue name can, so a handler's queue can't collide with one.
- Sending: one publisher in confirm mode; each send is persistent, not mandatory, to the default exchange with the queue as routing key, carrying the ID, content type, a timestamp, and the metadata as headers, and waits for its confirm; failures go through `amqpfaults.From`. A send to a queue that doesn't exist is confirmed and dropped by the broker; the README warns plainly that the queue must exist.
- Topology: the connector declares nothing. The operator provisions `<q>` as a durable quorum queue with `x-dead-letter-exchange` `""`, `x-dead-letter-routing-key` `<q>.dlq`, `x-dead-letter-strategy` `at-least-once` and `x-overflow` `reject-publish` (so the broker's own delivery limit, 20 by default, also lands in the DLQ, and that hop can't lose a message: quorum queues dead-letter at most once by default); `<q>.dlq` as a durable quorum queue; and, for each tier, `<q>.retry.<seconds>` as a durable quorum queue with `x-message-ttl` at the tier, `x-dead-letter-exchange` `""`, `x-dead-letter-routing-key` `<q>`, `x-dead-letter-strategy` `at-least-once` and `x-overflow` `reject-publish`, so the expiry hop back to `<q>` is at least once too. The README lists the names and arguments as a ready-to-use definitions example. The consumer doesn't declare (go-rabbitmq's no-declare option); a missing `<q>` fails `OpenReceiver` with an error naming it. A missing retry queue or DLQ can't be detected and loses the messages republished to it, so the README calls provisioning every tier mandatory.
- `Retry(after)`: rounded up to the shortest tier at or above it, republished with its confirm to `<q>.retry.<seconds>`, carrying `x-attempt`, then the original is acked. "Not before" allows the rounding, and the tiers bound the number of retry queues whatever delays handlers ask for. Any delay above the longest tier, the policy's backoff or a handler's `queue.Retry(d)`, uses the longest tier, logged once per queue: amqpqueue's documented exception to "not before". The README says `retry_tiers` should reach the queue's `retry_max_delay`; there's no startup check, since the connector isn't told the resolved delay (Saif's call: a `ReceiveOptions` field would have meant a queue 0.2.0 and a third pull request). `Retry(0)` republishes straight to `<q>`. Per-message TTLs in one retry queue were rejected: RabbitMQ only expires the message at a queue's head, so a short delay would wait behind a long one.
- `Release`: republished straight to `<q>` with `x-attempt` one less than the attempt it cut off, so the next delivery reports the same attempt number, then acked.
- `DeadLetter(reason)`: republished to `<q>.dlq` with `x-dead-letter-reason`, then acked.
- `Attempt()`: one plus `x-attempt`, plus the broker's redelivery count, `x-delivery-count`, for a copy redelivered after a crash or a lost channel. `x-acquired-count` isn't read: RabbitMQ raises it for every assignment, a `basic.nack` requeue included, while `x-delivery-count` rises for crashes, lost channels and `basic.reject` but not `basic.nack` (checked against 4.3). A receiver that closes cancels its consumer first, on the channel its latest delivery showed, then nacks the messages it prefetched, so nothing more arrives and they aren't delivered straight back and counted when the channel closes.
- A consumer the broker cancels, past its consumer timeout say, is resumed by go-rabbitmq itself: its channel manager listens for the cancel, reconnects on a new channel, closing the old one, and the consumer restarts its goroutines. The held delivery's settlement then fails with `ErrLeaseLost` on the closed channel.
- Consuming: manual acknowledgement, concurrency and prefetch both `Concurrency`, and the consumer argument `x-consumer-timeout` set to `ReceiveOptions.HandlerTimeout` (which already includes the core's `SettleTimeout`) plus a minute of margin, so RabbitMQ doesn't take back a message a long handler still holds. A consumer argument rather than a queue argument, since queue arguments can't change once declared and the timeout can. It needs RabbitMQ 4.3; the README says older brokers need a `consumer-timeout` policy instead. No `Lease`: RabbitMQ has no lock to renew.
- go-rabbitmq exposes no reconnect notification, so a handler whose channel dropped runs on; its settlement then fails with `ErrLeaseLost`, logged once and counted, and the broker has already re-queued the message. A republishing settlement checks the delivery's channel first and publishes no copy when it has closed. A copy that can't be published hands the delivery back with `basic.reject`, so it doesn't hold a prefetch slot and its next delivery counts as a redelivery: a settlement that keeps failing still uses up attempts rather than spinning. A publish is retried within its context while the channel reconnects, while the broker blocks or slows publishing, and after a negative confirmation, since amqp091 reports confirms outstanding at a channel's shutdown as negative ones, indistinguishable from the broker's.
- The provisioned quorum queue's `x-delivery-limit` (20 when unset) dead-letters natively a message whose consumer keeps crashing, without a reason header and possibly before `max_attempts`: amqpqueue's documented exception, with the README advising a limit at or above `max_attempts`.

### 12. Telemetry

As broadcast's Decision 12: optional `trace.TracerProvider`, `metric.MeterProvider` and `propagation.TextMapPropagator`. A producer span `send <queue>` per send, its context in the metadata; a consumer span `process <queue>` per attempt, parented on it, with the attempt number and the settlement as attributes. semconv v1.43.0 messaging instruments where they exist (`messaging.client.sent.messages`, `messaging.client.consumed.messages`, `messaging.process.duration`, with `error.type`), attributed with `queue.<connector>` and the queue's name; and `queue.retried.messages`, `queue.dead_lettered.messages`, `queue.dropped.messages` (reason `requested` or `exhausted`) and `queue.lease.lost`, named by the module. A stable `error.type` per sentinel, as broadcast does.

### 13. The test double

`queuetest.Spy` implements `queue.Sender`, recording sends and failing with a set error. `queuetest.Hub` is a type alias of `queue.Memory`, whose zero value is ready: its `Connector()` registers through `ProvideConnector`, and its `DeadLetters(name)` lets a test assert on what its handler gave up on. A wrapper type would only forward to the Memory (changed in PR 2's review).

## Implementation review fixes

Round 1 of the implementation review (2026-12-08), each with a regression test in queue's suite:

1. A lease lost after the handler's timeout fired, or while the handler was returning, was missed and the attempt settled: the worker read the timeout context's cause before stopping renewal. It now stops renewing first and reads the cause from the lease context (`TestWorkerLeaseLostAfterTheTimeoutSettlesNothing`, `TestWorkerLeaseLostAsTheHandlerReturnsSettlesNothing`).
2. Settlements ran on an unbounded context, so a blocked one held its worker slot forever and, straddling Stop, made fx skip every later OnStop hook. Every settlement is now bounded by `SettleTimeout`, and Stop cancels those still running `stopReserve` (1s) before its deadline (`TestWorkerHangingSettlementIsBounded`, `TestWorkerSettlementBoundedOutsideStop`). Stop's cut-off now runs on real time, not the worker's injectable clock, since it's measured against the stop context's real deadline.
3. Renewals ran on the attempt's context, so once Stop cut an attempt off they failed and the lock could lapse before the release. They now run on a context detached from the attempt's cancellation, ended by the attempt settling or by Stop giving up (`TestWorkerRenewsWhileACutOffHandlerWindsDown`).
4. `ErrNotServing` added for `Worker.Check` and `Worker.Serve` before `Start`, as broadcast's Receiver; `ErrNotStarted` is the Producer's only.
5. A send failing the queue-name check or ID generation is now traced and counted, with `error.type` `invalid_queue`.
6. `Memory` hands each delivery its own copy of the message and keeps the queued one untouched, and `DeadLetters` returns copies, so a handler's edits never reach a later attempt.
7. The Producer wraps a connector's send error as `sending: %w`, since connectors already name the queue.

Round 2 (2026-12-08):

1. A handler ignoring cancellation made Stop use its whole context, so fx skipped every later OnStop hook. Stop now returns half of `stopReserve` before its deadline whatever handlers do, logging each attempt it leaves running at Error with its queue and message ID (`TestWorkerStopLeavesAHandlerIgnoringCancellationBehind`).
2. A hanging Renew kept the renewal loop from noticing the lock lapse. Each Renew now runs against the current expiry; reaching it cancels the attempt with `ErrLeaseLost`, logged and counted once, and abandons the call (`TestWorkerHangingRenewalLosesTheLeaseAtExpiry`). When the attempt finishes during a renewal, the worker cancels the call and waits for it until the expiry, so a loss it reports still counts.
3. Renewal outlived a handler stuck past its timeout indefinitely, holding the message (and past SQS's 12h limit the policy check relies on). Renewal now stops `SettleTimeout` after the handler's timeout or Stop's cut-off, whichever comes first, and the lapse that follows counts as a lost lease (`TestWorkerStopsRenewingAStuckHandlerAfterItsTimeout`); Decision 6 says so.
4. Once Stop gave up on settlements, the renewal loop retried on a cancelled context and then counted a lease loss that didn't happen. It now returns quietly when its context ends (covered by the round 2 finding 1 test, which advances the clock past the expiry afterwards).
5. `Memory` kept a closed receiver's queue routable, so a local-mode send after the worker stopped succeeded and vanished. It now counts open receivers per queue and fails a send with `ErrNoRoute` while none is open, keeping the queued messages for the next receiver (`TestMemoryNoRouteOnceTheLastReceiverCloses`).
6. A bad mode, or a duplicate connector name, failed startup only when something injected the Producer or Worker. `Module` now invokes the selection, opening nothing (`TestConnectorBadModeFailsWithoutInjection`).
7. `Handler`'s unused type name is deleted.

Round 3 (2026-12-08):

1. When the attempt finished during a renewal that ignored cancellation and the lease lapsed first, the worker treated the renewal as ended and settled on a lapsed lock. Reaching the expiry in that wait now counts as the lease lost, so nothing is settled (`TestWorkerLeaseLapsingAsTheHandlerReturnsSettlesNothing`).
2. Stop with a context that has no deadline cancelled settlements at once once it ended, so cut-off attempts' releases got a dead context. Without a deadline the cut-off attempts now get `SettleTimeout` from the cut-off before settlements are cancelled, and drain waits on its own timers, not the ended context (`TestWorkerStopWithoutADeadlineStillReleases`).
3. `ReceiveOptions.HandlerTimeout` is now the longest the worker holds a message, the handler timeout plus `SettleTimeout`, so a connector's policy check covers the renewal grace (Decision 3; `TestWorkerTimeout`, `TestWorkerTimeoutResolution`).
4. An attempt Stop cut off is released only when its error wraps `context.Canceled`, the cut-off's own failure; a deliberate `ErrDeadLetter`, `ErrDrop` or permanent fault returned while winding down follows the normal table, so a poison message doesn't return uncounted on every deploy (`TestDecideRowsInOrder`, `TestWorkerStopDeadLettersARequestedDeadLetterDuringWindDown`).
5. The queue spec's send-only scenario names a broker connector, and the local-mode requirement says a process sends to its own queues only while its worker receives them.
6. Two over-long doc comments re-wrapped at 120 columns.

Round 4 (2026-12-08):

1. A lease lost while a Stop-cut-off handler wound down was still settled: Stop's cancellation fixed the lease context's cause first, so the later loss couldn't show. The loss is now recorded in a flag the renewal loop sets, which the settlement decision reads (`TestWorkerLeaseLostDuringStopWindDownSettlesNothing`).
2. Round 3's narrowing of the stop-release row to `context.Canceled` let a client reporting cancellation in its own form use up an attempt per deploy. Decision 5's table now keeps the explicit rows (lost lease, nil, `ErrDrop`, `ErrDeadLetter`, `Retry(d)`, undecodable, permanent fault) ahead, and releases every failure of a cut-off attempt that would otherwise take the backoff retry, panics and timeouts included (`TestDecideRowsInOrder`).
3. Stop without a deadline closed the receivers on its ended context; they now close on `SettleTimeout` of their own (`TestWorkerStopWithoutADeadlineClosesOnALiveContext`).
4. `Receiver.Close`'s godoc says a stuck attempt may still hold a delivery, whose later settlement must fail cleanly.
5. A recovered panic is logged with its stack at Error when it's recovered, whatever the settlement, rather than only beside a retry or dead letter (`TestWorkerPanicDuringStopIsLoggedWithItsStack`).
6. A send to an invalid queue name is traced and counted under the fixed destination `invalid`, so names built from input can't inflate span names or metric cardinality (`TestSendInvalidQueue`).

Round 5 (2026-12-08):

1. Queue names are now lowercase letters, digits, `-` and `_` only, since a `queues.<name>` entry loaded through configloader can't reach an uppercase or dotted name; Decision 5 says why, and Decision 11 drops amqpqueue's reserved-name check, which no name can now trip (`TestQueueNames`).
2. The retried, dead-lettered and dropped counters and their logs now follow a settlement that succeeded; a failed one logs only "settling queue message", and a lease lost that way only the lease-lost count, so one redelivered message isn't counted twice (reversing round 1's counting-first; `TestWorkerFailedSettlementIsNotCountedAsDone`).
3. `SettleTimeout`'s godoc and the README's Stopping section say what its 5s is for (winding down and settling cut-off attempts, the renewal grace, the settlement bound) and that later stop steps are guaranteed about half a second.
4. `DefaultSettleTimeout` is renamed `SettleTimeout` and lives in worker.go beside Worker: it has no Config field, so it isn't a Default*, and config.go holds operator config only. Earlier entries in this record use the new name.

Round 6 (2026-12-08):

1. Closing the Producer took a write lock that waited, whatever the stop context said, for every send in flight, so one made with a background context while the broker held publishes kept the Producer's OnStop blocked to fx's deadline and every later hook was skipped. close now waits for sends in flight only until its context ends, then cancels the contexts it gave them, and closes the send half on what's left; sends after it begins still fail with `ErrNotStarted` (`TestCloseGivesUpOnASendBlockedOnTheBroker`).
2. The README's Checks section says Worker.Check belongs in readiness only in commands that list ProvideRunner, since it never passes in one without.
3. A handler's `queue.Retry(d)` records the stable `error.type` `retry` (`TestHandlerAsksForADelay`).

Round 7 (2026-12-08, final):

1. The "queue receive failing" warning was logged once per worker goroutine; the failing state now lives on the queue, so each queue logs once per outage whatever its concurrency (`TestWorkerReceiveFailuresLogOncePerQueueWhateverTheConcurrency`).
2. `Worker.Check`'s godoc and the README say it covers the runner's lifecycle, not broker health, and keeps passing while receiving fails, pointing at the warning and the connection's own check; Decision 7 says so.
3. A settlement whose connector call fails now records `queue.settlement` `none` and the error on the consumer span, rather than the settlement decided (`TestWorkerFailedSettlementShowsOnTheSpan`).
4. `ReceiveOptions.HandlerTimeout`'s godoc says it's the hold when the handler honours its timeout, that winding down and settling can add up to `SettleTimeout` more, and that a connector sizing a broker-side timeout from it adds its own margin.

Implementing amqpqueue (2026-12-08): go-rabbitmq can neither declare a queue it doesn't consume nor tell a send's return from its confirm reliably. Saif decided operators provision every queue and amqpqueue's sends lose the no-route guarantee (Decision 11); `retry_tiers` became amqpqueue config, and any delay beyond the longest tier is capped at it, logged once per queue; Saif dropped the open-time check against the queue's `retry_max_delay`, which would have needed a `ReceiveOptions` field, a queue 0.2.0 and a third pull request, so two pull requests stay; the queue spec's no-route requirement now holds where the connector can tell, as the local connector can.

PR 2 round 1 (2026-12-08), each with a regression test in amqpqueue's or queuetest's suite:

1. Retry, Release and DeadLetter published their copy before acknowledging, so on a delivery whose channel had already dropped the copy went out while the broker requeued the original. They now check the delivery's channel first and fail with `ErrLeaseLost` without publishing (`TestSettlingAcrossADroppedChannelMakesNoCopy`).
2. A republish that failed left the delivery unsettled on a live channel, holding a prefetch slot until the consumer timeout cancelled the consumer. A blocked or flow-paused publisher is now retried within the settle context, and a copy that still can't be published hands the delivery back with `basic.nack` (`TestFailedRepublishHandsTheDeliveryBack`).
3. A connection dropped between publish and confirm surfaced as `ErrNacked`, since amqp091 resolves outstanding confirms as negative on shutdown. Those can't be told apart from the broker's own nack, so every negative confirmation is retried within the context and `ErrNacked` reported only when it persists (`TestRetryableFailures`; dropping the connection between publish and confirm isn't reliably reproducible, so the classification is tested and the reason is in `retryable`'s comment).
4. A receiver closing nacked its prefetched messages, which raised `x-acquired-count`, which the attempt number read, so each deploy used up an attempt on messages that never ran. Attempts now come from `x-delivery-count` only, and a closing receiver cancels its consumer before nacking, so the messages aren't delivered straight back and counted at the channel's close (`TestStopWithPrefetchedMessagesKeepsTheirAttempt`).
5. Metadata keys starting `x-` were dropped from a delivery, losing B3's multi-header trace context. Only the broker's and the connector's own headers are dropped now (`TestXPrefixedMetadataRoundTrips`).
6. The README documents the quorum queue's native delivery limit as amqpqueue's exception, and the definitions example sets `x-delivery-limit` to 20, at or above the default `max_attempts`.
7. A publish after the send half closed spun on `ErrClosed` until its context ended; it now fails at once with `ErrSendNotOpen` (`TestSendAfterCloseFailsAtOnce`).
8. `Producer.Send`'s godoc says `ErrNoRoute` comes only where the connector can tell, and `SendCloser.Send`'s godoc is re-wrapped at 120 columns.
9. `queuetest.Hub` is a type alias of `queue.Memory`, and `NewHub` is gone: the struct only forwarded to the Memory it held (Decision 13).

PR 2 round 2 (2026-12-08):

1. A consumer the broker cancelled was thought to stop receiving until a reconnect, and the receiver gained a path recreating it, failing Receive with `ErrConsumerCancelled` meanwhile. Round 3 found the premise wrong (go-rabbitmq resumes a cancelled consumer) and the path racing go-rabbitmq's recovery, so it was removed; the test stayed, renamed (`TestBrokerCancelledConsumerResumes`).
2. A copy that couldn't be published handed the delivery back with `basic.nack`, which doesn't raise `x-delivery-count`, so a failing settlement could spin on one attempt. It now uses `basic.reject`, which counts as a redelivery (`TestFailedRepublishHandsTheDeliveryBack` expects attempt 2).
3. Close cancelled the consumer only from inside a handler holding a delivery, so on an idle queue a message arriving as Close began could be dropped by go-rabbitmq and redelivered with its count raised. Close now cancels the consumer first, on the channel its latest delivery showed (`TestMessageArrivingAsCloseBeginsKeepsItsAttempt`).
4. The send half's Close runs once, since a second close of an amqpclient connection blocks.
5. The delivery's channel is asserted directly, go-rabbitmq always giving one.
6. Task 4.2 names `Hub` as an alias of `queue.Memory`.

PR 2 round 3 (2026-12-08):

1. The recreate path, its `NotifyCancel` listener and `ErrConsumerCancelled` are removed: go-rabbitmq v0.16.1 resumes a broker-cancelled consumer on a new channel, and the path raced that recovery and itself (a cancel during startup closing a nil consumer, a cancel while recreating dropped, one consumer closed twice, a freshly reconnected channel closed). `TestBrokerCancelledConsumerResumes` holds a message past a 1s consumer timeout and checks a later message is received and settled, and that settling a delivery from a closed channel fails with `ErrLeaseLost`.
2. Close skips cancelling the consumer on a channel that has closed since its latest delivery, go-rabbitmq having resumed on a new one, and doesn't warn about it.
3. The Spy is swapped in with `fx.Decorate(func() queue.Sender { return spy })`, which never builds the real Producer, so the configured connector's send half never opens (`TestSpyReplacesTheProducer` counts it); the queuetest README, the Spy's godoc and queue's Test Helpers say so.
4. amqpqueue's Provisioning section is a subsection of Usage, keeping the constitution's README order.

PR 2 round 4 (2026-12-08):

1. While the send channel reconnected, go-rabbitmq installed the new channel before turning confirm mode back on, and a publish then got no confirmation, which publish dereferenced. A missing confirmation is now `ErrUnconfirmed`, retried like a negative one (`TestMissingConfirmationIsRetryable`).
2. The README says a channel dropping after a copy is confirmed but before the original's acknowledgement leaves both alive, with the same message ID.
3. A copy keeps the message's content-encoding, correlation-id, reply-to, type, app-id and priority, not only its ID, content type, timestamp and headers; user-id stays out, since the broker checks it against the publishing user (`TestRepublishKeepsAnotherProducersProperties`).
4. Both READMEs say Send waits for the broker until its context ends, so callers bound it.
5. Close's consumer cancel now completes before any handler hands a delivery back, through a done channel per cancelled channel, so the broker doesn't deliver it straight back to the still-registered consumer.

PR 2 round 5 (2026-12-08, final):

1. A publish the broker kept refusing with a channel exception was retried every 100ms until its context ended, then reported as a bare `ErrNacked` or `ErrClosed`. The send half now records the exception its channel was last closed with, from go-rabbitmq's reconnect log line, whose argument is the `*amqp.Error`; a non-transient one (denied, constraint, input, missing, through `amqpfaults`) fails the publish at once, and a publish that runs out of context reports the last one beside its failure (`TestRefusedPublishFailsPromptlyWithItsCause`, expecting `faults.ErrAccessDenied` for a user without write permission).

The suite's intermittent failures under `-race` were Docker losing a container's AMQP port mapping ("port 5672/tcp not found") while about twenty brokers started at once; `startBroker` now replaces a container whose port doesn't show within ten seconds, up to three times. `TestRedeliveryThenRetryDoesntDoubleCount`'s single failure in round 1 didn't recur in fifteen further runs, so its cause wasn't found.

The worker's injectable clock now waits for a time rather than a duration, so a renewal falls due when it should however late its wait is registered; tests drive it through `SetClock(w, now, until)`.

## Risks / Trade-offs

- [A handler that isn't idempotent repeats side effects] → at-least-once is the contract, said in the README; `DeliveryFrom` gives every attempt the message's stable ID as a key.
- [No jitter: a mass failure retries in lockstep] → retries are spread by when each message failed; jitter would multiply amqpqueue's retry queues.
- [Republish-then-ack in amqpqueue isn't atomic] → a crash between them duplicates the message, which at-least-once allows; the republish is confirmed before the ack, and every broker-side dead-letter hop is provisioned at least once, so no step loses one.
- [An app forgets `validate:"-"` on a connector section] → a staged, invalid section fails startup; the README's example carries the tag.
- [RabbitMQ before 4.3 ignores the consumer timeout argument] → the README names the policy to set instead.
- [A send through amqpqueue to a queue that doesn't exist is confirmed and dropped] → Saif's call: go-rabbitmq's return handler races the confirm, so the connector can't tell; the README warns that the queue must exist, and operators provision it before any service sends to it.
- [A missing retry queue or DLQ loses what's republished to it] → the README calls provisioning every tier and the DLQ mandatory and gives a ready-to-use definitions example; a missing `<q>` itself fails startup.

## Migration Plan

1. Pull request 1: `queue` 0.1.0 with the local connector and the in-memory broker, registered in `go.work`, with its README row. Merging publishes it (merged as #100).
2. Pull request 2, once `queue/v0.1.0` is tagged: `amqp/amqpqueue` and `testing/queuetest` at 0.1.0, `queue` 0.1.1 for its README's Test Helpers section, `docs/queue.md`, and the archive.

queue's own tests use the in-memory broker and fakes in its test files; they can't import `queuetest`.

## Docs rollup at archive

A `docs/queue.md`: why the core owns the policy and connectors only mechanics (the broker comparison table above), why receiving is pull, why the lease is renewed by the core, why amqpqueue rounds delays into operator-provisioned retry tiers, declares nothing and can't detect a send to a missing queue, and uses a consumer timeout argument, and how upstream connectors for Service Bus, Storage Queue and SQS map onto the interface.

## Open Questions

- broadcast's frame is registered under the plain path `frame.proto`, which collides with any other generated `frame.proto` a binary links. Moving it to `saifmahmud/pkg/broadcast/v1/frame.proto` is a broadcast change of its own, outside this one (found in this change's review).

## Outcome

Shipped in two pull requests: sikhlana/pkg#100 (`queue` 0.1.0, released 2026-12-08) and the pull request that archives this change (`amqp/amqpqueue` and `testing/queuetest` at 0.1.0, `queue` 0.1.1, `docs/queue.md`).

Deviations from the reviewed proposal, each recorded above with its reason:

- Saif's calls during implementation: queue names are lowercase letters, digits, `-` and `_`; amqpqueue declares nothing and operators provision every queue, sends aren't mandatory (go-rabbitmq exposes no channel to declare on, and its return handler races the confirm), and there's no startup check of retry tiers, so a delay beyond the longest tier is capped at it.
- `DefaultSettleTimeout` became `SettleTimeout`; `ReceiveOptions.HandlerTimeout` includes it; `ErrNotServing` joined the sentinels; `queuetest.Hub` is an alias of `queue.Memory` rather than a wrapper.
- amqpqueue counts redeliveries from `x-delivery-count` only, hands back a copy it can't publish with basic.reject, and reads two things go-rabbitmq v0.16.1 exposes only through its logger: that a consumer has started, and the exception a publisher's channel closed with.

Open follow-ups:

- broadcast's frame collides at the proto path `frame.proto` (Open Questions).
- `TestRedeliveryThenRetryDoesntDoubleCount` failed once in an early PR 2 round and never again in about 20 runs; its cause is unknown.
- amqpqueue's two log-line dependencies need checking on any go-rabbitmq bump; the integration tests would fail if either broke.
- Untested against real infrastructure beyond a single RabbitMQ 4.3 container: clusters, brokers older than 4.3 with the `consumer-timeout` policy, and the definitions file imported in production.
