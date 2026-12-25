# broadcast Specification

## Purpose

Delivers messages on topics to every replica of a service, best-effort and ordered per topic, through a backend the operator selects by name, so replicas can keep in-process state such as caches and key sets in step.

## Requirements

### Requirement: A broadcast reaches every replica's subscribers

A message broadcast on a topic SHALL be handed to every subscriber of that topic in every replica whose receiver is running and connected, decoded into the subscriber's type. A replica with no subscriber for the topic SHALL discard it.

#### Scenario: Two replicas
- **WHEN** replicas A and B each run a receiver with a subscriber on `cache.evict`, and A broadcasts a key on `cache.evict`
- **THEN** B's subscriber is called once with the key

#### Scenario: No subscriber
- **WHEN** a replica receives a message on a topic it has no subscriber for
- **THEN** no subscriber is called, and nothing fails

### Requirement: Delivery is best-effort and at most once

Each subscriber SHALL be called at most once per message per replica. A message lost in transit, sent while a replica's receiver wasn't connected, or dropped by a full queue SHALL NOT be retried or replayed by the core. A subscriber's failure SHALL be logged and counted, and SHALL NOT reach the sender or stop the topic's other subscribers.

#### Scenario: A failing subscriber
- **WHEN** a topic has subscribers X and Y in one replica, X returns an error for a message
- **THEN** Y is still called with the message, the failure is logged and counted, and the sender's broadcast succeeded

#### Scenario: A receiver that wasn't running
- **WHEN** replica B's receiver starts after A broadcast a message
- **THEN** B never receives that message

### Requirement: Messages on a topic are handled in order

Within one replica, the subscribers of a topic SHALL be called one message at a time, in the order the replica received the topic's messages, its own included. Different topics SHALL be handled independently, so a slow topic doesn't hold up another.

#### Scenario: Two messages on one topic
- **WHEN** a replica receives messages 1 and then 2 on one topic
- **THEN** every subscriber of the topic finishes message 1 before any is called with message 2

#### Scenario: A slow topic
- **WHEN** a subscriber on topic `a` blocks, and a message arrives on topic `b`
- **THEN** `b`'s subscribers are called without waiting for `a`

### Requirement: A full topic queue drops the newest message

Each topic SHALL queue at most as many messages awaiting its subscribers in a replica as the queue size in the developer's settings, 100 when unset. A message arriving at a full queue SHALL be dropped, logged and counted for its topic, and SHALL NOT delay messages on other topics or the backend's receiving.

#### Scenario: A stuck subscriber
- **WHEN** a topic's subscriber blocks and more further messages than the queue size arrive on it
- **THEN** each message beyond the queue's capacity is dropped and counted, and other topics keep flowing

### Requirement: Several subscribers per topic

A process SHALL allow several subscribers on one topic, each decoding into its own type, and SHALL call each for every message on the topic.

#### Scenario: Two modules, one topic
- **WHEN** two modules each register a subscriber on `cache.evict`, and a message arrives on it
- **THEN** both subscribers are called with the message

### Requirement: Receiving needs the runner

A process that doesn't run the receiver SHALL still broadcast, but SHALL open no subscription and call no subscriber, its own included.

#### Scenario: A publish-only command
- **WHEN** a command lists the broadcast module without its runner and broadcasts on a topic it has a subscriber for
- **THEN** the broadcast is sent, the backend's subscribe half is never opened, and no subscriber is called

### Requirement: A backend's halves open separately

The selected backend's publish half SHALL open when the broadcaster starts and close when it stops. Its subscribe half SHALL open only when the receiver starts, before the app counts as started, and close when the receiver stops. A half that fails to open SHALL fail startup.

#### Scenario: A subscribe half that can't open
- **WHEN** the receiver runs and the selected backend's subscribe half fails to open
- **THEN** startup fails with the backend's error

### Requirement: The local backend

