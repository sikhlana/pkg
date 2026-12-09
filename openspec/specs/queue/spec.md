# queue Specification

## Purpose

Sends messages to named queues and has each handled at least once by one consumer, with a retry, timeout, lease and dead-letter policy that stays the same whichever connector the operator selects, so services can hand work to each other durably.

## Requirements

### Requirement: A sent message reaches the queue's handler

A message sent to a named queue SHALL be handed, decoded into the handler's type, to the handler registered for that queue in a process whose worker is running. A send SHALL return only once the selected connector reports the broker has the message.

#### Scenario: Two services
- **WHEN** service A sends an order to `orders`, and service B runs a worker with a handler on `orders`
- **THEN** B's handler is called with the order

#### Scenario: A send the broker didn't take
- **WHEN** the connector fails to hand a message to its broker
- **THEN** the send returns an error and the message isn't handled

### Requirement: A send to a queue the broker doesn't know fails where the connector can tell

A send to a queue the broker has no destination for SHALL fail with an error matching the module's no-route error when the selected connector can tell, as the local connector can, rather than being silently discarded. A connector that can't tell SHALL say so in its documentation.

#### Scenario: An unknown queue in local mode
- **WHEN** a process in `local` mode sends to `invoices`, and its worker isn't receiving `invoices`
- **THEN** the send fails with the no-route error

### Requirement: Delivery is at least once, in no guaranteed order

A message SHALL be handled at least once and MAY be handled more than once, after a retry, a lost lease or a crash. Messages on one queue SHALL carry no ordering guarantee. Every attempt at one message SHALL see the same message ID, which a sender MAY set to make it deterministic.

#### Scenario: A redelivery
- **WHEN** a handler's attempt at a message fails transiently and the message is handled again
- **THEN** both attempts see the same message ID, and the second sees attempt number 2

#### Scenario: A deterministic ID
- **WHEN** a sender sets the ID `order-42` on a send
- **THEN** the handler sees the ID `order-42`

### Requirement: One handler per queue

A process SHALL allow at most one handler per queue, and SHALL fail startup when a second is registered for a queue already taken. A queue name SHALL be non-empty and limited to lowercase letters, digits, `-` and `_`, the names a per-queue config entry can reach; any other SHALL fail startup or the send.

#### Scenario: Two handlers on one queue
- **WHEN** two modules each register a handler on `orders`
- **THEN** startup fails naming the queue

#### Scenario: An invalid queue name
- **WHEN** a process sends to `orders/eu`
- **THEN** the send fails with the invalid-queue error

#### Scenario: An uppercase queue name
- **WHEN** a module registers a handler on `OrderEvents`
- **THEN** startup fails with the invalid-queue error

### Requirement: An attempt's result decides how the message is settled

Each attempt SHALL end in exactly one settlement: a lost lease settles nothing, whatever the handler returned; success acknowledges; a requested drop acknowledges, logged and counted; a requested dead letter, an undecodable body or a failure classified with a known category that isn't transient dead-letters; any other failure, a panic or a timeout retries.

#### Scenario: Success
- **WHEN** a handler returns nil
- **THEN** the message is acknowledged and not handled again

#### Scenario: A permanent fault
- **WHEN** a handler returns an error whose fault category is constraint
- **THEN** the message is dead-lettered on that attempt, without retrying

#### Scenario: An unclassified error
- **WHEN** a handler returns an error carrying no fault category, on attempt 1 of 5
- **THEN** the message is retried

#### Scenario: An explicitly unknown category
- **WHEN** a handler returns an error whose fault category is unknown, on attempt 1 of 5
- **THEN** the message is retried

#### Scenario: A requested dead letter
- **WHEN** a handler returns an error wrapping the dead-letter sentinel, on attempt 1 of 5
- **THEN** the message is dead-lettered on that attempt

#### Scenario: Success after the lease was lost
- **WHEN** an attempt's lease is lost and its handler then returns nil
- **THEN** no settlement is attempted

#### Scenario: A requested drop
- **WHEN** a handler returns an error wrapping the drop sentinel
- **THEN** the message is acknowledged, and the drop is logged and counted

#### Scenario: An undecodable body
- **WHEN** a message's body can't be decoded into the handler's type
- **THEN** the handler isn't called and the message is dead-lettered

### Requirement: A panicking handler is retried

A handler that panics SHALL have the panic recovered, logged with its stack, and treated as a transient failure of that attempt. The worker SHALL keep running.

#### Scenario: A panic
- **WHEN** a handler panics on attempt 1 of 5
- **THEN** the message is retried, the panic is logged with its stack, and the worker keeps handling other messages

### Requirement: Retries back off exponentially until the attempts run out

