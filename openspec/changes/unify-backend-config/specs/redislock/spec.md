# redislock Specification Delta

## RENAMED Requirements

- FROM: `### Requirement: The redis store is registered for lock's mode`
- TO: `### Requirement: The redis store is registered with lock`

## MODIFIED Requirements

### Requirement: The redis store is registered with lock

The module SHALL register a lock store named `redis`, for lock's `store` to pick among the stores the app registers.
Registered but not picked, it SHALL build no client and read no file.

#### Scenario: Selecting redis

- **WHEN** the app lists the module and sets lock's `store` to `redis` with a valid `redis` section
- **THEN** locks are stored in that Redis

#### Scenario: The only store

- **WHEN** the app lists the module and no other lock store, leaves lock's `store` unset, and has a valid `redis` section
- **THEN** locks are stored in that Redis

### Requirement: A key prefix keeps services apart

The `redis` section SHALL require a `key_prefix` of letters, digits, `-`, `_` and `.`, and each lock SHALL live under
the key formed by the prefix, a colon and the lock name, so services sharing one Redis never contend for each other's
names. A missing prefix SHALL fail startup as a required value, and an invalid one with `ErrInvalidKeyPrefix`, each
reported under `lock.redis.key_prefix`.

#### Scenario: Two services, one name, no contention

- **WHEN** two services with prefixes `billing` and `search` each acquire the lock name `nightly`
- **THEN** both are acquired

#### Scenario: A prefix with a colon is rejected

- **WHEN** the `redis` section sets `key_prefix` to `billing:prod` and something takes locks
- **THEN** startup fails with `ErrInvalidKeyPrefix` reported under `lock.redis.key_prefix`

### Requirement: The Redis client is built when the store opens

The store SHALL check its section when it's built, connecting to nothing. It SHALL build its Redis client, named `lock`, at
redisclient's default developer settings, and confirm Redis answers, only when it opens, and SHALL close the client when it closes.
An invalid section or an unreachable Redis SHALL fail startup.

#### Scenario: An invalid client section fails startup

- **WHEN** `store` is `redis`, something takes locks, and the `redis.client` section has no address
- **THEN** startup fails, reporting the problem under `lock.redis.client`

#### Scenario: An unreachable Redis fails startup

- **WHEN** `store` is `redis` and nothing listens at the configured address
- **THEN** startup fails within the start timeout and the client is closed

#### Scenario: The client runs at redisclient's defaults

- **WHEN** the store opens
- **THEN** its client uses redisclient's default timeouts and connection lifetimes, which the `redis.client` section
  holds no key for
