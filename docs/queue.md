# Queue

[queue/README.md](../queue/README.md) says how to send, handle, configure the policy and write a connector; [amqp/amqpqueue/README.md](../amqp/amqpqueue/README.md) says how to configure and provision the RabbitMQ connector, and [testing/queuetest/README.md](../testing/queuetest/README.md) how to test code that sends or handles. This page says why the module is shaped the way it is. The full discussion, with every review fix, is in the [add-queue](../openspec/changes/archive/2026-12-08-add-queue/design.md) change. For fan-out to every replica of a service, rather than one consumer per message, see [broadcast](./broadcast.md).

## The core owns the policy; connectors own mechanics

What a handler's error means, how many attempts a message gets, how long between them and what happens at the end are decided once, in the core, the same whatever carries the messages. go-modules' messaging, the prior art, left "transient" to each backend: Storage Queue let a visibility timeout lapse, Service Bus abandoned, and AMQP nacked with requeue, which redelivers at once, so a failing handler spun. An app couldn't change mode without changing its failure behaviour.

The brokers a connector has to fit agree on very little:

| | RabbitMQ | Service Bus | Storage Queue | SQS |
|---|---|---|---|---|
| Retry later | none native | schedule a copy, complete the original | UpdateMessage with a visibility | ChangeMessageVisibility |
| Attempt count | x-delivery-count, x-acquired-count | DeliveryCount | DequeueCount | ApproximateReceiveCount |
| Dead letter now | publish to a DLQ | DeadLetter, native | copy to a poison queue, delete | send to the DLQ, delete |
| Lock | none; consumer timeout | up to 5 min, renewable | up to 7 days, renewable | up to 12 h from receive |
| Metadata | headers | application properties | none | 10 attributes |

So a connector implements the verbs every broker can, fetch, acknowledge, retry after a delay, release, dead-letter and, where the broker locks a message, renew, and nothing else. Its settlements report ErrLeaseLost when the message is no longer its to settle, and its OpenReceiver refuses, with ErrPolicyUnsupported, a policy its broker can't honour, such as a handler timeout longer than SQS will hold a message, or more attempts than Service Bus' MaxDeliveryCount allows. A mismatch fails startup instead of turning into duplicates or early dead letters.

Messages travel as broker messages, not opaque frames as broadcast's do: queues cross service boundaries, and a dead letter readable in the broker's console, or a queue a consumer in another language reads, needs the broker's own properties. The exported frame is only for brokers with none (Storage Queue) or too few (SQS). Its `.proto` sits at a package-shaped path, for the reason [broadcast's](./broadcast.md#connectors-carry-opaque-frames) does.

## Receiving is pull

The core's workers call Receive; the connector doesn't call the core. The core owns concurrency, so a queue's concurrency is a policy key like any other, and stopping is just not calling Receive again. A push client adapts with a channel, as amqpqueue does over go-rabbitmq's consumer. A connector fetches no more than its concurrency ahead, because a fetched message's lock or consumer timeout runs while it waits.

## The core renews the lease

Service Bus and Storage Queue lock a delivered message for a while; a handler that outlasts the lock loses its message to another consumer. Only the core knows when a handler finishes and only the core can cancel it, so the core renews a delivery's lease, at two-thirds of the time left, while the attempt runs, and cancels the attempt with ErrLeaseLost as its cause when a renewal reports the message gone or the lock lapses. Renewal carries on for SettleTimeout past the handler's timeout or the stop cut-off, so a handler winding down keeps its lock, then stops, so a stuck handler can't hold a message for ever. The interval comes from the broker's lock, not from config, so it can't drift from it.

## Stopping hands back what's unfinished

A deploy shouldn't use up a long job's attempts, or leave its message locked until a timeout lapses. When the app stops, the worker lets attempts finish until SettleTimeout before the stop deadline, then cancels the rest and releases each message, back to its queue at once and without counting the attempt. A handler's deliberate result during the wind-down, a dead letter or a permanent fault, still counts. The margin matters because fx skips every later stop hook once the stop context has ended; the worker always returns half a second before it, whatever handlers do, so the send half closes and telemetry flushes.

## amqpqueue: provisioned queues, tiered retries, a consumer timeout

RabbitMQ has no "retry later". A per-message TTL on one delay queue doesn't work either: RabbitMQ only expires a message at a queue's head, so a short delay would wait behind a long one. amqpqueue republishes a retried message to one retry queue per delay tier, whose message lifetime returns it to its queue, rounding the delay up to the shortest tier at or above it. The tiers are operator config (powers of two from 1s to 512s by default), which bounds the number of retry queues whatever delays handlers ask for; a delay beyond the longest tier waits on it, logged once per queue.

amqpqueue declares nothing, and a send to a queue that doesn't exist is confirmed and dropped. go-rabbitmq hands out no channel: it declares a queue only as it starts consuming it, so it can't declare a dead-letter or retry queue, which must have no consumer; and its return handler runs on its own goroutine, so a send can see its confirm before the broker's return for the same message is handled. Saif chose operator provisioning and dropping the no-route guarantee over changing amqpclient to hand out a raw amqp091 connection, an extra module change and pull request. The README gives the definitions to import.

Each consumer passes RabbitMQ 4.3's x-consumer-timeout argument, at the worker's hold on a message plus a minute, so the broker doesn't take back a message a long handler still holds. It's a consumer argument rather than a queue argument because queue arguments can't change once a queue exists, and handler timeouts do.

A broker before 4.3 ignores the argument, which is why the README prescribes a `consumer-timeout` policy there instead. Without one, such a broker enforces its node-wide consumer timeout only on its channel tick, once a minute by default, and then closes the consumer's channel rather than cancelling the consumer: the held settlement fails with ErrLeaseLost and the message comes back as the next attempt, so the timeout can fire up to a tick late, but never early ([add-connector-integration-tests](../openspec/changes/archive/2026-12-09-add-connector-integration-tests/design.md)).

A quorum queue whose consumer's node crashes hands that consumer's unacknowledged messages back only after `consumer_disconnected_timeout`, a minute by default. Sends and handling move to another node at once, but a message checked out on the lost node is handled again only after that hold.

## Each connector tests its own contract

A connector's tests live in its own module and check it against the doc comments on queue's Connector, Receiver and Delivery, which are the checklist: what each half does when its context ends, what a settlement does after Close, and what a lost lease returns. There's no shared conformance suite in queue or queuetest: one would tie every connector's tests to an exported harness with capability flags for no-route detection, leases and retry granularity, make each new check a breaking change for upstream connectors, and have the core's test kit know this repo's connectors. A new connector is audited against the comments instead ([add-connector-integration-tests](../openspec/changes/archive/2026-12-09-add-connector-integration-tests/design.md)).

## Connectors upstream projects write

The interface is shaped so Service Bus, Storage Queue and SQS connectors, which stay in upstream projects, each fit:

- Service Bus: Retry schedules a copy carrying the attempt count and completes the original; Release abandons; DeadLetter is native; the lock is a Lease, renewed by the core; a MaxDeliveryCount below max_attempts fails OpenReceiver with ErrPolicyUnsupported; a deterministic WithID lets duplicate detection drop a re-send.
- Storage Queue: Retry and Release update the message's visibility; DeadLetter copies to a poison queue and deletes; the visibility timeout is a Lease; the message travels in the exported frame, since the queue has no properties.
- SQS: Retry and Release change the message's visibility; DeadLetter sends to the DLQ and deletes; a handler timeout beyond 12 hours, or a redrive maxReceiveCount below max_attempts, fails OpenReceiver; metadata beyond 10 attributes goes in the frame.
