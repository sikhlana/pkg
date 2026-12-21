# amqpqueue Specification

## Purpose

Carries queue messages over RabbitMQ, on queues the operator provisions, keeping retry delays and dead letters on the broker, so a service's queue survives restarts and its failures stay inspectable.

## Requirements

### Requirement: A send is confirmed by the broker

A send SHALL return only after RabbitMQ confirms it. A sent message SHALL be persistent and carry its ID, content type and metadata as RabbitMQ properties and headers, readable by any consumer. A send to a queue that doesn't exist SHALL NOT be detected: the broker confirms and drops it, and the backend's documentation SHALL say so.

#### Scenario: A confirmed send
- **WHEN** a process sends to `orders`, which exists
- **THEN** the send returns after the broker's confirm, and the message on `orders` carries the ID, content type and metadata

### Requirement: The backend declares nothing

Neither half SHALL declare a queue: the operator provisions each queue, its dead-letter queue `<queue>.dlq` and one retry queue per retry tier, with the arguments the backend's documentation lists. Opening a queue's receiving SHALL fail startup, naming the queue, when the queue doesn't exist.

#### Scenario: A provisioned queue
- **WHEN** a process with a handler on `orders` starts against a broker where `orders`, `orders.dlq` and every `orders.retry.<seconds>` exist
- **THEN** startup succeeds and the broker's queues and their arguments are unchanged

#### Scenario: A missing queue
- **WHEN** a process with a handler on `orders` starts against a broker with no `orders` queue
- **THEN** startup fails naming `orders`, and no queue is created

### Requirement: Retry delays come from the configured tiers

The backend SHALL take its retry tiers, a list of delays, from the module's developer settings, not operator config, defaulting to the powers of two from 1s to 512s. A retry delay, whether the policy's backoff or one a handler asks for, beyond the longest tier SHALL use the longest tier, logged once per queue.

#### Scenario: The default tiers
- **WHEN** the developer's settings give no retry tiers and a message is retried after the queue policy's default 5m maximum retry delay
- **THEN** it waits on the 512s tier

#### Scenario: A backoff beyond the tiers
- **WHEN** the tiers are 1s and 2s and the policy's backoff for a retry is 4s
- **THEN** the message waits on the 2s tier, and the queue logs the capped delay once

### Requirement: Retries wait on the broker

A retry SHALL keep the message on RabbitMQ until its delay has passed, rounded up to the shortest tier at or above it, then return it to its queue with its attempt count, without holding a consumer, blocking messages with shorter delays, or losing the message on the way back.

#### Scenario: A delayed retry
- **WHEN** a handler's attempt fails and the policy's delay is 3s
- **THEN** the message returns to its queue after at least 4s, with its attempt number increased

#### Scenario: Different delays
- **WHEN** one message is retried after 60s and then another after 1s
- **THEN** the second returns after about 1s, without waiting for the first

#### Scenario: A requested delay beyond the tiers
- **WHEN** the tiers are 1s and 2s and a handler asks for a retry after 10s
- **THEN** the message returns after at least 2s, and the queue logs the capped delay once

### Requirement: Dead letters land in the queue's DLQ

A dead-lettered message SHALL be moved to `<queue>.dlq` with its body, properties and a header holding the reason, and removed from its queue.

#### Scenario: A dead letter
- **WHEN** a handler's attempt at a message on `orders` is dead-lettered
- **THEN** the message is on `orders.dlq` with the reason header, and no longer on `orders`

### Requirement: Long handlers keep their message

Receiving SHALL ask RabbitMQ not to take back a message for longer than its handler's timeout, through a per-consumer acknowledgement timeout, and SHALL fetch no more messages ahead than the queue's concurrency.

#### Scenario: A handler longer than the broker default
- **WHEN** a handler with a 2h timeout runs for 45 minutes on a broker whose default acknowledgement timeout is 30 minutes
- **THEN** the message isn't redelivered, and the handler's acknowledgement succeeds

### Requirement: Attempts count across retries and redeliveries

A delivery's attempt number SHALL count the backend's own retries and the broker's redeliveries after a lost connection, each once, and SHALL NOT count a message handed back on stop.

#### Scenario: A redelivery after a dropped connection
- **WHEN** a message on its second attempt is redelivered because the consumer's connection dropped
- **THEN** the redelivered copy reports attempt 3

#### Scenario: A redelivery, then a retry
- **WHEN** a message redelivered after a dropped connection on its first attempt reports attempt 2, fails, and is retried
- **THEN** the retried copy reports attempt 3

#### Scenario: Handed back on stop
- **WHEN** a message on its second attempt is handed back because the worker stopped
- **THEN** its next delivery reports attempt 2

### Requirement: The backend validates its section when it opens

The backend SHALL validate its config section only when one of its halves opens, reporting every problem at once, each under `amqp.`.

#### Scenario: An invalid selected section
- **WHEN** `mode` is `amqp` and the section has no `client.addrs`
- **THEN** startup fails reporting `amqp.client.addrs`

#### Scenario: Not selected
- **WHEN** the app also lists queue's local backend, `mode` is `local` and the `amqp` section is empty
- **THEN** startup succeeds and no connection is made

### Requirement: A delivery settled after its receiver closed fails as lease-lost

Settling a delivery after its queue's receiving has closed SHALL fail with an error matching the queue module's lease-lost error, SHALL publish no copy of the message, and the message SHALL be delivered again to the queue's next receiver, counted as the broker's redelivery after a lost connection.

#### Scenario: A handler settles after the worker gave up on it
- **WHEN** a receiver holding an unsettled delivery closes and the delivery is then acknowledged, retried, released or dead-lettered
- **THEN** the settlement fails with the lease-lost error, the dead-letter queue stays empty, and the next receiver on the queue receives the message as its next attempt

### Requirement: Each half connects at amqpclient's default developer settings

Each half SHALL build its RabbitMQ connection from the `amqp.client` section, which holds only amqpclient's operator config, at amqpclient's default developer settings, so its connect timeout, heartbeat and reconnect interval are amqpclient's defaults.

#### Scenario: A half opens
- **WHEN** the backend's send half opens
- **THEN** its connection uses amqpclient's default connect timeout, heartbeat and reconnect interval
