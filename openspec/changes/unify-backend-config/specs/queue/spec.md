# queue Specification Delta

## REMOVED Requirements

### Requirement: A send to a queue the broker doesn't know fails where the backend can tell

**Reason**: The in-process backend is called memory, which its scenario names.

**Migration**: None. The same promise is under "A send fails where the backend can tell the queue isn't there".

### Requirement: Backends are selected by name

**Reason**: Each of an app's brokers picks a backend of its own, by a key called what it picks.

**Migration**: Declare a broker, move the queue section's keys beneath its name, and rename `mode` to `backend`. What picking promises is under "Each broker picks a listed backend".

### Requirement: A built-in local mode delivers within the process

**Reason**: The backend is called memory, as cache and filesystem call theirs, since what it holds is lost on a restart.

**Migration**: List the memory backend in place of the local one, and set `backend: memory` where `mode: local` was set. What it promises is under "The memory backend delivers within the process".

## MODIFIED Requirements

### Requirement: A sent message reaches the queue's handler

A message sent to a queue on a broker SHALL be handed, decoded into the handler's type, to the handler registered for that queue on that broker in a process whose worker for it is running. A send SHALL return only once the broker's backend reports the broker has the message.

#### Scenario: Two services
- **WHEN** service A, which declares `orders` for sending, sends an order to `orders`, and service B, whose broker is the same one, runs a worker with a handler on `orders`
- **THEN** B's handler is called with the order

#### Scenario: A send the broker didn't take
- **WHEN** the backend fails to hand a message to its broker
- **THEN** the send returns an error and the message isn't handled

### Requirement: One handler per queue

A process SHALL allow at most one handler per queue on a broker, and SHALL fail startup when a second is registered for a queue already taken. A queue name SHALL be non-empty and limited to lowercase letters, digits, `-` and `_`, the names a per-queue config entry can reach; any other SHALL fail startup or the send.

#### Scenario: Two handlers on one queue
- **WHEN** two modules each register a handler on `orders` on the broker `main`
- **THEN** startup fails naming the broker and the queue

#### Scenario: The same queue on two brokers
- **WHEN** an app registers a handler on `orders` on `main`, and another on `orders` on `legacy`
- **THEN** startup succeeds, and each handler gets its own broker's messages

#### Scenario: An invalid queue name
- **WHEN** a process sends to `orders/eu`
- **THEN** the send fails with the invalid-queue error

#### Scenario: An uppercase queue name
- **WHEN** a module registers a handler on `OrderEvents`
- **THEN** startup fails with the invalid-queue error

### Requirement: Concurrency and policy are set per queue

Each queue SHALL run up to its resolved `concurrency` attempts at once: its entry under its broker's `queues`, then the broker's `concurrency`, then 1. Every other policy field SHALL be developer wiring, resolving from the handler's own policy, then the module's settings, then its default. A `queues` entry for a queue with no handler on that broker SHALL fail while the app is built, naming the entry and the queues with a handler there.

#### Scenario: A per-queue override
- **WHEN** the module's settings give 5 maximum attempts and the handler on `orders` is registered with a policy of 10
- **THEN** `orders` messages are tried up to 10 times and other queues' up to 5

#### Scenario: A field the handler's policy leaves unset
- **WHEN** the handler on `orders` is registered with a policy that sets only its maximum attempts, and the module's settings give a 2s retry delay
- **THEN** `orders` retries back off from 2s

#### Scenario: Concurrency
- **WHEN** `main.queues.orders.concurrency` is 4 in the queue section and many messages wait on `orders` on `main`
- **THEN** at most 4 of its attempts run at once

#### Scenario: A negative concurrency
- **WHEN** `main.queues.orders.concurrency` is -1 in the queue section
- **THEN** loading the config fails, naming `queue.main.queues.orders.concurrency`, whatever tags the app's own config field has

#### Scenario: A negative concurrency for a broker
- **WHEN** `main.concurrency` is -1 in the queue section
- **THEN** loading the config fails, naming `queue.main.concurrency`, whatever tags the app's own config field has

