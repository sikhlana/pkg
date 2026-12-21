# redislock Specification

## Purpose

Stores lock leases in Redis, so processes sharing one Redis, standalone, Sentinel or Cluster, exclude each other
through the lock module.

## Requirements

### Requirement: The redis store is registered for lock's mode

The module SHALL register a lock store named `redis`, for lock's `mode` to select among the stores the app registers.
Registered but not selected, it SHALL build no client and read no file.

#### Scenario: Selecting redis

- **WHEN** the app lists the module and sets lock's `mode` to `redis` with a valid `redis` section
- **THEN** locks are stored in that Redis

#### Scenario: The only store

- **WHEN** the app lists the module and no other lock store, leaves lock's `mode` unset, and has a valid `redis` section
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

### Requirement: The store meets the lock contract on every topology

The store SHALL pass the lock store conformance suite against standalone Redis and Redis Cluster, each lock
operation touching a single key.

#### Scenario: Racing owners on a cluster

- **WHEN** several owners race to acquire one name on a Redis Cluster
- **THEN** exactly one is acquired

### Requirement: Lease expiry follows Redis's own clock

A lease SHALL expire by Redis's key expiry, with its TTL rounded up to whole milliseconds, so the processes' clocks
never decide who holds a name.

#### Scenario: A sub-millisecond remainder rounds up

- **WHEN** a lock is acquired with a TTL of 1.5 milliseconds
- **THEN** its key is set with an expiry of 2 milliseconds, and Redis expires it

### Requirement: A call ending with its context fails by how it ended

A lease call whose context is cancelled SHALL return promptly, even while Redis doesn't answer, with an error matching
the context's. An acquire that reaches its context's deadline without an answer SHALL fail with `ErrNoAnswer` and never
match `context.DeadlineExceeded`, so lock reports a hung Redis rather than a busy name; a refresh or release that does
SHALL fail with `ErrNoAnswer` matching the deadline too. An error reply Redis sent SHALL come back unchanged.

#### Scenario: A cancelled call returns while Redis is silent

- **WHEN** Redis stops answering and a lease call's context, which has no deadline, is cancelled
- **THEN** the call returns promptly with an error matching `context.Canceled`

#### Scenario: A hung Redis isn't taken for a busy name

- **WHEN** Redis stops answering and an app acquires a lock with a short wait
- **THEN** the acquire fails with an error matching both `lock.ErrNotAcquired` and `ErrNoAnswer`

#### Scenario: A Redis error reply comes back unchanged

- **WHEN** Redis answers a lease call with an error reply as its context ends
- **THEN** the call fails with that reply, not `ErrNoAnswer`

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
