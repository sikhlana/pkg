# Spec Delta

## Purpose

Carries queue messages over RabbitMQ, keeping retry delays and dead letters on the broker, so a service's queue survives restarts and its failures stay inspectable.

## ADDED Requirements

### Requirement: A send is confirmed by the broker

A send SHALL return only after RabbitMQ confirms it, and SHALL fail with an error matching the queue module's no-route error when no queue takes it. A sent message SHALL be persistent and carry its ID, content type and metadata as RabbitMQ properties and headers, readable by any consumer.

#### Scenario: A confirmed send
- **WHEN** a process sends to `orders`, which exists
- **THEN** the send returns after the broker's confirm, and the message on `orders` carries the ID, content type and metadata

#### Scenario: A missing queue
- **WHEN** a process sends to `invoices`, which doesn't exist
- **THEN** the send fails with the no-route error

### Requirement: The connector declares its topology unless told not to

Opening a queue's receiving SHALL declare the queue as durable and replicated, and its dead-letter queue `<queue>.dlq`, which also takes messages the broker's own delivery limit gives up on, without losing them on the way. With `skip_declare` set, it SHALL declare neither. Retry queues SHALL be declared as they're first needed in both cases. Sending SHALL declare nothing. Queue names that would collide with a generated name SHALL be refused.

#### Scenario: A first start
- **WHEN** a process with a handler on `orders` starts against a broker with no `orders` queue
- **THEN** `orders` and `orders.dlq` exist after startup

#### Scenario: Operator-provisioned topology
- **WHEN** `skip_declare` is set
- **THEN** opening declares neither the queue nor its dead-letter queue

#### Scenario: A colliding name
- **WHEN** a handler is registered on `orders.dlq`
- **THEN** opening its receiving fails with the invalid-queue error

### Requirement: Retries wait on the broker

A retry SHALL keep the message on RabbitMQ until its delay has passed, rounded up to the next power of two in seconds, then return it to its queue with its attempt count, without holding a consumer, blocking messages with shorter delays, or losing the message on the way back.

#### Scenario: A delayed retry
- **WHEN** a handler's attempt fails and the policy's delay is 3s
- **THEN** the message returns to its queue after at least 4s, with its attempt number increased

#### Scenario: Different delays
- **WHEN** one message is retried after 60s and then another after 1s
- **THEN** the second returns after about 1s, without waiting for the first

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

A delivery's attempt number SHALL count the connector's own retries and the broker's redeliveries after a lost connection, each once, and SHALL NOT count a message handed back on stop.

#### Scenario: A redelivery after a dropped connection
- **WHEN** a message on its second attempt is redelivered because the consumer's connection dropped
- **THEN** the redelivered copy reports attempt 3

#### Scenario: A redelivery, then a retry
- **WHEN** a message redelivered after a dropped connection on its first attempt reports attempt 2, fails, and is retried
- **THEN** the retried copy reports attempt 3

#### Scenario: Handed back on stop
- **WHEN** a message on its second attempt is handed back because the worker stopped
- **THEN** its next delivery reports attempt 2

### Requirement: The connector validates its section when it opens

The connector SHALL validate its config section only when one of its halves opens, reporting every problem at once, each under `amqp.`.

#### Scenario: An invalid selected section
- **WHEN** `mode` is `amqp` and the section has no `client.addrs`
- **THEN** startup fails reporting `amqp.client.addrs`

#### Scenario: Not selected
- **WHEN** `mode` is `local` and the `amqp` section is empty
- **THEN** startup succeeds and no connection is made