#### Scenario: A typo
- **WHEN** `main.queues` has an entry `oders` and no handler is registered on `oders` on `main`
- **THEN** the app fails before anything starts, with `ErrUndeclared` naming `queue.main.queues.oders`

#### Scenario: An entry for a queue only sent to
- **WHEN** `main.queues` has an entry `invoices`, and the app declares `invoices` on `main` for sending but registers no handler on it
- **THEN** the app fails before anything starts, with `ErrUndeclared` naming `queue.main.queues.invoices`

### Requirement: Receiving needs the runner

A process that doesn't run a broker's worker SHALL still send to it, but SHALL open none of its queues' receiving and call none of their handlers.

#### Scenario: A send-only command
- **WHEN** an app on a broker backend, such as amqp, lists the module and registers handlers, but not the runner
- **THEN** it can send, and no receiving is opened

#### Scenario: One broker's runner
- **WHEN** an app has handlers on `main` and on `partner`, and a command runs only `partner`'s worker
- **THEN** the command handles `partner`'s messages, and opens no receiving on `main`

#### Scenario: A runner for a broker nobody declares
- **WHEN** a command runs the worker of a broker the app doesn't declare
- **THEN** startup fails with `ErrUndeclared`, naming the broker and the declared ones

### Requirement: A worker check reports serving

Each broker's worker SHALL expose a check that fails until every queue with a handler on that broker is being received, and passes while they are, whatever the other brokers' workers do.

#### Scenario: Before the runner serves
- **WHEN** an app adds the worker's check to readiness and the runner hasn't started serving
- **THEN** the check fails

#### Scenario: While serving
- **WHEN** the runner is receiving every queue with a handler
- **THEN** the check passes

#### Scenario: Another broker's worker isn't serving
- **WHEN** `main`'s worker is serving and `partner`'s isn't
- **THEN** `main`'s check passes and `partner`'s fails

### Requirement: Sends and attempts are traced and measured

With tracing and metrics providers given, each send SHALL record a producer span whose context travels with the message, and each attempt a consumer span parented on it, with the attempt number and settlement; sends, attempts, retries, dead letters, drops and lost leases SHALL be counted. Every span and count SHALL carry the broker's name. Without providers, nothing SHALL be recorded and no global provider read.

#### Scenario: A traced message
- **WHEN** service A sends a message within a span and service B handles it
- **THEN** B's consumer span is in A's trace, parented on A's producer span

#### Scenario: One queue name on two brokers
- **WHEN** an app sends to `orders` on `main` once and to `orders` on `legacy` twice
- **THEN** the sends are counted as one for `main` and two for `legacy`

### Requirement: Sends go only to declared queues

A send SHALL reach the backend only for a queue the app declares on that broker, by registering its handler or by declaring it for sending. A send to any other valid queue name SHALL fail with `ErrUndeclared`, naming the queue, without reaching the backend. A name declared for sending SHALL follow the queue-name rule, and an invalid one SHALL fail startup with the invalid-queue error.

#### Scenario: A queue nobody declared
- **WHEN** an app with a handler on `orders` and no queue declared for sending sends to `invoices`
- **THEN** the send fails with `ErrUndeclared` naming `invoices`, and the backend isn't called

#### Scenario: A queue declared on another broker
- **WHEN** an app declares `invoices` on `partner` alone and sends to `invoices` on `main`
- **THEN** the send fails with `ErrUndeclared` naming `invoices` and `main`

#### Scenario: A queue declared for sending
- **WHEN** an app declares `invoices` for sending, has no handler on it, and sends to `invoices`
- **THEN** the send reaches the backend

#### Scenario: A queue with a handler
- **WHEN** an app registers a handler on `orders` and sends to `orders`
- **THEN** the send reaches the backend

#### Scenario: An invalid name declared for sending
- **WHEN** a module declares `Invoices` for sending
- **THEN** startup fails with the invalid-queue error

## ADDED Requirements

### Requirement: Brokers are declared in code

