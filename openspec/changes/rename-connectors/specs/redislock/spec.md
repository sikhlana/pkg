# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: The redis connector is registered for lock's mode`
- TO: `### Requirement: The redis store is registered for lock's mode`

- FROM: `### Requirement: The connector meets the lock contract on every topology`
- TO: `### Requirement: The store meets the lock contract on every topology`

- FROM: `### Requirement: The Redis client is built when the connector opens`
- TO: `### Requirement: The Redis client is built when the store opens`

## MODIFIED Requirements

### Requirement: The redis store is registered for lock's mode

The module SHALL register a lock store named `redis`. Registered but not selected, it SHALL build no client and
read no file.

#### Scenario: Selecting redis

- **WHEN** the app lists the module and sets lock's `mode` to `redis` with a valid `redis` section
- **THEN** locks are stored in that Redis

### Requirement: The store meets the lock contract on every topology

The store SHALL pass the lock store conformance suite against standalone Redis and Redis Cluster, each lock
operation touching a single key.

#### Scenario: Racing owners on a cluster

- **WHEN** several owners race to acquire one name on a Redis Cluster
- **THEN** exactly one is acquired

### Requirement: The Redis client is built when the store opens

The store SHALL validate its section, build its Redis client, named `lock`, and confirm Redis answers, only when it
opens, and SHALL close the client when it closes. An invalid section or an unreachable Redis SHALL fail startup.

#### Scenario: An invalid client section fails startup

- **WHEN** `mode` is `redis` and the `redis.client` section has no address
- **THEN** startup fails, reporting the problem under `redis.client`

#### Scenario: An unreachable Redis fails startup

- **WHEN** `mode` is `redis` and nothing listens at the configured address
- **THEN** startup fails within the start timeout and the client is closed
