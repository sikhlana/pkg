# Spec Delta

## ADDED Requirements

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

## MODIFIED Requirements

### Requirement: A full topic queue drops the newest message

Each topic SHALL queue at most as many messages awaiting its subscribers in a replica as the queue size in the developer's settings, 100 when unset. A message arriving at a full queue SHALL be dropped, logged and counted for its topic, and SHALL NOT delay messages on other topics or the backend's receiving.

#### Scenario: A stuck subscriber
- **WHEN** a topic's subscriber blocks and more further messages than the queue size arrive on it
- **THEN** each message beyond the queue's capacity is dropped and counted, and other topics keep flowing

### Requirement: The local backend

The backend named `local` SHALL be registered only when the app lists it; the module SHALL register no backend by itself. Its publish half SHALL send nowhere and its subscribe half SHALL receive nothing, so with `mode` `local` a process's own subscribers still run for its broadcasts and no other process receives them.

#### Scenario: A single replica
- **WHEN** `mode` is `local`, the receiver runs, and the process broadcasts on a topic it subscribes to
- **THEN** its subscriber is called once, and nothing leaves the process

#### Scenario: An app that doesn't list the local backend
- **WHEN** an app lists the broadcast module and no backend, and sets `mode` to `local`
- **THEN** startup fails with `ErrNothingDeclared`, naming the module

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