Every broker SHALL be declared by the developer, by a name of lowercase letters, digits, `-` and `_`; any other SHALL fail startup with `ErrInvalidName`, and a name declared twice SHALL fail it, naming the broker. A key under the queue section, a handler however it's provided, or a queue declared for sending that names no declared broker SHALL fail startup with `ErrUndeclared`, naming it and the declared brokers. A declared broker with no entry SHALL behave as one whose entry is empty.

#### Scenario: A mistyped broker in the config
- **WHEN** an app declares `main` and its queue section holds an entry under `mian`
- **THEN** startup fails with `ErrUndeclared`, naming `queue.mian` and the declared `main`, and nothing opens

#### Scenario: A handler on a broker nobody declares
- **WHEN** an app registers a handler on `orders` on `partner` and declares only `main`
- **THEN** startup fails with `ErrUndeclared`, naming `partner` and `main`

#### Scenario: A handler put straight into the group
- **WHEN** an app provides a handler on `orders` on `mian` into the handler group itself, and declares only `main`
- **THEN** startup fails with `ErrUndeclared`, naming `mian` and `main`, in a command without the runner too

#### Scenario: A broker with no entry
- **WHEN** an app lists only the memory backend, declares `main` and gives no config
- **THEN** startup succeeds, and `main` runs in the process's memory

#### Scenario: A broker declared twice
- **WHEN** two modules each declare `main`
- **THEN** startup fails, naming `main`

#### Scenario: No broker at all
- **WHEN** an app lists the queue module and declares no broker, handler or queue
- **THEN** startup succeeds

### Requirement: A broker's sender is asked for by name

A consumer SHALL ask for a declared broker's sender by the broker's name, and get the same one each time. A name that breaks the name rule SHALL fail with `ErrInvalidName`, and one no broker is declared under with `ErrUndeclared`. A broker SHALL open for sending only when something asked for its sender or its worker runs, before what asked for it starts, and close after it stops. While the app runs, asking for a broker that isn't open for sending SHALL fail with `ErrStarted`.

#### Scenario: Two brokers in one app
- **WHEN** a component asks for the senders of `main` and `partner`, each on a broker of its own, and sends to a queue on each
- **THEN** each message reaches the broker it was sent on, and no other

#### Scenario: A broker the command doesn't use
- **WHEN** an app declares `main` and `partner`, a command asks only for `main`'s sender, and `partner`'s broker is unreachable
- **THEN** the command starts, and sends to `main`

#### Scenario: A broker in use that can't be reached
- **WHEN** a component asks for `partner`'s sender and `partner`'s broker is unreachable
- **THEN** startup fails, naming the broker

#### Scenario: A handler that sends
- **WHEN** a handler on `main` asks for the senders of `main` and `partner`
- **THEN** startup succeeds, and the handler can send to both

#### Scenario: Asking too late
- **WHEN** a broker's sender is first asked for after the app has started, and nothing had opened it
- **THEN** it fails with `ErrStarted`

#### Scenario: A broker its own worker opened
- **WHEN** a broker's sender is first asked for after the app has started, in a command that runs the broker's worker
- **THEN** it's handed out, and sends

### Requirement: Each broker picks a listed backend

Every declared broker SHALL resolve its `backend` at startup, used or not, among the backends the app lists, each under a unique name of lowercase letters, digits, `-` and `_`: unset, the only one; with several, it's required, and startup fails with `ErrChoiceRequired`; naming none of them, with `ErrUndeclared`; with none listed, with `ErrNothingDeclared`. Each error SHALL name the broker's `backend` key and the backends. The module SHALL register no backend by itself.

#### Scenario: An unknown backend
- **WHEN** `main` has `backend: kafka` and no backend is registered under that name
- **THEN** startup fails with `ErrUndeclared`, naming `queue.main.backend`, `kafka` and the registered names

#### Scenario: One backend needs no choice
- **WHEN** only the memory backend is registered and `main` leaves `backend` unset
- **THEN** startup succeeds, and `main`'s messages go through the memory backend

