# httpratelimit Specification Delta

## REMOVED Requirements

### Requirement: Buckets live in the cache instance the developer names

**Reason**: cache has no default cache, so the instance is always named, and the setting names a cache and not a store.

**Migration**: Set the cache setting where the store setting was, and name the instance that was the default where neither was set. What
it promises is under "Buckets live in the cache the developer names".

## ADDED Requirements

### Requirement: Buckets live in the cache the developer names

The limiters SHALL keep their buckets in the cache instance the developer's cache setting names, so every replica using it shares
them, each limiter's buckets apart from every other's. An unset one SHALL fail startup with `ErrCacheRequired`, and one naming no
declared instance with `ErrUndeclared`, naming them, in every command that lists the module. Time SHALL be measured on the store's
own clock, so replicas never compare wall clocks.

#### Scenario: Two replicas share a bucket

- **GIVEN** two replicas whose limiters use one shared cache instance, and a limiter with `burst: 2`
- **WHEN** one key sends one request to each replica, then a third to either
- **THEN** the third is refused

#### Scenario: A refusal on a tiered instance stays refused

- **GIVEN** a limiter with `every: 12s` and `burst: 5` whose cache setting names a layered instance whose copy of a
  key's bucket is stale, holding an older value than the instance beneath, as before a drop arrives
- **WHEN** the key's bucket is exhausted beneath and the key sends two more requests
- **THEN** both are refused

#### Scenario: Two limiters keep separate buckets

- **GIVEN** the declared limiters login and exports, each with `burst: 1`
- **WHEN** one key sends one request through each
- **THEN** both are allowed

#### Scenario: No cache named

- **GIVEN** an app that declares one cache instance and leaves the cache setting unset
- **WHEN** the app starts
- **THEN** startup fails with `ErrCacheRequired`

#### Scenario: An undeclared cache fails startup

- **GIVEN** the declared cache instances sessions and limiter, and a cache setting naming ratelimit
- **WHEN** the app starts
- **THEN** startup fails with `ErrUndeclared`, naming limiter and sessions

#### Scenario: A command that limits nothing

- **GIVEN** a cache setting naming an instance on a Redis that's down
- **WHEN** a command that lists the module, and has no handler that asks for a limiter, starts
- **THEN** startup succeeds

#### Scenario: A cache key in the config fails at load

- **WHEN** the `ratelimit` section holds `cache: limiter`
- **THEN** loading the config fails, reporting the unknown key
