# cache Specification

## Purpose

Lets a service keep values by key for a lifetime, read them back as typed values, compute them on a miss, and count
with them, on a storage connector the operator selects from those the app registers.

## Requirements

### Requirement: A value lives for its lifetime

A value stored with a lifetime SHALL be readable until that lifetime passes and SHALL read as missing afterwards.
Every stored value SHALL have a lifetime; a lifetime of zero or less SHALL store nothing.

#### Scenario: A value expires

- **WHEN** a value is stored for 50 milliseconds and read after 100 milliseconds
- **THEN** the read reports it missing, without an error

#### Scenario: A non-positive lifetime stores nothing

- **WHEN** a value is stored with a lifetime of zero
- **THEN** a read of its key reports it missing

### Requirement: Keys are checked before any store call

A key SHALL be non-empty, at most 1024 bytes, and free of `#`; any other key SHALL fail with `ErrInvalidKey` without
reaching the store.

#### Scenario: A key with a reserved character is refused

- **WHEN** a value is stored under the key `report#fresh`
- **THEN** the call fails with `ErrInvalidKey` and nothing is stored

### Requirement: Values are read back as the type asked for

A stored value SHALL be encoded as JSON and decoded into the type a read asks for. A plain read SHALL report a missing
key as missing without an error, and SHALL return an error when the value doesn't decode as the type asked for.

#### Scenario: A struct round-trips

- **WHEN** a struct is stored and read back as the same struct type
- **THEN** the read returns an equal struct

#### Scenario: A value of another shape is an error

- **WHEN** a string is stored and read back as an integer
- **THEN** the read returns an error, not a miss

### Requirement: Remember computes a missing value

Reading through with a loader SHALL return the stored value when there is one, and otherwise call the loader and store
its result for the lifetime given. A loader's error SHALL reach the caller with nothing stored. A stored value that
doesn't decode as the type asked for SHALL count as missing.

#### Scenario: A hit doesn't call the loader

- **WHEN** a key holds a value and it's read through with a loader
- **THEN** the stored value is returned and the loader isn't called

#### Scenario: A loader error stores nothing

- **WHEN** a read-through's loader fails
- **THEN** the caller gets the loader's error and the key stays missing

### Requirement: Concurrent misses share one load

Concurrent misses of one key in one process SHALL call the loader once and share its result. One caller giving up
SHALL not fail the others, and the load SHALL be cancelled once every caller waiting on it has given up. A flexible
read's background refresh SHALL count as waiting until it ends, so callers giving up never cancel it.

#### Scenario: Concurrent misses share one load

- **WHEN** ten goroutines read through one missing key at once
- **THEN** the loader is called once and all ten get its result

#### Scenario: A cancelled caller doesn't fail the others

- **WHEN** two callers read through one missing key at once and the first caller's context is cancelled mid-load
- **THEN** the first gets its context's error and the second gets the loader's result

#### Scenario: A load nobody waits for is cancelled

- **WHEN** every caller reading through one missing key gives up while the loader runs
- **THEN** the loader's context is cancelled

### Requirement: Flexible serves a stale value while refreshing it

A flexible read SHALL take a fresh window and a longer total lifetime. Within the fresh window it SHALL return the
stored value. After it and within the lifetime it SHALL return the stored value at once and start one background
refresh across the service's replicas, which replaces the value when the loader succeeds and keeps it otherwise. After
the lifetime it SHALL behave as a read-through. A fresh window not between zero and the lifetime SHALL fail with
`ErrInvalidLifetime`.

#### Scenario: A stale value is served while it refreshes

- **WHEN** a value is past its fresh window but within its lifetime, and it's read flexibly
- **THEN** the stale value is returned at once, and a later read returns the loader's new value

#### Scenario: A failed refresh keeps the stale value

- **WHEN** the background refresh's loader fails
- **THEN** reads keep returning the stale value until its lifetime ends

### Requirement: Background refreshes end with the app

A background refresh SHALL not be cancelled by the end of the request that started it, SHALL be bounded in time, and
SHALL be cancelled and waited for when the app stops.

#### Scenario: Stopping the app waits for a refresh

- **WHEN** the app stops while a background refresh's loader is running
- **THEN** the loader's context is cancelled and stopping returns only once the refresh has ended

### Requirement: Add stores only when the key is missing

Adding SHALL store a value only when its key holds no value, deciding and writing in one atomic step, and SHALL report
whether it stored the value.

#### Scenario: Racing adds give one winner

