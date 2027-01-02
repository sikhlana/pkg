# Queue

[queue/README.md](../queue/README.md) says how to send, handle, set the policy and write a backend; [amqp/amqpqueue/README.md](../amqp/amqpqueue/README.md) says how to configure and provision the RabbitMQ backend, and [testing/queuetest/README.md](../testing/queuetest/README.md) how to test code that sends or handles. This page says why the module is shaped the way it is. The full discussion, with every review fix, is in the [add-queue](../openspec/changes/archive/2026-12-08-add-queue/design.md) change. For fan-out to every replica of a service, rather than one consumer per message, see [broadcast](./broadcast.md).

## The core owns the policy; backends own mechanics

What a handler's error means, how many attempts a message gets, how long between them and what happens at the end are decided once, in the core, the same whatever carries the messages. Left to each backend, "transient" would mean something different on each: Storage Queue would let a visibility timeout lapse, Service Bus would abandon, and AMQP would nack with requeue, which redelivers at once, so a failing handler would spin. An app couldn't change a broker's backend without changing its failure behaviour.

The policy is the developer's, not the operator's: global defaults in `queue.Settings`, and a handler's own, field by field over them, in the `queue.Policy` it's provided with. A handler's timeout and attempts follow from what the handler does, the same in every environment, so the operator keeps only what follows from the infrastructure: which backend carries each broker's messages and how many attempts a process runs at once.

The brokers a backend has to fit agree on very little:

| | RabbitMQ | Service Bus | Storage Queue | SQS |
|---|---|---|---|---|
| Retry later | none native | schedule a copy, complete the original | UpdateMessage with a visibility | ChangeMessageVisibility |
| Attempt count | x-delivery-count, x-acquired-count | DeliveryCount | DequeueCount | ApproximateReceiveCount |
| Dead letter now | publish to a DLQ | DeadLetter, native | copy to a poison queue, delete | send to the DLQ, delete |
| Lock | none; consumer timeout | up to 5 min, renewable | up to 7 days, renewable | up to 12 h from receive |
| Metadata | headers | application properties | none | 10 attributes |

So a backend implements the verbs every broker can, fetch, acknowledge, retry after a delay, release, dead-letter and, where the broker locks a message, renew, and nothing else. Its settlements report ErrLeaseLost when the message is no longer its to settle, and its OpenReceiver refuses, with ErrPolicyUnsupported, a policy its broker can't honour, such as a handler timeout longer than SQS will hold a message, or more attempts than Service Bus' MaxDeliveryCount allows. A mismatch fails startup instead of turning into duplicates or early dead letters.

