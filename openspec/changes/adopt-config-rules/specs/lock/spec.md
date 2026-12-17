# Spec Delta

## MODIFIED Requirements

### Requirement: The local store locks within one process

The store named `local` SHALL be registered only when the app lists it; the module SHALL register no store by itself.
With `mode` `local`, locks SHALL exclude owners within the process and SHALL exclude nothing across processes.

#### Scenario: Two handles in one process exclude each other on local

- **WHEN** `mode` is `local` and two handles in one process acquire the same name
- **THEN** only the first is acquired

#### Scenario: An app that doesn't list the local store

- **WHEN** an app lists the lock module and no store, and sets `mode` to `local`
- **THEN** startup fails with `ErrNothingDeclared`, naming the module

### Requirement: Stores are registered by name and selected by mode

Each store SHALL be registered under a unique, non-empty name of lowercase letters, digits, `-` and `_`, and the
operator's `mode` SHALL select one, or the only one when unset. Startup SHALL fail when no store is
registered (`ErrNothingDeclared`), when `mode` is unset among several (`ErrChoiceRequired`) or names none
(`ErrUndeclared`), or when a name is registered twice (`ErrDuplicateStore`) or invalid (`ErrInvalidName`). A store
the mode doesn't select SHALL open nothing and validate nothing.

#### Scenario: An unknown mode fails startup

- **WHEN** the config sets `mode` to `etcd` and no store is registered under that name
- **THEN** startup fails with `ErrUndeclared` naming `etcd` and the registered stores

#### Scenario: An unselected store stays dormant

- **WHEN** a store is registered whose config section is invalid, and `mode` selects another one
- **THEN** the app starts and the unselected store opens nothing

#### Scenario: The only registered store needs no mode

- **WHEN** the app registers only the local store and leaves `mode` unset
- **THEN** the app starts and locks are kept by the local store

#### Scenario: Several stores and no mode

- **WHEN** the app registers two stores and leaves `mode` unset
- **THEN** startup fails with `ErrChoiceRequired` naming both stores

#### Scenario: A name with a capital is rejected

- **WHEN** a store is registered under the name `Redis`
- **THEN** startup fails with `ErrInvalidName`
