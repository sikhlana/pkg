# rediscache Specification

## Purpose

Keeps cache values in Redis, so a service's processes sharing one Redis, standalone, Sentinel or Cluster, share one
cache through the cache module.

## Requirements

### Requirement: A key prefix keeps services apart

Each instance whose store resolves to redis SHALL require a `key_prefix` of letters, digits, `-`, `_` and `.` in its
entry's `redis` section, and each value SHALL live in a cache namespace under that prefix, apart from other services'
keys and from redislock's keys under the same prefix. A missing prefix SHALL fail startup as a required value, and an
invalid one with `ErrInvalidKeyPrefix`, each reported under `<name>.redis.key_prefix` in the cache section.

#### Scenario: Two services, one key, two values

- **WHEN** services with prefixes `billing` and `search` each store a different value under the key `count`
- **THEN** each reads back its own value

#### Scenario: A cache key spares a lock named for it

- **WHEN** a redislock lease named `cache:warm` and a cache value under the key `warm` share the prefix `billing`
- **THEN** storing, flushing and reading the cache value leave the lease held

### Requirement: Flush deletes only the prefix's keys

Flushing SHALL delete every cache key under the store's prefix, on every primary of a cluster, and SHALL leave every
other key in the Redis, including other services' cache keys and lock keys under the same prefix, untouched.

#### Scenario: Flushing one service's cache spares another's

- **WHEN** services with prefixes `billing` and `search` each store values and `billing` flushes
- **THEN** `billing`'s values are gone and `search`'s remain

### Requirement: The store meets the cache contract on every topology

The store SHALL pass the cache store conformance suite against standalone Redis and Redis Cluster, with
compare-and-swap and increment each atomic and each touching a single key.

#### Scenario: Racing adds on a cluster

- **WHEN** several goroutines add values under one missing key on a Redis Cluster
- **THEN** exactly one stores its value

### Requirement: Lifetimes follow Redis's own clock

A value SHALL expire by Redis's key expiry, with its lifetime rounded up to whole milliseconds, and incrementing a
counter SHALL keep its expiry.

#### Scenario: A counter created through the cache increments on Redis

- **WHEN** a counter is created with incrementing-or-adding and then incremented by 1
- **THEN** it reads 2

#### Scenario: An incremented counter keeps its expiry

- **WHEN** a counter created for 200 milliseconds is incremented and read after 300 milliseconds
- **THEN** the read reports it missing

### Requirement: The Redis client is built when the store opens

The store SHALL validate its instance's section, build its Redis client, named `cache.<name>` after its instance, and
confirm Redis answers, only when it opens, and SHALL close the client when it closes. An invalid section or an
unreachable Redis SHALL fail startup.

#### Scenario: An unreachable Redis fails startup

- **WHEN** a cache the app uses is over a redis instance and nothing listens at its configured address
- **THEN** startup fails within the start timeout and the client is closed

### Requirement: Each redis instance is a store

The module SHALL build one cache store per declared instance whose store resolves to redis, from that instance's
`redis` section, each with its own Redis client. An instance no cache uses SHALL build no client and read no file, and
SHALL have its section checked only for the prefix comparison below.

#### Scenario: Two instances on two servers

- **WHEN** the instances shared and limiter both resolve to redis, their `redis` sections on different servers, and a
  value is stored through the cache over each
- **THEN** each value is kept on its own server

#### Scenario: An instance choosing another store builds nothing here

- **WHEN** an instance resolves to memory and its entry also holds a `redis` section
- **THEN** no redis store is built for it, no Redis client is built and its `redis` section isn't checked

### Requirement: Key prefixes are unique across instances

Two instances whose store resolves to redis with the same non-empty `key_prefix` SHALL fail startup with
`ErrDuplicateKeyPrefix`, naming both instances, since their keys and flushes would collide on a shared server. The
comparison SHALL cover every instance whose store resolves to redis, used or not, as the one check made before an
instance opens; an instance resolving to another store SHALL be left out, and an empty prefix SHALL be left to the
instance's own check when it opens.

#### Scenario: A repeated prefix fails startup

- **WHEN** the instances `shared` and `limiter` both resolve to redis with the prefix `orders`
- **THEN** startup fails with `ErrDuplicateKeyPrefix`, naming both

#### Scenario: A repeated prefix on unused instances fails startup

- **GIVEN** the instances `shared` and `limiter`, which no cache uses, both resolving to redis with the prefix `orders`
- **WHEN** the app starts
- **THEN** startup fails with `ErrDuplicateKeyPrefix`, naming both, and no Redis client is built

#### Scenario: Missing prefixes aren't duplicates

- **WHEN** two instances resolving to redis both leave `key_prefix` unset and a cache the app uses is over one of them
- **THEN** startup fails reporting `key_prefix` as required under that instance, not `ErrDuplicateKeyPrefix`

#### Scenario: An unchosen section isn't compared

- **GIVEN** the instance `shared` resolving to redis with the prefix `orders`, and the instance `limiter` resolving to
  memory whose entry also holds a `redis` section with the prefix `orders`
- **WHEN** the app starts
- **THEN** startup doesn't fail with `ErrDuplicateKeyPrefix`
