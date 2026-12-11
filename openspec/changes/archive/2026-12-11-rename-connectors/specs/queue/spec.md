# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: A send to a queue the broker doesn't know fails where the connector can tell`
- TO: `### Requirement: A send to a queue the broker doesn't know fails where the backend can tell`

- FROM: `### Requirement: A connector that can't carry out the policy fails startup`
- TO: `### Requirement: A backend that can't carry out the policy fails startup`

- FROM: `### Requirement: Connectors are selected by name`
- TO: `### Requirement: Backends are selected by name`

## MODIFIED Requirements

### Requirement: A sent message reaches the queue's handler

A message sent to a named queue SHALL be handed, decoded into the handler's type, to the handler registered for that queue in a process whose worker is running. A send SHALL return only once the selected backend reports the broker has the message.

#### Scenario: Two services
- **WHEN** service A sends an order to `orders`, and service B runs a worker with a handler on `orders`
- **THEN** B's handler is called with the order

#### Scenario: A send the broker didn't take
- **WHEN** the backend fails to hand a message to its broker
- **THEN** the send returns an error and the message isn't handled

### Requirement: A send to a queue the broker doesn't know fails where the backend can tell

A send to a queue the broker has no destination for SHALL fail with an error matching the module's no-route error when the selected backend can tell, as the local backend can, rather than being silently discarded. A backend that can't tell SHALL say so in its documentation.

#### Scenario: An unknown queue in local mode
- **WHEN** a process in `local` mode sends to `invoices`, and its worker isn't receiving `invoices`
- **THEN** the send fails with the no-route error

### Requirement: A backend that can't carry out the policy fails startup

Opening a queue's receiving SHALL fail startup when the selected backend reports its broker can't hold a message for the handler's resolved timeout, or would dead-letter a message natively before its resolved `max_attempts`.

#### Scenario: A timeout beyond the broker's limit
- **WHEN** a backend whose broker holds messages for at most 12h opens a queue whose handler timeout is 13h
- **THEN** startup fails with the policy-unsupported error, naming the queue

#### Scenario: Attempts beyond the broker's limit
- **WHEN** a backend whose broker dead-letters after 10 deliveries opens a queue whose `max_attempts` is 20
- **THEN** startup fails with the policy-unsupported error, naming the queue

### Requirement: The broker's lock is renewed while a handler runs

For a backend whose broker locks a delivered message, the worker SHALL renew the lock before it lapses while the attempt runs, and for a short grace after its timeout or the stop cut-off, then stop. When the lock is lost, or lapses under a handler still running, the worker SHALL cancel the attempt with the lost lease as its cause, log and count it once, and leave the message unsettled.

#### Scenario: A long handler
- **WHEN** a backend's lock lasts 60s and a handler runs for 5 minutes
- **THEN** the lock is renewed throughout and the message isn't delivered to another consumer

#### Scenario: A lost lock
- **WHEN** a renewal reports the message is now another consumer's
- **THEN** the attempt's context is cancelled with the lost lease as the cause, and no settlement is attempted

#### Scenario: A handler stuck past its timeout
- **WHEN** a handler keeps running long after its timeout, ignoring its context
- **THEN** renewal stops shortly after the timeout, the lock lapses, and the message is left unsettled for the broker to redeliver

### Requirement: Receiving needs the runner

A process that doesn't run the worker SHALL still send, but SHALL open no queue's receiving and call no handler.

#### Scenario: A send-only command
- **WHEN** an app on a broker backend, such as amqp, lists the module and registers handlers, but not the runner
- **THEN** it can send, and no receiving is opened

### Requirement: Backends are selected by name

The operator's `mode` SHALL select one registered backend by its unique name, and only that backend SHALL open anything or validate its own config section. An empty mode, an unknown mode, two backends under one name, or an invalid name SHALL fail startup.

#### Scenario: An unknown mode
- **WHEN** `mode` is `kafka` and no backend is registered under that name
- **THEN** startup fails naming the mode and the registered names

#### Scenario: A staged section
- **WHEN** `mode` is `local` and the app's config also holds an invalid section for another backend
- **THEN** startup succeeds, and the other backend opens nothing
