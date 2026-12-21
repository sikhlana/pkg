# httpratelimit Specification

## Purpose

Lets handlers limit how often a client may call their routes, with token-bucket limiters the code declares by name,
whose limits the operator sets, and counts kept in a cache instance, so every replica shares them.

## Requirements

### Requirement: A limiter is a token bucket per key

A limiter SHALL allow up to `burst` requests at once for one key, then one more per `every` interval, refilling at that
rate up to `burst` while the key sends nothing, and SHALL count each key apart from every other.

#### Scenario: A burst, then the rate

- **GIVEN** a limiter with `every: 1s` and `burst: 3`
- **WHEN** one key sends 4 requests at once, then another after a second
- **THEN** the first 3 are allowed, the fourth is refused, and the one a second later is allowed

#### Scenario: Keys are counted apart

- **GIVEN** a limiter with `burst: 1`
- **WHEN** two keys each send one request at once
- **THEN** both are allowed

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

### Requirement: A limit that can't be kept fails startup

A negative `every` or `burst` SHALL fail startup, reported under its key, and so SHALL a limit whose `burst` times
`every` doesn't fit a duration, reported under its entry.

#### Scenario: A negative burst

- **GIVEN** the entry login sets `burst: -1`
- **WHEN** the config is validated
- **THEN** it fails under `limiters.login.burst`

#### Scenario: A refill time too long

- **GIVEN** `default` sets `every: 1h, burst: 10000000`
- **WHEN** the config is validated
- **THEN** it fails under `default`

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

### Requirement: The middleware refuses a request over its limit

A limiter's middleware SHALL pass an allowed request to the handler and answer a refused one with status 429 as a
problem, with a `Retry-After` header giving the whole seconds, rounded up, until the request would be allowed, carried
by the error it returns and written when the router renders it, and `X-RateLimit-Remaining: 0`.

#### Scenario: A refused request

- **WHEN** a key over its limit sends a request
- **THEN** the handler isn't called and the response is 429 problem details with `Retry-After`,
  `X-RateLimit-Limit` and `X-RateLimit-Remaining: 0`

### Requirement: Rate-limit headers come from the deciding bucket

Every response a limiter decides from a bucket SHALL carry `X-RateLimit-Limit`, the burst, and
`X-RateLimit-Remaining`, the whole tokens left, 0 on a refusal. A limiter that decides nothing, for an empty key or on
a cache failure, SHALL set neither, leaving any an outer limiter on the route set.

#### Scenario: An allowed request carries the headers

- **GIVEN** a limiter with `burst: 5`
- **WHEN** a fresh key sends one request
- **THEN** the handler answers it, with `X-RateLimit-Limit: 5` and `X-RateLimit-Remaining: 4`

#### Scenario: A limiter deciding nothing keeps an outer limiter's headers

- **GIVEN** an outer limiter with `burst: 5` keyed by client IP and an inner one whose key is empty
- **WHEN** a request passes both
- **THEN** the response carries `X-RateLimit-Limit: 5` and `X-RateLimit-Remaining: 4`

### Requirement: The key function decides who shares a bucket

The middleware SHALL take the key from the developer's function of the request's context and the request. An empty
key SHALL leave the request unlimited, without touching the cache. The provided client-IP key SHALL resolve the
address through the server's trusted proxies, SHALL treat an IPv4-mapped IPv6 address as its IPv4 address, and SHALL
group IPv6 addresses by their /64.

#### Scenario: An empty key isn't limited

- **WHEN** the key function returns an empty key for a request
- **THEN** the request reaches the handler without rate-limit headers and the cache isn't called

#### Scenario: One IPv6 block shares a bucket

- **GIVEN** the client-IP key and a limiter with `burst: 1`
- **WHEN** 2001:db8::1 and 2001:db8::2 each send one request at once
- **THEN** the second is refused

#### Scenario: IPv4-mapped clients are counted apart

- **GIVEN** the client-IP key and a limiter with `burst: 1`
- **WHEN** ::ffff:203.0.113.7 and ::ffff:198.51.100.9 each send one request at once
- **THEN** both are allowed

### Requirement: A cache failure lets the request through

When the cache fails, the middleware SHALL pass the request to the handler, count the failure, and log it at warn once
per run of failures, never refusing a request because the cache is down.

#### Scenario: A failing cache doesn't refuse

- **WHEN** the cache fails every call and a key sends more than its burst
- **THEN** every request reaches the handler without rate-limit headers and each failure is counted

### Requirement: Persistent contention on one key is refused

When updating a key's bucket keeps losing to concurrent updates of that key, the middleware SHALL retry a bounded
number of times, waiting a short random time between tries, and then refuse the request as over its limit, with
`Retry-After` of `every` rounded up and remaining 0, so flooding one key concurrently can't get requests past it. Up to
32 requests in flight on one key at once SHALL each be decided by the limit alone.

#### Scenario: A flood on one key stays limited

- **GIVEN** a limiter with `every: 1m` and `burst: 5`
- **WHEN** one key sends 200 requests concurrently
- **THEN** at most 5 reach the handler, and the rest are answered 429

#### Scenario: Concurrent requests within the burst are allowed

- **GIVEN** a limiter with `every: 1m` and `burst: 60`
- **WHEN** one key sends 20 requests concurrently
- **THEN** all 20 reach the handler

### Requirement: Decisions are counted by limiter

When a meter provider is configured, every decision SHALL be counted with the limiter's name and its outcome:
allowed, limited, contended (refused after persistent contention), unlimited for an empty key, or error.

#### Scenario: A refusal is counted

- **GIVEN** a meter provider and the limiter login
- **WHEN** a request through login is refused
- **THEN** one decision is counted with limiter login and outcome limited

### Requirement: A refusal carries its Retry-After wherever it's rendered

The error a refusal returns SHALL carry its `Retry-After` header itself, in whole seconds rounded up, at least 1, so a
router rendering it writes the header whether the middleware or other code returned it.

#### Scenario: A refusal returned by a handler

- **GIVEN** a handler that checks a limiter with `Allow` and returns a limited error carrying a retry delay of 2.5
  seconds
- **WHEN** a router renders it
- **THEN** the response is 429 problem details with `Retry-After: 3`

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