The backend named `local` SHALL be registered only when the app lists it; the module SHALL register no backend by itself. Its publish half SHALL send nowhere and its subscribe half SHALL receive nothing, so with `mode` `local` a process's own subscribers still run for its broadcasts and no other process receives them.

#### Scenario: A single replica
- **WHEN** `mode` is `local`, the receiver runs, and the process broadcasts on a topic it subscribes to
- **THEN** its subscriber is called once, and nothing leaves the process

#### Scenario: An app that doesn't list the local backend
- **WHEN** an app lists the broadcast module and no backend, and sets `mode` to `local`
- **THEN** startup fails with `ErrNothingDeclared`, naming the module

### Requirement: Payloads go through the broadcast codec chain

A broadcast SHALL be encoded by the first codec in the broadcast codec chain that can encode the value, and its frame SHALL carry the media type that codec writes. A receiver SHALL decode each subscriber's copy through the codec its chain finds for that media type and the subscriber's type. The standard JSON codec SHALL always be in the chain; other codecs SHALL join only when the app adds them. A message no codec decodes for a subscriber SHALL be logged and counted as that subscriber's failure.

#### Scenario: A proto message with protobuf added
- **WHEN** the app adds the protobuf codec, and a proto message is broadcast
- **THEN** its frame carries `application/x-protobuf`, and a subscriber typed as that message receives it

#### Scenario: A plain struct
- **WHEN** a struct that isn't a proto message is broadcast
- **THEN** it's encoded as JSON

#### Scenario: Trailing data
- **WHEN** a frame's `application/json` body holds a second value after the first, decoded by the standard JSON or protojson codec
- **THEN** decoding fails for every subscriber, and each failure is counted

#### Scenario: A streaming third-party JSON codec
- **WHEN** the app adds a codec for `application/vnd.acme+json` that decodes one value from a stream, and a frame of that type holds a second value after the first
- **THEN** every subscriber receives the first value

### Requirement: Codecs must be able to read what they write

Building the broadcast codec chain SHALL fail startup when a codec writes a media type that no codec in the chain claims, since no replica could decode its messages. The failure SHALL name the codec's own type, not a wrapper the app placed it in to set its order.

#### Scenario: A codec writing an unclaimed type
- **WHEN** the app adds a codec that claims `application/vnd.acme+json` but writes `application/json-seq`
- **THEN** startup fails naming the codec and the media type

#### Scenario: An ordered codec writing an unclaimed type
- **WHEN** an app adds, at order 5, a codec of type `acme.CSV` that writes `text/csv`, which no codec claims
- **THEN** startup fails naming `acme.CSV`

### Requirement: Topics are plain names

A topic SHALL be non-empty and hold only letters, digits, `-`, `_` and `.`. Broadcasting on any other topic SHALL fail with `ErrInvalidTopic`, and subscribing to one SHALL fail startup naming it, so a topic can always be carried as a transport's name and never splits or merges another's.

#### Scenario: A colon in a topic
- **WHEN** an app broadcasts on `cache:evict`
- **THEN** the broadcast fails with `ErrInvalidTopic`

#### Scenario: An empty topic
- **WHEN** an app registers a subscriber on an empty topic
- **THEN** startup fails naming the topic as invalid

### Requirement: The heartbeat topic is reserved

Topics starting `broadcast.`, the heartbeat's among them, SHALL be reserved: applications SHALL NOT be able to broadcast on or subscribe to them.

#### Scenario: Broadcasting on it
- **WHEN** an app broadcasts on the heartbeat topic
- **THEN** the broadcast fails with an error naming the topic as reserved

#### Scenario: Subscribing to it
- **WHEN** an app registers a subscriber on the heartbeat topic
- **THEN** startup fails naming the topic as reserved

### Requirement: The receiver reports whether it serves

The receiver SHALL offer a check that fails until its subscription serves and whenever it stops serving, which an app can add to its readiness.

#### Scenario: Before serving
- **WHEN** the app has started but the receiver's subscription isn't serving yet
- **THEN** the receiver's check fails

### Requirement: Broadcasts are traced and measured

