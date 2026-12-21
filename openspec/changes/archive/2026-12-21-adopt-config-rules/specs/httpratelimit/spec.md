# Spec Delta

## ADDED Requirements

### Requirement: Limiters are declared in code

Every limiter a handler asks for SHALL be declared by the developer, by a name of lowercase letters, digits, `-` and
`_`, matched exactly. Asking for a name that breaks that rule SHALL fail with `ErrInvalidName` before its declaration
is checked, and asking for one nothing declared with `ErrUndeclared`, naming the declared limiters. Declaring an
invalid name SHALL fail startup with `ErrInvalidName`.

#### Scenario: An undeclared limiter is refused

- **GIVEN** the declared limiter login
- **WHEN** a handler asks for the limiter exports
- **THEN** the request fails with `ErrUndeclared`, naming login

#### Scenario: A malformed name is refused on its form

- **GIVEN** the declared limiter login
- **WHEN** a handler asks for the limiter `Login`, or `login.v2`
- **THEN** the request fails with `ErrInvalidName`, not `ErrUndeclared`

#### Scenario: A name with a capital fails startup

- **WHEN** the developer declares the limiter `Login`
- **THEN** startup fails with `ErrInvalidName`

### Requirement: Entries name only declared limiters

Each entry of `ratelimit.limiters` SHALL name a declared limiter. An entry naming none SHALL fail startup with
`ErrUndeclared`, naming the entry and the declared limiters, before anything starts.

#### Scenario: A misspelt entry fails startup

- **GIVEN** the declared limiter login and the entry lgoin
- **WHEN** the app starts
- **THEN** startup fails with `ErrUndeclared`, naming the entry lgoin and the declared login, before anything starts

## RENAMED Requirements

- FROM: `### Requirement: Buckets live in the cache instance the operator names`
- TO: `### Requirement: Buckets live in the cache instance the developer names`

## MODIFIED Requirements

### Requirement: The operator sets each limiter by name

Each entry of `ratelimit.limiters` SHALL set the declared limiter of that name. A declared limiter a handler asks for
that has no entry SHALL use `ratelimit.default`, and each such name SHALL be logged once, before the app starts. When
the app starts, each entry no handler asked for SHALL be logged at warn, naming it. An unset `every` SHALL mean 1
second and an unset `burst` 60, in `default` and in each entry.

#### Scenario: An unconfigured limiter uses the default

- **GIVEN** `default` is `every: 1s, burst: 2`, the declared limiter exports and no entry named exports
- **WHEN** a handler asks for the limiter exports and one key sends 3 requests at once
- **THEN** 2 are allowed, the third is refused, and the name exports is logged once

#### Scenario: An entry no handler uses is reported

- **GIVEN** the declared limiters login and exports, an entry for each, and a handler asking only for login
- **WHEN** the app starts
- **THEN** a warning names exports

#### Scenario: An entry overrides the default

- **GIVEN** `default` is `burst: 60` and the entry for the declared limiter login sets `burst: 5`
- **WHEN** one key sends 6 requests at once through login
- **THEN** the sixth is refused

### Requirement: Buckets live in the cache instance the developer names

The limiters SHALL keep their buckets in the cache instance the developer's store setting names, or in the default
cache when it's unset, so every replica using it shares them, each limiter's buckets apart from every other's. A
setting naming no declared instance SHALL fail startup with `ErrUndeclared`, naming them; a `store` key in the
`ratelimit` section SHALL fail at load as unknown. Time SHALL be measured on the store's own clock, so replicas never
compare wall clocks.

#### Scenario: Two replicas share a bucket

- **GIVEN** two replicas whose limiters use one shared cache instance, and a limiter with `burst: 2`
- **WHEN** one key sends one request to each replica, then a third to either
- **THEN** the third is refused

#### Scenario: A refusal on a tiered instance stays refused

- **GIVEN** a limiter with `every: 12s` and `burst: 5` whose store setting names a layered instance whose copy of a
  key's bucket is stale, holding an older value than the instance beneath, as before a drop arrives
- **WHEN** the key's bucket is exhausted beneath and the key sends two more requests
- **THEN** both are refused

#### Scenario: Two limiters keep separate buckets

- **GIVEN** the declared limiters login and exports, each with `burst: 1`
- **WHEN** one key sends one request through each
- **THEN** both are allowed

#### Scenario: An undeclared store fails startup

- **GIVEN** the declared cache instances sessions and limiter, and a store setting naming ratelimit
- **WHEN** the app starts and a handler asks for a limiter
- **THEN** startup fails with `ErrUndeclared`, naming limiter and sessions

#### Scenario: A store key in the config fails at load

- **WHEN** the `ratelimit` section holds `store: limiter`
- **THEN** loading the config fails, reporting the unknown key
