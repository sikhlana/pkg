# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: The connector declares nothing`
- TO: `### Requirement: The backend declares nothing`

- FROM: `### Requirement: The connector validates its section when it opens`
- TO: `### Requirement: The backend validates its section when it opens`

## MODIFIED Requirements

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

The backend SHALL take its retry tiers, a list of delays, from its config, defaulting to the powers of two from 1s to 512s. A retry delay, whether the policy's backoff or one a handler asks for, beyond the longest tier SHALL use the longest tier, logged once per queue.

#### Scenario: The default tiers
- **WHEN** `retry_tiers` is unset and a message is retried after the default 5m `retry_max_delay`
- **THEN** it waits on the 512s tier

#### Scenario: A backoff beyond the tiers
- **WHEN** the tiers are 1s and 2s and the policy's backoff for a retry is 4s
- **THEN** the message waits on the 2s tier, and the queue logs the capped delay once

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
- **WHEN** `mode` is `local` and the `amqp` section is empty
- **THEN** startup succeeds and no connection is made