- **WHEN** ten goroutines add different values under one missing key at once
- **THEN** exactly one reports storing its value, and the key holds that value

### Requirement: Counters change atomically

Incrementing SHALL add an amount, which may be negative, to an integer counter in one atomic step, return its new
value and keep its lifetime, and SHALL report a missing key as missing without creating it. Incrementing or adding
SHALL create a missing counter with the amount and a lifetime. A counter SHALL read back as an integer. Incrementing
a value that isn't an integer SHALL fail with `ErrNotInteger`, and one that would overflow with `ErrOverflow`, each
changing nothing.

#### Scenario: Concurrent increments lose nothing

- **WHEN** a counter is created at 0 and a hundred goroutines each increment it by 1
- **THEN** it reads 100

#### Scenario: Incrementing a string fails

- **WHEN** a string is stored and its key is incremented
- **THEN** the call fails with `ErrNotInteger` and the string is unchanged

#### Scenario: Incrementing a missing key creates nothing

- **WHEN** a missing key is incremented
- **THEN** it's reported missing and the key stays missing

### Requirement: A counter is a decimal integer in canonical form

An integer, for incrementing, SHALL be a decimal in canonical form: an optional `-`, then `0` alone or digits not
starting with `0`, with no `+` and no spaces. Incrementing any other value SHALL fail with `ErrNotInteger`, changing
nothing.

#### Scenario: Incrementing a non-canonical integer fails

- **WHEN** the store holds "+5" under a key and the key is incremented
- **THEN** the call fails with `ErrNotInteger` and the value is unchanged

### Requirement: Touch renews a lifetime without rewriting the value

Touching SHALL give a key that holds a value a new lifetime, keep its value, and report whether there was a value to
touch. A touch or pull that keeps losing to concurrent writes SHALL fail with `ErrContended` rather than report a
held key missing.

#### Scenario: A touched value outlives its first lifetime

- **WHEN** a value stored for 100 milliseconds is touched for a minute and read after 200 milliseconds
- **THEN** the read returns the value

### Requirement: Removing values

Forgetting SHALL remove one key. Pulling SHALL return a key's value and remove it. Flushing SHALL remove every value
the selected store keeps for this service and no one else's.

#### Scenario: A pulled value is gone

- **WHEN** a key is pulled
- **THEN** its value is returned and a second read reports it missing

### Requirement: Store errors reach the caller

An error from the selected store SHALL reach the caller of every operation, read-through included, distinct from a
miss, and SHALL never be treated as a miss. The one exception: when a read-through's loader succeeds but storing its
result fails, the caller SHALL get the loaded value without an error, and the failure SHALL be counted.

#### Scenario: A failing store fails the read

- **WHEN** the store fails a get and a key is read
- **THEN** the read returns the store's error, not a miss

#### Scenario: A failed write after a load still returns the value

- **WHEN** a read-through misses, its loader succeeds and the store fails the write
- **THEN** the caller gets the loader's value without an error, the call's outcome stays a miss, and the failure is
  counted on `cache.write_failures`

### Requirement: Stores are registered by name and selected by mode

The operator's `mode` SHALL select exactly one registered store connector. An unset or unknown mode, two connectors
under one name, or an invalid name SHALL fail startup, naming the registered connectors. The selected connector SHALL
open when the app starts and close when it stops. A connector that layers over another SHALL have the store beneath
it opened first; an unknown store beneath, or one that is itself layered, SHALL fail startup.

#### Scenario: An unknown mode fails startup

- **WHEN** `mode` names no registered connector
- **THEN** startup fails, naming the registered connectors

#### Scenario: A layer over a layer fails startup

- **WHEN** the selected connector layers over a connector that is itself layered
- **THEN** startup fails with `ErrLayeredUnder`

### Requirement: The memory store keeps values within a byte budget

A connector named `memory` SHALL always be registered. It SHALL keep values in the process's memory within a byte
budget the operator may set, evicting values when the budget is full, and SHALL run nothing in the background.

#### Scenario: A full budget evicts

- **WHEN** the memory store's budget is 1 KiB and 100 values of 100 bytes are stored
- **THEN** fewer than 100 remain and each that remains reads back intact

### Requirement: The discard store keeps nothing

A connector named `discard` SHALL always be registered. Every read SHALL miss, every write and removal SHALL succeed
without keeping anything, and adding and incrementing-or-adding SHALL report success.

#### Scenario: A stored value is never read back

- **WHEN** `mode` is `discard` and a value is stored and read back
- **THEN** the read reports it missing