When the app provides a tracer, meter or propagator, each broadcast SHALL record a producer span, each subscriber call a consumer span parented on the sender's context carried in the frame's metadata, and messages sent, received, processed, dropped and failed SHALL be counted per topic and backend, following OpenTelemetry's messaging conventions. Without them, nothing SHALL be recorded and the core SHALL NOT read OpenTelemetry's globals.

#### Scenario: A traced broadcast
- **WHEN** the app provides a tracer and propagator, and replica A broadcasts a message B's subscriber receives
- **THEN** B's consumer span is a child of A's producer span

### Requirement: The module links beside other protobuf files

A binary SHALL be able to link the module beside any other generated protobuf file registered at a different path that declares no `saifmahmud.pkg.broadcast.v1` names, including one registered at `frame.proto`, without a registration conflict at initialisation.

#### Scenario: Another frame.proto in the binary
- **WHEN** a binary links the module and another generated protobuf file registered at the path `frame.proto`
- **THEN** the binary initialises and broadcasts as usual

### Requirement: A sender's own subscribers run unless they opt out

A process that broadcasts SHALL hand the message, through its own receiver, to its own subscribers of the topic, except those registered to skip their own process's messages. The sender SHALL drop every copy of its own message that comes back through the backend, so no subscriber runs twice for one broadcast whatever the backend.

#### Scenario: The default
- **WHEN** a replica with a running receiver and a subscriber on `cache.evict` broadcasts on `cache.evict`
- **THEN** its subscriber is called once

#### Scenario: Opting out
- **WHEN** a replica's subscriber on `cache.evict` is registered to skip its own process's messages, and the replica broadcasts on `cache.evict`
- **THEN** that subscriber isn't called, and every other replica's subscribers are

#### Scenario: A backend that echoes
- **WHEN** the selected backend delivers a sender's own message back to it
- **THEN** the copy is dropped, and the sender's subscribers have run exactly once

### Requirement: Backends are selected by name

Each backend SHALL be registered under a unique, non-empty name of lowercase letters, digits, `-` and `_`, and the operator's `mode` SHALL select one, or the only one when unset. Only the selected backend SHALL open anything or validate its section: an unselected backend SHALL connect nowhere, bind nothing, read no files and report no problem with its config. No backend registered, an unset `mode` among several, a `mode` naming none, an invalid name, or a duplicate name SHALL fail startup.

#### Scenario: An unknown mode
- **WHEN** `mode` is `kafka` and no backend is registered under that name
- **THEN** startup fails with `ErrUndeclared`, naming the mode and the registered names

#### Scenario: Mode unset
- **WHEN** `mode` is empty and only the local backend is registered
- **THEN** startup succeeds, and broadcasts go through the local backend

#### Scenario: Mode unset with several backends
- **WHEN** the redis and http backends are both registered and `mode` is empty
- **THEN** startup fails with `ErrChoiceRequired`, naming both

#### Scenario: No backend
- **WHEN** an app lists the broadcast module without any backend and leaves `mode` empty
- **THEN** startup fails with `ErrNothingDeclared`

#### Scenario: Two backends, one selected
- **WHEN** the redis and http backends are both registered, `mode` is `redis`, and the http section is empty
- **THEN** startup succeeds, and the http backend binds no port and reads no files

#### Scenario: A staged section
- **WHEN** `mode` is `redis` and the http section is filled in but invalid
- **THEN** startup succeeds, and the http section's problems are reported only once `mode` selects it

#### Scenario: A duplicate name
- **WHEN** two backends are registered under `redis`
- **THEN** startup fails naming `redis`

#### Scenario: A name with a capital
- **WHEN** a backend is registered under `Redis`
- **THEN** startup fails with `ErrInvalidName`

### Requirement: One frame for every backend

Every message SHALL travel as one protobuf frame holding its topic, its sender's origin, its content type, its metadata and its body. The core SHALL frame and unframe messages itself, so a backend carries each frame as opaque bytes beside its topic. A frame that doesn't decode SHALL be dropped and counted. A frame's encoding SHALL stay readable by every release until the frame's proto package version changes.

