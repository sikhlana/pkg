# Spec Delta

## MODIFIED Requirements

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