#### Scenario: Several backends and none picked
- **WHEN** the memory and amqp backends are both registered and `main` leaves `backend` unset
- **THEN** startup fails with `ErrChoiceRequired`, naming `queue.main.backend` and both

#### Scenario: No backend
- **WHEN** an app declares `main` and lists no backend
- **THEN** startup fails with `ErrNothingDeclared`

#### Scenario: Two brokers on different backends
- **WHEN** `main` has `backend: amqp` and `scratch` has `backend: memory`
- **THEN** `main`'s messages travel over RabbitMQ, and `scratch`'s stay in the process

#### Scenario: A backend registered twice
- **WHEN** two backends are registered under `amqp`
- **THEN** startup fails with `ErrDuplicateBackend`, naming `amqp`

#### Scenario: A name with a capital
- **WHEN** a backend is registered under `Memory`
- **THEN** startup fails with `ErrInvalidName`

### Requirement: Only the section in use is checked

A broker's entry MAY hold a section for each backend the app's config names, under the backend's name. Only the picked backend's SHALL be checked, once something sends to the broker or runs its worker, and a problem there SHALL fail startup under its full key. So environments can differ by `backend` alone.

#### Scenario: A staged section
- **WHEN** `main` has `backend: memory` and also holds an invalid `amqp` section
- **THEN** startup succeeds, and no connection is made

#### Scenario: An incomplete section in use
- **WHEN** `main` has `backend: amqp`, something sends to it, and its section has no address
- **THEN** startup fails, naming `queue.main.amqp.client.addrs`

### Requirement: The app's sections match the registered backends

Each backend section the app's config names SHALL be keyed by a registered backend's name and typed as that backend's section. One that names no registered backend SHALL fail startup with `ErrUndeclared`, and one of another type with `ErrInvalidBuild`, whether or not anything uses a broker. A registered backend the config names no section for SHALL be built from a zero section.

#### Scenario: A section for a backend the app doesn't list
- **WHEN** an app's config names an `amqp` section and the app lists only the memory backend
- **THEN** startup fails with `ErrUndeclared`, naming the field and the registered backends

#### Scenario: A backend with no section
- **WHEN** a broker resolves to the memory backend, which the app's config names no section for
- **THEN** startup succeeds, and the broker works

### Requirement: The memory backend delivers within the process

The `memory` backend SHALL be registered only when the app lists it. It SHALL queue a message in memory for the process's own handler of that queue on that broker, applying the same policy, and SHALL fail with the no-route error a send to a declared queue the process's worker isn't receiving. Each broker on it SHALL keep its messages apart from the others'. Messages SHALL NOT survive a restart.

#### Scenario: A single process
- **WHEN** a process whose broker `main` is on `memory`, with a running worker and a handler on `orders`, sends to `orders`
- **THEN** its handler is called with the message

#### Scenario: A queue the process doesn't handle
- **WHEN** a process whose broker `main` is on `memory` declares `invoices` for sending, has no handler for it, and sends to `invoices`
- **THEN** the send fails with the no-route error

#### Scenario: Two brokers in memory
- **WHEN** `main` and `scratch` are both on `memory`, each with a handler on `orders`, and the process sends to `orders` on `main`
- **THEN** only `main`'s handler is called

#### Scenario: An app that doesn't list the memory backend
- **WHEN** an app lists the queue module and no backend, declares `main`, and sets its `backend` to `memory`
- **THEN** startup fails with `ErrNothingDeclared`, naming the module

### Requirement: A send fails where the backend can tell the queue isn't there

A send to a declared queue the broker has no destination for SHALL fail with an error matching the module's no-route error when the broker's backend can tell, as the memory backend can, rather than being silently discarded. A backend that can't tell SHALL say so in its documentation.

#### Scenario: An unknown queue in memory
- **WHEN** a process whose broker is on `memory` declares `invoices` for sending and sends to it, and its worker isn't receiving `invoices`
- **THEN** the send fails with the no-route error
