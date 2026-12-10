# Spec Delta

## Purpose

Stores lock leases in Redis, so processes sharing one Redis, standalone, Sentinel or Cluster, exclude each other
through the lock module.

## ADDED Requirements

### Requirement: The redis connector is registered for lock's mode

The module SHALL register a lock connector named `redis`. Registered but not selected, it SHALL build no client and
read no file.

#### Scenario: Selecting redis

- **WHEN** the app lists the module and sets lock's `mode` to `redis` with a valid `redis` section
- **THEN** locks are stored in that Redis

### Requirement: A key prefix keeps services apart

The `redis` section SHALL require a `key_prefix` of letters, digits, `-`, `_` and `.`, and each lock SHALL live under
the key formed by the prefix, a colon and the lock name, so services sharing one Redis never contend for each other's
names. A missing prefix SHALL fail startup as a required value, and an invalid one with `ErrInvalidKeyPrefix`, each
reported under `redis.key_prefix`.

#### Scenario: Two services, one name, no contention

- **WHEN** two services with prefixes `billing` and `search` each acquire the lock name `nightly`
- **THEN** both are acquired

#### Scenario: A prefix with a colon is rejected

- **WHEN** the `redis` section sets `key_prefix` to `billing:prod`
- **THEN** startup fails with `ErrInvalidKeyPrefix` reported under `redis.key_prefix`

### Requirement: The connector meets the lock contract on every topology

The connector SHALL pass the lock connector conformance suite against standalone Redis and Redis Cluster, each lock
operation touching a single key.

#### Scenario: Racing owners on a cluster

- **WHEN** several owners race to acquire one name on a Redis Cluster
- **THEN** exactly one is acquired

### Requirement: Lease expiry follows Redis's own clock

A lease SHALL expire by Redis's key expiry, with its TTL rounded up to whole milliseconds, so the processes' clocks
never decide who holds a name.

#### Scenario: A sub-millisecond remainder rounds up

- **WHEN** a lock is acquired with a TTL of 1.5 milliseconds
- **THEN** its key is set with an expiry of 2 milliseconds, its remaining time reading between 1 and 2 milliseconds
  straight after

### Requirement: The Redis client is built when the connector opens

The connector SHALL validate its section, build its Redis client, named `lock`, and confirm Redis answers, only when it
opens, and SHALL close the client when it closes. An invalid section or an unreachable Redis SHALL fail startup.

#### Scenario: An invalid client section fails startup

- **WHEN** `mode` is `redis` and the `redis.client` section has no address
- **THEN** startup fails, reporting the problem under `redis.client`

#### Scenario: An unreachable Redis fails startup

- **WHEN** `mode` is `redis` and nothing listens at the configured address
- **THEN** startup fails within the start timeout and the client is closed
