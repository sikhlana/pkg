# cachetest Specification

## Purpose

Gives store authors a conformance suite that proves a cache store honours the contract, and gives app tests a fake
store that can fail on demand.

## Requirements

### Requirement: The conformance suite proves a store's contract

The suite SHALL fail the test, naming the case, unless: a stored value reads back with its remaining lifetime; a
missing key reads as missing; a value expires after its lifetime; forget removes one key; flush removes the store's
keys and no one else's; batched reads and writes match single ones when the store offers them; keys are independent; a cancelled
context returns promptly.

#### Scenario: The memory store passes

- **WHEN** the suite runs against cache's `memory` store
- **THEN** every case passes

### Requirement: The conformance suite proves a store's atomic operations

The suite SHALL fail the test, naming the case, unless compare-and-swap writes only when the current value matches,
absent included, deletes when given no value, and racing swaps give one winner; and unless increment is atomic, takes
negative amounts, keeps the lifetime, doesn't create a missing key and refuses a non-integer.

#### Scenario: A store whose compare-and-swap ignores the old value fails

- **WHEN** the suite runs against a store whose compare-and-swap writes whatever the current value is
- **THEN** the compare-and-swap case fails, naming the case

### Requirement: The suite runs isolated and tolerates slow stores

The suite SHALL open the store it's given, over a fresh memory store when it layers over another, close the
store when the test ends, use fresh random keys in every case, and wait for expiry by polling rather than fixed
sleeps, so it can share a store with other tests and pass against a store that adds latency.

#### Scenario: A store adding latency passes

- **WHEN** the suite runs against a store that adds 20 milliseconds to every call and otherwise meets the contract
- **THEN** every case passes

### Requirement: Each opened store flushes only its own keys

Each call of the caller's open SHALL return a store whose flush removes only its own keys, and the flush case SHALL
check that a key in another store opened that way survives the flush.

#### Scenario: A store whose flush empties the whole backend fails

- **WHEN** the suite runs against stores over one backend whose flush removes every key in it
- **THEN** the flush case fails, naming the case

### Requirement: The fake replaces the app's store

The fake SHALL back the app's default cache with an undeclared instance of its own, over a store serving only that
instance, without the app's config or settings changing, so the declared instances, how the default resolves, each
instance's store and the caches asked for by name stay as they were. It SHALL keep values in the process like the
memory store until a test changes its behaviour, and SHALL let a test make every store call fail with an error it
chooses.

#### Scenario: A failing store reaches the caller

- **WHEN** an app wired with the fake has the fake fail with an error and reads a key
- **THEN** the read returns an error matching the test's error

#### Scenario: The default the settings name is faked

- **GIVEN** an app declaring the instances sessions and limiter, with the default set to sessions in cache's settings,
  and wired with the fake
- **WHEN** a value is stored through the default cache
- **THEN** the fake holds it

#### Scenario: One instance and no default set

- **GIVEN** an app declaring only the instance sessions, with no default set, and wired with the fake
- **WHEN** the app starts and a value is stored through the default cache
- **THEN** startup succeeds and the fake holds the value

#### Scenario: Caches asked for by name stay real

- **GIVEN** an app listing the memory store, declaring the instance sessions as its default, and wired with the fake
- **WHEN** a value is stored through the cache asked for by the name sessions
- **THEN** it's kept in sessions' memory store, and the fake doesn't hold it

#### Scenario: Wiring the fake leaves other instances' choices alone

- **GIVEN** an app listing only the memory store, with the instance sessions leaving `store` unset, and wired with the
  fake
- **WHEN** the app starts
- **THEN** sessions resolves to memory, with no `store` added to the app's config

### Requirement: The suite proves a closed store opens again

The suite SHALL fail the test, naming the case, unless a store that was opened and closed opens again and works, since
an app reopens the same store each time it starts.

#### Scenario: A store that can't reopen fails

- **WHEN** the suite runs against a store that works once but fails after being closed and opened again
- **THEN** the reopen case fails, naming the case, while storing a value and reading it back on a fresh store passes