#### Scenario: A third-party backend
- **WHEN** a backend outside the core carries a frame's bytes unchanged from one replica to another
- **THEN** the receiving replica's subscribers get the same topic, payload and trace context the sender broadcast

#### Scenario: A corrupt frame
- **WHEN** a backend delivers bytes that don't decode as a frame
- **THEN** no subscriber is called, and the frame is counted as dropped

#### Scenario: A rolling deploy
- **WHEN** replicas on two releases sharing the frame's proto package version broadcast to each other
- **THEN** each decodes the other's frames

### Requirement: The heartbeat check

Every process whose receiver runs SHALL broadcast a heartbeat on a reserved topic every heartbeat interval (10s when unset), counting one as received only when it arrives through the backend, never from its local copy. Its check SHALL fail when none arrived within the heartbeat timeout (three intervals when unset), SHALL pass while the receiver serves with the local backend, and SHALL NOT join readiness unless the app adds it. The interval and the timeout SHALL be developer settings.

#### Scenario: A healthy transport
- **WHEN** the receiver runs and the backend carries messages
- **THEN** the heartbeat check passes

#### Scenario: A broken transport
- **WHEN** no heartbeat arrives for longer than the heartbeat timeout
- **THEN** the heartbeat check fails, and missed heartbeats are logged and counted

#### Scenario: The local backend
- **WHEN** `mode` is `local` and the receiver serves
- **THEN** the heartbeat check passes, since there's no transport to check

#### Scenario: Not in readiness by default
- **WHEN** the app adds no check of its own and heartbeats stop arriving
- **THEN** the app's readiness is unaffected

### Requirement: Broadcasts go only to topics the app subscribes to

A broadcast on a valid, unreserved topic SHALL be sent only when a subscriber the app registers subscribes to that topic, whether or not the receiver runs and whether or not the subscriber skips its own process's messages. A broadcast on any other topic SHALL fail with `ErrUndeclared`, naming the topic, and SHALL send nothing. Topics SHALL keep their own naming rule, capitals and dots included.

#### Scenario: A topic nobody subscribes to
- **WHEN** an app whose only subscriber is on `cache.evict` broadcasts on `cache.flush`
- **THEN** the broadcast fails with `ErrUndeclared` naming `cache.flush`, and nothing reaches the backend

#### Scenario: A subscriber that skips its own process's messages
- **WHEN** an app's only subscriber on `cache.evict` skips its own process's messages, and the app broadcasts on `cache.evict`
- **THEN** the broadcast is sent

#### Scenario: A command without the runner
- **WHEN** a command registers a subscriber on `cache.evict` but doesn't list the runner, and broadcasts on `cache.evict`
- **THEN** the broadcast is sent

#### Scenario: A topic with capitals
- **WHEN** an app registers a subscriber on `Cache.Evict` and broadcasts on `Cache.Evict`
- **THEN** startup succeeds and the broadcast is sent

### Requirement: A heartbeat that can't be sent is abandoned

A heartbeat the backend hasn't finished sending within one heartbeat interval SHALL be abandoned, so a send that hangs delays neither the heartbeats after it nor the reporting of missed ones.

#### Scenario: Sends hang
- **WHEN** the backend stops answering, so that every send hangs and no heartbeat arrives for longer than the heartbeat timeout
- **THEN** the outage is logged once, and each interval it lasts past the timeout is counted

#### Scenario: Sends work again
- **WHEN** the backend answers again after hanging for longer than the heartbeat timeout
- **THEN** heartbeats go out again within an interval, and the heartbeat check passes

#### Scenario: Heartbeats arrive but their sends hang
- **WHEN** each heartbeat arrives back through the backend, but its send doesn't finish, as when one of several peers hangs
- **THEN** the heartbeat check keeps passing, and no missed heartbeat is logged or counted
