# broadcast Specification Delta

## REMOVED Requirements

### Requirement: Backends are selected by name

**Reason**: The key is called what it picks, and a backend that isn't picked is no longer built.

**Migration**: Rename `mode` to `backend` in the broadcast section. What picking promises is under "The operator picks a registered backend by name".

## MODIFIED Requirements

### Requirement: The local backend

The backend named `local` SHALL be registered only when the app lists it; the module SHALL register no backend by itself. Its publish half SHALL send nowhere and its subscribe half SHALL receive nothing, so with `backend` `local` a process's own subscribers still run for its broadcasts and no other process receives them.

#### Scenario: A single replica
- **WHEN** `backend` is `local`, the receiver runs, and the process broadcasts on a topic it subscribes to
- **THEN** its subscriber is called once, and nothing leaves the process

#### Scenario: An app that doesn't list the local backend
- **WHEN** an app lists the broadcast module and no backend, and sets `backend` to `local`
- **THEN** startup fails with `ErrNothingDeclared`, naming the module

### Requirement: The heartbeat check

Every process whose receiver runs SHALL broadcast a heartbeat on a reserved topic every heartbeat interval (10s when unset), counting one as received only when it arrives through the backend, never from its local copy. Its check SHALL fail when none arrived within the heartbeat timeout (three intervals when unset), SHALL pass while the receiver serves with the local backend, and SHALL NOT join readiness unless the app adds it. The interval and the timeout SHALL be developer settings.

#### Scenario: A healthy transport
- **WHEN** the receiver runs and the backend carries messages
- **THEN** the heartbeat check passes

#### Scenario: A broken transport
- **WHEN** no heartbeat arrives for longer than the heartbeat timeout
- **THEN** the heartbeat check fails, and missed heartbeats are logged and counted

#### Scenario: The local backend
- **WHEN** `backend` is `local` and the receiver serves
- **THEN** the heartbeat check passes, since there's no transport to check

#### Scenario: Not in readiness by default
- **WHEN** the app adds no check of its own and heartbeats stop arriving
- **THEN** the app's readiness is unaffected

## ADDED Requirements

### Requirement: The operator picks a registered backend by name

Each backend SHALL be registered under a unique, non-empty name of lowercase letters, digits, `-` and `_`, and the operator's `backend` SHALL pick one, or the only one when unset. A backend that isn't picked SHALL NOT be built: it connects nowhere, binds nothing, reads no files and reports no problem with its config. No backend registered, an unset `backend` among several, a `backend` naming none, an invalid name, or a duplicate name SHALL fail startup.

#### Scenario: An unknown backend
- **WHEN** `backend` is `kafka` and no backend is registered under that name
- **THEN** startup fails with `ErrUndeclared`, naming `broadcast.backend`, `kafka` and the registered names

#### Scenario: Backend unset
- **WHEN** `backend` is empty and only the local backend is registered
- **THEN** startup succeeds, and broadcasts go through the local backend

#### Scenario: Backend unset with several registered
- **WHEN** the redis and http backends are both registered and `backend` is empty
- **THEN** startup fails with `ErrChoiceRequired`, naming both

#### Scenario: No backend
- **WHEN** an app lists the broadcast module without any backend and leaves `backend` empty
- **THEN** startup fails with `ErrNothingDeclared`

#### Scenario: Two backends, one picked
- **WHEN** the redis and http backends are both registered, `backend` is `redis`, and the http section is empty
- **THEN** startup succeeds, and the http backend binds no port and reads no files

#### Scenario: A staged section
- **WHEN** `backend` is `redis` and the http section is filled in but invalid
- **THEN** startup succeeds, and the http section's problems are reported only once `backend` picks it

#### Scenario: A duplicate name
- **WHEN** two backends are registered under `redis`
- **THEN** startup fails naming `redis`

#### Scenario: A name with a capital
- **WHEN** a backend is registered under `Redis`
- **THEN** startup fails with `ErrInvalidName`

### Requirement: The app's sections match the registered backends

Each backend section the app's config names SHALL be keyed by a registered backend's name and typed as that backend's section. One that names no registered backend SHALL fail startup with `ErrUndeclared`, and one of another type with `ErrInvalidBuild`, whether or not anything uses the module. A registered backend the config names no section for SHALL be built from a zero section.

#### Scenario: A section for a backend the app doesn't list
- **WHEN** an app's config names an `http` section and the app lists only the redis backend
- **THEN** startup fails with `ErrUndeclared`, naming the field and the registered backends

#### Scenario: A backend that takes no section
- **WHEN** an app lists only the local backend and gives no config
- **THEN** startup succeeds, and broadcasts go through the local backend

### Requirement: A section's problems are reported under its full key

Problems with the picked backend's section SHALL fail startup once the app broadcasts or receives, each under its full key from `broadcast` down.

#### Scenario: An incomplete section in use
- **WHEN** `backend` is `redis`, its section has no `channel_prefix`, and the app injects the broadcaster
- **THEN** startup fails, naming `broadcast.redis.channel_prefix`

#### Scenario: An incomplete section in a command that doesn't broadcast
- **WHEN** a command on the same config lists the module and uses nothing of it
- **THEN** startup succeeds
