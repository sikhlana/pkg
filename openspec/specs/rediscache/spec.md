# rediscache Specification

## Purpose

Keeps cache values in Redis, so a service's processes sharing one Redis, standalone, Sentinel or Cluster, share one
cache through the cache module.

## Requirements

### Requirement: The redis store is registered for cache's mode

The module SHALL register a cache connector named `redis`. Registered but not selected, it SHALL build no client and
read no file.

#### Scenario: Selecting redis

- **WHEN** the app lists the module and sets cache's `mode` to `redis` with a valid `redis` section
- **THEN** values are kept in that Redis

### Requirement: A key prefix keeps services apart

The `redis` section SHALL require a `key_prefix` of letters, digits, `-`, `_` and `.`, and each value SHALL live in a
cache namespace under that prefix, apart from other services' keys and from redislock's keys under the same prefix.
A missing prefix SHALL fail startup as a required value, and an invalid one with `ErrInvalidKeyPrefix`, each reported
under `redis.key_prefix`.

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

The store SHALL validate its section, build its Redis client, named `cache`, and confirm Redis answers, only when it
opens, and SHALL close the client when it closes. An invalid section or an unreachable Redis SHALL fail startup.

#### Scenario: An unreachable Redis fails startup

- **WHEN** `mode` is `redis` and nothing listens at the configured address
- **THEN** startup fails within the start timeout and the client is closed