A retry SHALL wait `retry_delay` doubled for each earlier attempt, capped at `retry_max_delay`, unless the handler asked for a specific delay. A failure on attempt `max_attempts` SHALL dead-letter the message, or acknowledge it when `on_exhausted` is `drop`, logged and counted as exhausted.

#### Scenario: The backoff
- **WHEN** `retry_delay` is 1s and `retry_max_delay` is 5s, and attempts 1 to 4 fail transiently
- **THEN** the message waits at least 1s, 2s, 4s and 5s before attempts 2 to 5

#### Scenario: A handler asks for a delay
- **WHEN** a handler returns a retry request for 30s
- **THEN** the message isn't handled again for at least 30s, and the attempt counts toward `max_attempts`

#### Scenario: Attempts run out
- **WHEN** `max_attempts` is 3 and attempt 3 fails transiently
- **THEN** the message is dead-lettered and counted as exhausted

#### Scenario: Dropping when exhausted
- **WHEN** `on_exhausted` is `drop` and the last attempt fails transiently
- **THEN** the message is acknowledged, logged and counted as exhausted

### Requirement: Each handler runs under its own timeout

An attempt SHALL be cancelled when it outlasts its handler's timeout, through its context, and SHALL count as a transient failure. The timeout SHALL resolve from the queue's operator override, then the developer's timeout on the handler, then the global `handler_timeout`, then 30s.

#### Scenario: The developer's timeout
- **WHEN** a handler is registered with a 4h timeout and no operator key sets one
- **THEN** its attempts run for up to 4h before being cancelled

#### Scenario: The operator's override
- **WHEN** the handler is registered with a 4h timeout and `queues.renders.handler_timeout` is 6h
- **THEN** its attempts run for up to 6h

#### Scenario: A timeout
- **WHEN** an attempt outlasts its timeout
- **THEN** its context is cancelled with the timeout as the cause, and the message is retried

### Requirement: A connector that can't carry out the policy fails startup

Opening a queue's receiving SHALL fail startup when the selected connector reports its broker can't hold a message for the handler's resolved timeout, or would dead-letter a message natively before its resolved `max_attempts`.

#### Scenario: A timeout beyond the broker's limit
- **WHEN** a connector whose broker holds messages for at most 12h opens a queue whose handler timeout is 13h
- **THEN** startup fails with the policy-unsupported error, naming the queue

#### Scenario: Attempts beyond the broker's limit
- **WHEN** a connector whose broker dead-letters after 10 deliveries opens a queue whose `max_attempts` is 20
- **THEN** startup fails with the policy-unsupported error, naming the queue

### Requirement: The broker's lock is renewed while a handler runs

For a connector whose broker locks a delivered message, the worker SHALL renew the lock before it lapses while the attempt runs, and for a short grace after its timeout or the stop cut-off, then stop. When the lock is lost, or lapses under a handler still running, the worker SHALL cancel the attempt with the lost lease as its cause, log and count it once, and leave the message unsettled.

#### Scenario: A long handler
- **WHEN** a connector's lock lasts 60s and a handler runs for 5 minutes
- **THEN** the lock is renewed throughout and the message isn't delivered to another consumer

#### Scenario: A lost lock
- **WHEN** a renewal reports the message is now another consumer's
- **THEN** the attempt's context is cancelled with the lost lease as the cause, and no settlement is attempted

#### Scenario: A handler stuck past its timeout
- **WHEN** a handler keeps running long after its timeout, ignoring its context
- **THEN** renewal stops shortly after the timeout, the lock lapses, and the message is left unsettled for the broker to redeliver

### Requirement: Concurrency and policy are set per queue

Each queue SHALL run up to its resolved `concurrency` attempts at once, 1 by default. Every policy key SHALL resolve from the queue's entry under `queues`, then the global key, then its default. A `queues` entry naming no handler SHALL fail starting the worker.

#### Scenario: A per-queue override
- **WHEN** the global `max_attempts` is 5 and `queues.orders.max_attempts` is 10
- **THEN** `orders` messages are tried up to 10 times and other queues' up to 5

#### Scenario: Concurrency
- **WHEN** `queues.orders.concurrency` is 4 and many messages wait on `orders`
- **THEN** at most 4 of its attempts run at once

#### Scenario: A typo
- **WHEN** `queues` has an entry `oders` and no handler is registered on `oders`
- **THEN** starting the worker fails naming `oders`

### Requirement: Stopping drains and hands back what's unfinished

When the worker stops, it SHALL stop taking messages, let attempts in flight finish until shortly before the stop deadline, leaving the rest of the app's stop time to run, then cancel the rest and hand each back to its queue at once, without counting the cut-off attempt, so another consumer can take it and deploys can't use up a message's attempts.

