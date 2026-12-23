# Proposal

## Why

Services need to hand work to each other durably: one service sends a message, another service's worker handles it at least once, retrying what failed transiently and setting aside what never will. Nothing in the repo does that. `amqp/amqpclient` only connects, and `broadcast` is best-effort and stays inside one service. The earlier library's `messaging` did, but its backends were a hard-wired operator switch, its retry policy differed per backend, it had no per-handler timeout or lock renewal on AMQP, and its fan-out mode overlapped what `broadcast` now covers. This brings the idea over as a point-to-point work queue on the repo's own codec, faults, AMQP and telemetry modules, with a connector interface that upstream projects' Azure Service Bus, Azure Storage Queue and SQS connectors can implement.

## What Changes

- New module `queue`, the core:
  - a Sender that encodes a value through a chain of codecs and sends it to a named queue, returning once the broker has it, and a Worker, opted in to running by `ProvideRunner`, that pulls messages from each queue with a handler and runs that handler on them;
  - a contract of at-least-once delivery with no ordering guarantee, so handlers are idempotent; one handler per queue;
  - the retry policy owned by the core, the same for every connector: a handler's result, a `faults` category, a panic or a timeout decides between acknowledging, retrying after an exponential backoff (or a delay the handler asks for), and dead-lettering or dropping once `max_attempts` is reached;
  - a per-handler timeout, set by the developer when registering the handler and overridable by the operator per queue, with the handler's context cancelled when it runs out;
  - lease renewal: while a handler runs, the core renews the broker's lock on the message, and cancels the handler when the lock is lost to another consumer;
  - connectors registered under unique names, the operator's `mode` choosing one, each reading its own config section; the send half opens with the Sender and the receive half only with the runner; a connector that can't carry out a queue's policy (hold a message for its handler's timeout, or reach its attempts before the broker dead-letters natively) fails startup;
  - a structured message (ID, content type, metadata, body) that connectors map onto their broker's own properties, and an exported protobuf frame for brokers without them;
  - protobuf binary, protojson and JSON codecs always present, so a handler receives a typed value whatever its producer sent;
  - a built-in `local` connector: an in-memory queue delivering to the process's own handlers with the full policy;
  - spans and metrics following OpenTelemetry's messaging conventions, by injection.
- New module `amqp/amqpqueue`: a connector over RabbitMQ on amqpclient's connection: confirmed, persistent sends to the default exchange; retries through operator-configured delay tiers, each a retry queue; quorum queues, retry queues and dead-letter queues the operator provisions, the connector declaring none; a per-consumer acknowledgement timeout from the handler's timeout.
- New module `testing/queuetest`: a spy Sender, and an in-memory hub connecting several apps in one test.

## Capabilities

### New Capabilities

- `queue`: sending messages to named queues and handling each at least once in one consumer, with a retry, timeout, lease and dead-letter policy the same for every connector the operator selects.
- `amqpqueue`: carrying queue messages over RabbitMQ, with retry delays and dead-letter queues on the broker.
- `queuetest`: recording sends and linking several apps in one test through an in-memory queue, which consumers' tests depend on.

### Modified Capabilities

None.

## Impact

- `queue`, new at 0.1.0: singleton Sender and Worker from its Module, a `ProvideRunner` for consuming, a Config (`mode`, the policy keys, and per-queue overrides under `queues`), and helpers to register connectors, handlers and codecs. Exposure: singleton. Requires `codec`, `faults`, `kernelrun`, `google.golang.org/protobuf`, `github.com/google/uuid`, fx and OpenTelemetry's API.
- `amqp/amqpqueue`, new at 0.1.0: a Module registering the `amqp` connector; no Provider or runner of its own; its Config is the app's `amqp` section under queue's. Requires `queue`, `amqp/amqpclient`, `amqp/amqpfaults`, `config/configvalidator`, `github.com/wagslane/go-rabbitmq` and `github.com/rabbitmq/amqp091-go`.
- `testing/queuetest`, new at 0.1.0: test doubles only, no Module, Config or runner. Requires `queue`.
- No existing module changes. All three are registered in `go.work` and get root README rows.
- Azure Service Bus, Azure Storage Queue and SQS connectors stay in upstream projects; the connector interface is shaped so each fits.
- Two pull requests: `queue` first, since the other two require it published; then the connector, the test double, the docs and the archive.