Messages travel as broker messages, not opaque frames as broadcast's do: queues cross service boundaries, and a dead letter readable in the broker's console, or a queue a consumer in another language reads, needs the broker's own properties. The exported frame is only for brokers with none (Storage Queue) or too few (SQS). Its `.proto` sits at a package-shaped path, for the reason [broadcast's](./broadcast.md#backends-carry-opaque-frames) does.

## Queues are declared, even ones only sent to

Code declares every queue it relies on: a handler declares its own, and `queue.DeclareQueue` declares one the app only sends to, handled by another service. `Send` refuses any other name with `ErrUndeclared` before it reaches the broker. Without that, a misspelt queue name loses messages silently on amqpqueue, which publishes without the mandatory flag, so the broker confirms a message for a queue that doesn't exist and drops it (see [below](#amqpqueue-provisioned-queues-tiered-retries-a-consumer-timeout)); only the memory backend can report `ErrNoRoute`. The check is one lookup per send in a set fixed at startup.

A `queues.<name>` entry sets a queue's concurrency, which only means something where the queue is handled, so an entry naming a queue with no handler in the app fails while the app is built, even one the app sends to. Both are per broker: a queue belongs to one, so a send on `main` to a queue declared only on `partner` is refused too. `ProvideHandler`'s handlers sit in a group per broker that only that broker's Worker reads, so a command that only sends never builds them. A handler provided straight into `HandlerGroup` counts as handled too, and is therefore built in every command, which was chosen over building every handler everywhere ([adopt-config-rules](../openspec/changes/archive/2026-12-21-adopt-config-rules/design.md)).

## Receiving is pull

The core's workers call Receive; the backend doesn't call the core. The core owns concurrency, so a queue's concurrency is the core's to apply, like its policy, and stopping is just not calling Receive again. A push client adapts with a channel, as amqpqueue does over go-rabbitmq's consumer. A backend fetches no more than its concurrency ahead, because a fetched message's lock or consumer timeout runs while it waits.

## The core renews the lease

Service Bus and Storage Queue lock a delivered message for a while; a handler that outlasts the lock loses its message to another consumer. Only the core knows when a handler finishes and only the core can cancel it, so the core renews a delivery's lease, at two-thirds of the time left, while the attempt runs, and cancels the attempt with ErrLeaseLost as its cause when a renewal reports the message gone or the lock lapses. Renewal carries on for SettleTimeout past the handler's timeout or the stop cut-off, so a handler winding down keeps its lock, then stops, so a stuck handler can't hold a message for ever. The interval comes from the broker's lock, not from config, so it can't drift from it.

## Stopping hands back what's unfinished

A deploy shouldn't use up a long job's attempts, or leave its message locked until a timeout lapses. When the app stops, the worker lets attempts finish until SettleTimeout before the stop deadline, then cancels the rest and releases each message, back to its queue at once and without counting the attempt. A handler's deliberate result during the wind-down, a dead letter or a permanent fault, still counts. The workers of a command that receives from several brokers drain together, on the same deadline, whichever fx reaches first. Stopped in turn, as fx runs its hooks, one whose broker is down, or whose handler ignores its context, would use up the stop, and the next one's attempts would be cut off with no time to hand their messages back, so every deploy during one broker's outage would cost the other's messages an attempt. Each broker still closes for sending only after its own worker has stopped, since a backend may settle through it. The margin matters because fx skips every later stop hook once the stop context has ended; the worker always gives up on its attempts half a second before it, whatever handlers do, so the send half closes and telemetry flushes. The broker's Producer, which stops after its worker, has the same duty to the hooks after it: during a broker outage a send can wait for as long as its context allows, so the Producer cuts off the sends in flight a second before the deadline, or halfway to it when the worker left less, and closes the send half on a context that ends before the app's.

A command's brokers close for sending side by side, for the same reason its workers drain together. Each refuses sends from its own place in the stop, once its worker and what asked for its sender have stopped, and then waits for its sends in flight and closes in the background, while fx goes on to the next hook. So a broker that's down, or a send blocked on one, takes no time from another's last sends, and three brokers down cost a stop what one does. What was hooked before the first broker, a telemetry flush say, still runs after every one has closed or been given up on: a hook just ahead of the first broker's waits for them all, and returns what failed to close, naming the broker.

Closing gets five seconds at most, for every broker's receiving halves together and then for their send halves together. A healthy broker answers within milliseconds, and one that hasn't answered in five seconds is down, so the rest of the stop is worth more to a telemetry flush than to a handshake that won't finish. The process ending closes the connection anyway.

## amqpqueue: provisioned queues, tiered retries, a consumer timeout

RabbitMQ has no "retry later". A per-message TTL on one delay queue doesn't work either: RabbitMQ only expires a message at a queue's head, so a short delay would wait behind a long one. amqpqueue republishes a retried message to one retry queue per delay tier, whose message lifetime returns it to its queue, rounding the delay up to the shortest tier at or above it. The tiers are the developer's `Settings.RetryTiers` (powers of two from 1s to 512s by default), each a retry queue the operator provisions, which bounds the number of retry queues whatever delays handlers ask for; a delay beyond the longest tier waits on it, logged once per queue.

amqpqueue declares nothing, and a send to a queue that doesn't exist is confirmed and dropped. go-rabbitmq hands out no channel: it declares a queue only as it starts consuming it, so it can't declare a dead-letter or retry queue, which must have no consumer; and its return handler runs on its own goroutine, so a send can see its confirm before the broker's return for the same message is handled. So operators provision the queues, and the no-route guarantee is dropped: the alternative was changing amqpclient to hand out a raw amqp091 connection. The README gives the definitions to import.

Each consumer passes RabbitMQ 4.3's x-consumer-timeout argument, at twice the worker's hold on a message plus a minute, so the broker doesn't take back a message a long handler still holds. Twice, because the broker counts from when it sends the message. After a dropped connection the resumed consumer fetches at once, while the workers still run handlers whose messages the drop took back, so a message can wait a whole hold before its own handler starts. It's a consumer argument rather than a queue argument because queue arguments can't change once a queue exists, and handler timeouts do.

A broker before 4.3 ignores the argument, which is why the README prescribes a `consumer-timeout` policy there instead. Without one, such a broker enforces its node-wide consumer timeout only on its channel tick, once a minute by default, and then closes the consumer's channel rather than cancelling the consumer: the held settlement fails with ErrLeaseLost and the message comes back as the next attempt, so the timeout can fire up to a tick late, but never early ([add-backend-integration-tests](../openspec/changes/archive/2026-12-09-add-backend-integration-tests/design.md)).

A broker under a memory or disk alarm stops reading the connections that publish, and a write to one then blocks, whatever the send's context says: amqp091 can't interrupt it, and closing the connection waits for it. So a write runs on its own goroutine, which a send leaves behind when its context ends, and both halves' `Close` stop waiting the same way. Sends take turns to write, so a stalled connection costs one goroutine and one message body, however many sends time out behind it. amqpclient's write deadline ends the blocked write itself.

Sends and republishes share one channel, and RabbitMQ answers a message it refuses, one over its size limit say, by closing the channel. Every other publish on it then fails too, and nothing tells which one was at fault. So each is tried again on a channel of its own, where an exception can only be its own: the refused message fails, and the rest go through. They take turns, so a refusal with hundreds of sends in flight opens one extra channel at a time, and they don't wait for the shared channel, which go-rabbitmq reopens only after its reconnect interval.

A quorum queue whose consumer's node crashes hands that consumer's unacknowledged messages back only after `consumer_disconnected_timeout`, a minute by default. Sends and handling move to another node at once, but a message checked out on the lost node is handled again only after that hold.

## Each backend tests its own contract

A backend's tests live in its own module and check it against the doc comments on queue's Backend, Receiver and Delivery, which are the checklist: what each half does when its context ends, what a settlement does after Close, and what a lost lease returns. There's no shared conformance suite in queue or queuetest: one would tie every backend's tests to an exported harness with capability flags for no-route detection, leases and retry granularity, make each new check a breaking change for upstream backends, and have the core's test kit know this repo's backends. A new backend is audited against the comments instead ([add-backend-integration-tests](../openspec/changes/archive/2026-12-09-add-backend-integration-tests/design.md)).

## Backends upstream projects write

The interface is shaped so Service Bus, Storage Queue and SQS backends, which stay in upstream projects, each fit:

- Service Bus: Retry schedules a copy carrying the attempt count and completes the original; Release abandons; DeadLetter is native; the lock is a Lease, renewed by the core; a MaxDeliveryCount below the policy's MaxAttempts fails OpenReceiver with ErrPolicyUnsupported; a deterministic WithID lets duplicate detection drop a re-send.
- Storage Queue: Retry and Release update the message's visibility; DeadLetter copies to a poison queue and deletes; the visibility timeout is a Lease; the message travels in the exported frame, since the queue has no properties.
- SQS: Retry and Release change the message's visibility; DeadLetter sends to the DLQ and deletes; a handler timeout beyond 12 hours, or a redrive maxReceiveCount below the policy's MaxAttempts, fails OpenReceiver; metadata beyond 10 attributes goes in the frame.
