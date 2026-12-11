# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: A connector's halves open separately`
- TO: `### Requirement: A backend's halves open separately`

- FROM: `### Requirement: The local connector`
- TO: `### Requirement: The local backend`

## MODIFIED Requirements

### Requirement: A full topic queue drops the newest message

Each topic SHALL queue at most `queue_size` messages awaiting its subscribers in a replica, 100 when unset. A message arriving at a full queue SHALL be dropped, logged and counted for its topic, and SHALL NOT delay messages on other topics or the backend's receiving.

#### Scenario: A stuck subscriber
- **WHEN** a topic's subscriber blocks and more than `queue_size` further messages arrive on it
- **THEN** each message beyond the queue's capacity is dropped and counted, and other topics keep flowing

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

A backend named `local` SHALL always be registered. Its publish half SHALL send nowhere and its subscribe half SHALL receive nothing, so with `mode` `local` a process's own subscribers still run for its broadcasts and no other process receives them.

#### Scenario: A single replica
- **WHEN** `mode` is `local`, the receiver runs, and the process broadcasts on a topic it subscribes to
- **THEN** its subscriber is called once, and nothing leaves the process

### Requirement: Broadcasts are traced and measured

When the app provides a tracer, meter or propagator, each broadcast SHALL record a producer span, each subscriber call a consumer span parented on the sender's context carried in the frame's metadata, and messages sent, received, processed, dropped and failed SHALL be counted per topic and backend, following OpenTelemetry's messaging conventions. Without them, nothing SHALL be recorded and the core SHALL NOT read OpenTelemetry's globals.

#### Scenario: A traced broadcast
- **WHEN** the app provides a tracer and propagator, and replica A broadcasts a message B's subscriber receives
- **THEN** B's consumer span is a child of A's producer span

## REMOVED Requirements

### Requirement: The sender's own subscribers run unless they opt out

**Reason**: Renamed: the backend is no longer called a connector.

**Migration**: The same requirement follows under ADDED with the new wording.

### Requirement: Connectors are selected by name

**Reason**: Renamed: the backend is no longer called a connector.

**Migration**: The same requirement follows under ADDED with the new wording.

### Requirement: One frame for every connector

**Reason**: Renamed: the backend is no longer called a connector.

**Migration**: The same requirement follows under ADDED with the new wording.

### Requirement: The heartbeat

**Reason**: Renamed: the backend is no longer called a connector.

**Migration**: The same requirement follows under ADDED with the new wording.

## ADDED Requirements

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

Each backend SHALL be registered under a unique name, and the operator's `mode` SHALL select one. Only the selected backend SHALL open anything or validate its section: an unselected backend SHALL connect nowhere, bind nothing, read no files and report no problem with its config. An unset or unknown `mode`, or two backends registered under one name, SHALL fail startup.

#### Scenario: An unknown mode
- **WHEN** `mode` is `kafka` and no backend is registered under that name
- **THEN** startup fails naming the mode and the registered names

#### Scenario: Mode unset
- **WHEN** `mode` is empty
- **THEN** startup fails

#### Scenario: Two backends, one selected
- **WHEN** the redis and http backends are both registered, `mode` is `redis`, and the http section is empty
- **THEN** startup succeeds, and the http backend binds no port and reads no files

#### Scenario: A staged section
- **WHEN** `mode` is `redis` and the http section is filled in but invalid
- **THEN** startup succeeds, and the http section's problems are reported only once `mode` selects it

#### Scenario: A duplicate name
- **WHEN** two backends are registered under `redis`
- **THEN** startup fails naming `redis`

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

Every process whose receiver runs SHALL broadcast a heartbeat on a reserved topic every `heartbeat_interval` (10s when unset), counting one as received only when it arrives through the backend, never from its local copy. Its check SHALL fail when none arrived within `heartbeat_timeout` (three intervals when unset), SHALL pass while the receiver serves with the local backend, and SHALL NOT join readiness unless the app adds it.

#### Scenario: A healthy transport
- **WHEN** the receiver runs and the backend carries messages
- **THEN** the heartbeat check passes

#### Scenario: A broken transport
- **WHEN** no heartbeat arrives for longer than `heartbeat_timeout`
- **THEN** the heartbeat check fails, and missed heartbeats are logged and counted

#### Scenario: The local backend
- **WHEN** `mode` is `local` and the receiver serves
- **THEN** the heartbeat check passes, since there's no transport to check

#### Scenario: Not in readiness by default
- **WHEN** the app adds no check of its own and heartbeats stop arriving
- **THEN** the app's readiness is unaffected
