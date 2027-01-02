# lock Specification Delta

## REMOVED Requirements

### Requirement: The local store locks within one process

**Reason**: The store is called memory, as cache and filesystem call theirs.

**Migration**: List the memory store in place of the local one, and set `store: memory` where `mode: local` was set. What it
promises is under "The memory store locks within one process".

### Requirement: Stores are registered by name and selected by mode

**Reason**: The key is called what it picks, and a store that isn't picked is no longer built.

**Migration**: Rename `mode` to `store` in the lock section. What picking promises is under "The operator picks a registered store by
name".

## ADDED Requirements

### Requirement: The memory store locks within one process

The store named `memory` SHALL be registered only when the app lists it; the module SHALL register no store by itself.
With `store` `memory`, locks SHALL exclude owners within the process and SHALL exclude nothing across processes.

#### Scenario: Two handles in one process exclude each other on memory

- **WHEN** `store` is `memory` and two handles in one process acquire the same name
- **THEN** only the first is acquired

#### Scenario: An app that doesn't list the memory store

- **WHEN** an app lists the lock module and no store, and sets `store` to `memory`
- **THEN** startup fails with `ErrNothingDeclared`, naming the module

### Requirement: The operator picks a registered store by name

Each store SHALL be registered under a unique, non-empty name of lowercase letters, digits, `-` and `_`, and the
operator's `store` SHALL pick one, or the only one when unset. Startup SHALL fail when no store is
registered (`ErrNothingDeclared`), when `store` is unset among several (`ErrChoiceRequired`) or names none
(`ErrUndeclared`), or when a name is registered twice (`ErrDuplicateStore`) or invalid (`ErrInvalidName`). A store
that isn't picked SHALL NOT be built.

#### Scenario: An unknown store fails startup

- **WHEN** the config sets `store` to `etcd` and no store is registered under that name
- **THEN** startup fails with `ErrUndeclared` naming `lock.store`, `etcd` and the registered stores

#### Scenario: A store that isn't picked stays dormant

- **WHEN** a store is registered whose config section is invalid, and `store` picks another one
- **THEN** the app starts and the other store is never built

#### Scenario: The only registered store needs no choice

- **WHEN** the app registers only the memory store and leaves `store` unset
- **THEN** the app starts and locks are kept by the memory store

#### Scenario: Several stores and no choice

- **WHEN** the app registers two stores and leaves `store` unset
- **THEN** startup fails with `ErrChoiceRequired` naming `lock.store` and both stores

#### Scenario: A name with a capital is rejected

- **WHEN** a store is registered under the name `Redis`
- **THEN** startup fails with `ErrInvalidName`

### Requirement: Only the picked store's section is checked

The lock section MAY hold a section for each store the app's config names, under the store's name. Only the picked store's SHALL
be checked, once something uses the module, and a problem there SHALL fail startup under its full key. So environments can differ
by `store` alone.

#### Scenario: Environments differ by store alone

- **GIVEN** two configs for one app, alike but for `store`, `memory` in one and `redis` in the other, each with the same `redis`
  section
- **WHEN** the app starts on each and takes a lock
- **THEN** the first keeps the lock in the process and the second in Redis

#### Scenario: An incomplete section in use

- **WHEN** `store` is `redis`, its section has no `key_prefix`, and something uses the module
- **THEN** startup fails, naming `lock.redis.key_prefix`

#### Scenario: An incomplete section in a command that takes no lock

- **GIVEN** the same config
- **WHEN** a command that lists the module and uses nothing of it starts
- **THEN** startup succeeds

### Requirement: The app's sections match the registered stores

Each store section the app's config names SHALL be keyed by a registered store's name and typed as that store's section. One that
names no registered store SHALL fail startup with `ErrUndeclared`, and one of another type with `ErrInvalidBuild`, whether or not
anything uses the module. A registered store the config names no section for SHALL be built from a zero section.

#### Scenario: A section for a store the app doesn't list

- **GIVEN** an app whose config names a `redis` section and which lists only the memory store
- **WHEN** the app starts
- **THEN** startup fails with `ErrUndeclared`, naming the field and the registered stores

#### Scenario: A store that takes no section

- **GIVEN** an app that lists only the memory store and gives no config
- **WHEN** it takes a lock
- **THEN** the lock is kept in the process

### Requirement: A double can replace the app's store

A test SHALL be able to put a store of its own in place of the app's, without changing the app's config. The app's choice SHALL
then not be resolved, and its stores neither built nor have their sections checked.

#### Scenario: A double in an app with several stores

- **GIVEN** an app that lists the memory and redis stores, gives no config, and has its store replaced by a double
- **WHEN** the app starts and takes a lock
- **THEN** startup succeeds and the double holds the lock
