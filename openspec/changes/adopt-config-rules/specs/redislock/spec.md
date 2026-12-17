# Spec Delta

## MODIFIED Requirements

### Requirement: The redis store is registered for lock's mode

The module SHALL register a lock store named `redis`, for lock's `mode` to select among the stores the app registers.
Registered but not selected, it SHALL build no client and read no file.

#### Scenario: Selecting redis

- **WHEN** the app lists the module and sets lock's `mode` to `redis` with a valid `redis` section
- **THEN** locks are stored in that Redis

#### Scenario: The only store

- **WHEN** the app lists the module and no other lock store, leaves lock's `mode` unset, and has a valid `redis` section
- **THEN** locks are stored in that Redis

### Requirement: The Redis client is built when the store opens

The store SHALL validate its section, build its Redis client, named `lock`, at redisclient's default developer
settings, and confirm Redis answers, only when it opens, and SHALL close the client when it closes. An invalid section
or an unreachable Redis SHALL fail startup.

#### Scenario: An invalid client section fails startup

- **WHEN** `mode` is `redis` and the `redis.client` section has no address
- **THEN** startup fails, reporting the problem under `redis.client`

#### Scenario: An unreachable Redis fails startup

- **WHEN** `mode` is `redis` and nothing listens at the configured address
- **THEN** startup fails within the start timeout and the client is closed

#### Scenario: The client runs at redisclient's defaults

- **WHEN** the store opens
- **THEN** its client uses redisclient's default timeouts and connection lifetimes, which the `redis.client` section
  holds no key for
