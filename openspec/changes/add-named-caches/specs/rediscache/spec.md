# Spec Delta

## REMOVED Requirements

### Requirement: The redis store is registered for cache's mode

**Reason**: The redis section now declares named instances, and cache's `default` names an instance instead of a
kind of store.

**Migration**: Move the `cache.redis` section under an instance name, `cache.redis.<name>`, and name it from
`cache.default` or a consumer's own setting.

## ADDED Requirements

### Requirement: Each redis instance is a store

The module SHALL register one cache store per entry of the `redis` section, named by the entry's key, each with its
own Redis client. An instance no cache uses SHALL build no client and read no file, and SHALL have its section checked
only for the prefix comparison below.

#### Scenario: Two instances on two servers

- **WHEN** the `redis` section declares `shared` and `limiter` on different servers and a value is stored through the
  cache over each
- **THEN** each value is kept on its own server

### Requirement: Key prefixes are unique across instances

Two entries of the `redis` section with the same non-empty `key_prefix` SHALL fail startup with
`ErrDuplicateKeyPrefix`, naming both instances, since their keys and flushes would collide on a shared server. The
comparison SHALL cover every declared instance, used or not, as the one check made before an instance opens; an empty
prefix SHALL be left to the instance's own check when it opens.

#### Scenario: A repeated prefix fails startup

- **WHEN** the instances `shared` and `limiter` both have the prefix `orders`
- **THEN** startup fails with `ErrDuplicateKeyPrefix`, naming both

#### Scenario: Missing prefixes aren't duplicates

- **WHEN** two declared instances both leave `key_prefix` unset and a cache the app uses is over one of them
- **THEN** startup fails reporting `key_prefix` as required under that instance, not `ErrDuplicateKeyPrefix`

## MODIFIED Requirements

### Requirement: A key prefix keeps services apart

Each instance of the `redis` section SHALL require a `key_prefix` of letters, digits, `-`, `_` and `.`, and each
value SHALL live in a cache namespace under that prefix, apart from other services' keys and from redislock's keys
under the same prefix. A missing prefix SHALL fail startup as a required value, and an invalid one with
`ErrInvalidKeyPrefix`, each reported under `redis.<name>.key_prefix`.

#### Scenario: Two services, one key, two values

- **WHEN** services with prefixes `billing` and `search` each store a different value under the key `count`
- **THEN** each reads back its own value

#### Scenario: A cache key spares a lock named for it

- **WHEN** a redislock lease named `cache:warm` and a cache value under the key `warm` share the prefix `billing`
- **THEN** storing, flushing and reading the cache value leave the lease held

### Requirement: The Redis client is built when the store opens

The store SHALL validate its instance's section, build its Redis client, named `cache.<name>` after its instance, and
confirm Redis answers, only when it opens, and SHALL close the client when it closes. An invalid section or an
unreachable Redis SHALL fail startup.

#### Scenario: An unreachable Redis fails startup

- **WHEN** a cache the app uses is over a redis instance and nothing listens at its configured address
- **THEN** startup fails within the start timeout and the client is closed
