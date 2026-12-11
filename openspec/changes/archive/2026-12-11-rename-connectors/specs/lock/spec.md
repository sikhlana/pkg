# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: The selected connector opens at start and closes at stop`
- TO: `### Requirement: The selected store opens at start and closes at stop`

- FROM: `### Requirement: The local connector locks within one process`
- TO: `### Requirement: The local store locks within one process`

## MODIFIED Requirements

### Requirement: One owner holds a name at a time

A lock SHALL be held by at most one owner at a time for as long as its lease lasts, across every process using the
same selected store. Each lock handle SHALL be its own owner, so two handles for one name exclude each
other even within one process.

#### Scenario: A second owner is refused while the first holds the name

- **WHEN** one handle acquires a name and a second handle for the same name tries to acquire it before the lease ends
- **THEN** the second attempt reports not acquired, without an error

#### Scenario: Different names don't exclude each other

- **WHEN** two handles acquire two different names
- **THEN** both are acquired

### Requirement: The selected store opens at start and closes at stop

The selected store SHALL open when the app starts, before the app counts as started, so a store that can't reach
its backing service (its Redis, say) fails startup, and SHALL close when the app stops.

#### Scenario: An unreachable store fails startup

- **WHEN** the selected store can't reach its backing service at start
- **THEN** the app fails to start with the store's error

### Requirement: The local store locks within one process

A store named `local` SHALL always be registered. With `mode` `local`, locks SHALL exclude owners within the
process and SHALL exclude nothing across processes.

#### Scenario: Two handles in one process exclude each other on local

- **WHEN** `mode` is `local` and two handles in one process acquire the same name
- **THEN** only the first is acquired

## REMOVED Requirements

### Requirement: Connectors are registered by name and selected by mode

**Reason**: Renamed: the store is no longer called a connector.

**Migration**: The same requirement follows under ADDED with the new wording.

## ADDED Requirements

### Requirement: Stores are registered by name and selected by mode

Each store SHALL be registered under a unique, valid name, and the operator's required `mode` SHALL select one.
Startup SHALL fail when `mode` names no registered store (`ErrUnknownMode`), when a name is registered twice
(`ErrDuplicateStore`), or when a name is invalid (`ErrInvalidName`). A store the mode doesn't select SHALL
open nothing and validate nothing.

#### Scenario: An unknown mode fails startup

- **WHEN** the config sets `mode` to `etcd` and no store is registered under that name
- **THEN** startup fails with `ErrUnknownMode` naming `etcd`

#### Scenario: An unselected store stays dormant

- **WHEN** a store is registered whose config section is invalid, and `mode` selects another one
- **THEN** the app starts and the unselected store opens nothing
