# Spec Delta

## ADDED Requirements

### Requirement: Sends go only to declared queues

A send SHALL reach the backend only for a queue the app declares, by registering its handler or by declaring it for sending. A send to any other valid queue name SHALL fail with `ErrUndeclared`, naming the queue, without reaching the backend. A name declared for sending SHALL follow the queue-name rule, and an invalid one SHALL fail startup with the invalid-queue error.

#### Scenario: A queue nobody declared
- **WHEN** an app with a handler on `orders` and no queue declared for sending sends to `invoices`
- **THEN** the send fails with `ErrUndeclared` naming `invoices`, and the backend isn't called

#### Scenario: A queue declared for sending
- **WHEN** an app declares `invoices` for sending, has no handler on it, and sends to `invoices`
- **THEN** the send reaches the backend

#### Scenario: A queue with a handler
- **WHEN** an app registers a handler on `orders` and sends to `orders`
- **THEN** the send reaches the backend

#### Scenario: An invalid name declared for sending
- **WHEN** a module declares `Invoices` for sending
- **THEN** startup fails with the invalid-queue error

### Requirement: Each handler runs under its policy's timeout

An attempt SHALL be cancelled when it outlasts its handler's timeout, through its context, and SHALL count as a transient failure. The timeout SHALL be developer wiring, never operator config: it SHALL resolve from the policy given with the handler, then the handler timeout in the module's developer settings, then 30s.

#### Scenario: The handler's own timeout
- **WHEN** the module's settings give a 2m handler timeout and a handler is registered with a policy whose timeout is 4h
- **THEN** its attempts run for up to 4h before being cancelled

#### Scenario: The global timeout
- **WHEN** the module's settings give a 2m handler timeout and a handler is registered with no timeout of its own
- **THEN** its attempts run for up to 2m before being cancelled

#### Scenario: No timeout set
- **WHEN** neither the handler's policy nor the module's settings give a handler timeout
- **THEN** its attempts run for up to 30s before being cancelled

#### Scenario: A timeout
- **WHEN** an attempt outlasts its timeout
- **THEN** its context is cancelled with the timeout as the cause, and the message is retried

## REMOVED Requirements

### Requirement: Each handler runs under its own timeout

**Reason**: The handler timeout is developer wiring now, with no operator override per queue or globally; the requirement "Each handler runs under its policy's timeout" states the new resolution.

**Migration**: Drop `handler_timeout` and every `queues.<name>.handler_timeout` from the queue config; set the global timeout in queue's developer settings and a handler's own in the policy given with it, in place of its timeout option.

## MODIFIED Requirements

### Requirement: A sent message reaches the queue's handler

A message sent to a named queue SHALL be handed, decoded into the handler's type, to the handler registered for that queue in a process whose worker is running. A send SHALL return only once the selected backend reports the broker has the message.

#### Scenario: Two services
- **WHEN** service A, which declares `orders` for sending, sends an order to `orders`, and service B runs a worker with a handler on `orders`
- **THEN** B's handler is called with the order

#### Scenario: A send the broker didn't take
- **WHEN** the backend fails to hand a message to its broker
- **THEN** the send returns an error and the message isn't handled

### Requirement: A send to a queue the broker doesn't know fails where the backend can tell

A send to a declared queue the broker has no destination for SHALL fail with an error matching the module's no-route error when the selected backend can tell, as the local backend can, rather than being silently discarded. A backend that can't tell SHALL say so in its documentation.

#### Scenario: An unknown queue in local mode
- **WHEN** a process in `local` mode declares `invoices` for sending and sends to it, and its worker isn't receiving `invoices`
- **THEN** the send fails with the no-route error

### Requirement: Retries back off exponentially until the attempts run out

A retry SHALL wait the policy's retry delay, 1s by default, doubled for each earlier attempt, capped at the policy's maximum retry delay, 5m by default, unless the handler asked for a specific delay. A failure on the policy's last attempt, the fifth by default, SHALL dead-letter the message, or acknowledge it when the policy drops exhausted messages, logged and counted as exhausted.

#### Scenario: The backoff
- **WHEN** the policy's retry delay is 1s and its maximum retry delay is 5s, and attempts 1 to 4 fail transiently
- **THEN** the message waits at least 1s, 2s, 4s and 5s before attempts 2 to 5

#### Scenario: A handler asks for a delay
- **WHEN** a handler returns a retry request for 30s
- **THEN** the message isn't handled again for at least 30s, and the attempt counts toward the policy's maximum attempts

#### Scenario: Attempts run out
- **WHEN** the policy's maximum attempts are 3 and attempt 3 fails transiently
- **THEN** the message is dead-lettered and counted as exhausted