#### Scenario: A quick handler during a stop
- **WHEN** the app stops while a handler that finishes in 1s is running, with a 10s stop deadline
- **THEN** the handler finishes, the message is acknowledged, and no new message is taken

#### Scenario: A handler outlasting the stop
- **WHEN** the app stops while a 1h handler is running
- **THEN** shortly before the stop deadline its context is cancelled, the message is handed back and next delivered with the same attempt number, and the app's later stop steps still run

### Requirement: Receiving needs the runner

A process that doesn't run the worker SHALL still send, but SHALL open no queue's receiving and call no handler.

#### Scenario: A send-only command
- **WHEN** an app on a broker connector, such as amqp, lists the module and registers handlers, but not the runner
- **THEN** it can send, and no receiving is opened

### Requirement: Connectors are selected by name

The operator's `mode` SHALL select one registered connector by its unique name, and only that connector SHALL open anything or validate its own config section. An empty mode, an unknown mode, two connectors under one name, or an invalid name SHALL fail startup.

#### Scenario: An unknown mode
- **WHEN** `mode` is `kafka` and no connector is registered under that name
- **THEN** startup fails naming the mode and the registered names

#### Scenario: A staged section
- **WHEN** `mode` is `local` and the app's config also holds an invalid section for another connector
- **THEN** startup succeeds, and the other connector opens nothing

### Requirement: JSON and protobuf payloads decode without extra wiring

A handler SHALL receive its typed value from a body encoded as protobuf binary, protobuf JSON or plain JSON, chosen by the message's content type and the handler's type, without any codec registration. A proto message SHALL be sent as protobuf binary and any other value as JSON. Further codecs MAY be added.

#### Scenario: JSON into a proto message
- **WHEN** a producer outside this module sends a JSON body with content type `application/json` to a queue whose handler takes a proto message
- **THEN** the handler receives the message decoded from protobuf JSON

#### Scenario: JSON into a struct
- **WHEN** a JSON body arrives for a handler that takes a plain struct
- **THEN** the handler receives the struct

#### Scenario: A body with trailing data
- **WHEN** an `application/json` body holds a second value after the first, decoded by the standard JSON or protojson codec
- **THEN** the handler isn't called and the message is dead-lettered

#### Scenario: A streaming third-party JSON codec
- **WHEN** the app adds a codec for `application/vnd.acme+json` that decodes one value from a stream, and a body of that type holds a second value after the first
- **THEN** the handler receives the first value

### Requirement: A built-in local mode delivers within the process

The `local` mode SHALL queue a message in memory for the process's own handler of that queue, applying the same policy, and SHALL fail with the no-route error a send to a queue the process's worker isn't receiving, so a process sends to its own queues only while its worker receives them. Its messages SHALL NOT survive a restart.

#### Scenario: A single process
- **WHEN** a process in `local` mode with a running worker and a handler on `orders` sends to `orders`
- **THEN** its handler is called with the message

#### Scenario: A queue the process doesn't handle
- **WHEN** a process in `local` mode sends to `invoices`, which it has no handler for
- **THEN** the send fails with the no-route error

### Requirement: A worker check reports serving

The worker SHALL expose a check that fails until every queue with a handler is being received, and passes while they are.

#### Scenario: Before the runner serves
- **WHEN** an app adds the worker's check to readiness and the runner hasn't started serving
- **THEN** the check fails

#### Scenario: While serving
- **WHEN** the runner is receiving every queue with a handler
- **THEN** the check passes

### Requirement: Sends and attempts are traced and measured

With tracing and metrics providers given, each send SHALL record a producer span whose context travels with the message, and each attempt a consumer span parented on it, with the attempt number and settlement; sends, attempts, retries, dead letters, drops and lost leases SHALL be counted. Without providers, nothing SHALL be recorded and no global provider read.

#### Scenario: A traced message
- **WHEN** service A sends a message within a span and service B handles it
- **THEN** B's consumer span is in A's trace, parented on A's producer span

### Requirement: Codecs must be able to read what they write

Building the queue codec chain SHALL fail startup when a codec writes a media type that no codec in the chain claims, since no consumer could decode its messages. The failure SHALL name the codec's own type, not a wrapper the app placed it in to set its order.

#### Scenario: A codec writing an unclaimed type
- **WHEN** the app adds a codec that claims `application/vnd.acme+json` but writes `application/json-seq`
- **THEN** startup fails naming the codec and the media type

#### Scenario: An ordered codec writing an unclaimed type
- **WHEN** an app adds, at order 5, a codec of type `acme.CSV` that writes `text/csv`, which no codec claims
- **THEN** startup fails naming `acme.CSV`