#### Scenario: Dropping when exhausted
- **WHEN** the policy drops exhausted messages and the last attempt fails transiently
- **THEN** the message is acknowledged, logged and counted as exhausted

### Requirement: A backend that can't carry out the policy fails startup

Opening a queue's receiving SHALL fail startup when the selected backend reports its broker can't hold a message for the handler's resolved timeout, or would dead-letter a message natively before its resolved maximum attempts.

#### Scenario: A timeout beyond the broker's limit
- **WHEN** a backend whose broker holds messages for at most 12h opens a queue whose handler timeout is 13h
- **THEN** startup fails with the policy-unsupported error, naming the queue

#### Scenario: Attempts beyond the broker's limit
- **WHEN** a backend whose broker dead-letters after 10 deliveries opens a queue whose maximum attempts are 20
- **THEN** startup fails with the policy-unsupported error, naming the queue

### Requirement: Concurrency and policy are set per queue

Each queue SHALL run up to its resolved `concurrency` attempts at once: its entry under `queues`, then the global `concurrency`, then 1. Every other policy field SHALL be developer wiring, never operator config, resolving from the policy given with the queue's handler, then the module's developer settings, then its default. A `queues` entry for a queue with no handler in the app SHALL fail while the app is built, before anything starts, naming the entry and the queues with a handler.

#### Scenario: A per-queue override
- **WHEN** the module's settings give 5 maximum attempts and the handler on `orders` is registered with a policy of 10
- **THEN** `orders` messages are tried up to 10 times and other queues' up to 5

#### Scenario: A field the handler's policy leaves unset
- **WHEN** the handler on `orders` is registered with a policy that sets only its maximum attempts, and the module's settings give a 2s retry delay
- **THEN** `orders` retries back off from 2s

#### Scenario: Concurrency
- **WHEN** `queues.orders.concurrency` is 4 and many messages wait on `orders`
- **THEN** at most 4 of its attempts run at once

#### Scenario: A typo
- **WHEN** `queues` has an entry `oders` and no handler is registered on `oders`
- **THEN** the app fails before anything starts, with `ErrUndeclared` naming `queues.oders`

#### Scenario: An entry for a queue only sent to
- **WHEN** `queues` has an entry `invoices`, and the app declares `invoices` for sending but registers no handler on it
- **THEN** the app fails before anything starts, with `ErrUndeclared` naming `queues.invoices`

### Requirement: Backends are selected by name

The operator's `mode` SHALL select one registered backend by its unique name, or the only one registered when unset, and only that backend SHALL open anything or validate its own config section. A backend name SHALL be non-empty and hold only lowercase letters, digits, `-` and `_`. No backend registered, an unset `mode` among several, a `mode` naming none, two backends under one name, or an invalid name SHALL fail startup.

#### Scenario: An unknown mode
- **WHEN** `mode` is `kafka` and no backend is registered under that name
- **THEN** startup fails with `ErrUndeclared`, naming the mode and the registered names

#### Scenario: A staged section
- **WHEN** `mode` is `local` and the app's config also holds an invalid section for another backend
- **THEN** startup succeeds, and the other backend opens nothing

#### Scenario: Mode unset with one backend
- **WHEN** only the local backend is registered and `mode` is empty
- **THEN** startup succeeds, and messages go through the local backend

#### Scenario: Mode unset with several backends
- **WHEN** the local and amqp backends are both registered and `mode` is empty
- **THEN** startup fails with `ErrChoiceRequired`, naming both

#### Scenario: No backend
- **WHEN** an app lists the queue module without any backend and leaves `mode` empty
- **THEN** startup fails with `ErrNothingDeclared`

#### Scenario: A name with a capital
- **WHEN** a backend is registered under `Memory`
- **THEN** startup fails with `ErrInvalidName`

### Requirement: A built-in local mode delivers within the process

The `local` backend SHALL be registered only when the app lists it; the module SHALL register no backend by itself. In `local` mode it SHALL queue a message in memory for the process's own handler of that queue, applying the same policy, and SHALL fail with the no-route error a send to a declared queue the process's worker isn't receiving, so a process sends to its own queues only while its worker receives them. Its messages SHALL NOT survive a restart.

#### Scenario: A single process
- **WHEN** a process in `local` mode with a running worker and a handler on `orders` sends to `orders`
- **THEN** its handler is called with the message

#### Scenario: A queue the process doesn't handle
- **WHEN** a process in `local` mode declares `invoices` for sending, has no handler for it, and sends to `invoices`
- **THEN** the send fails with the no-route error

#### Scenario: An app that doesn't list the local backend
- **WHEN** an app lists the queue module and no backend, and sets `mode` to `local`
- **THEN** startup fails with `ErrNothingDeclared`, naming the module
