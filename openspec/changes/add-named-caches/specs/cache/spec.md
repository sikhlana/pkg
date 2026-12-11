# Spec Delta

## REMOVED Requirements

### Requirement: Stores are registered by name and selected by mode

**Reason**: Stores are now declared as named instances, and the operator names the default instance with `default`
instead of selecting a kind of store with `mode`.

**Migration**: Set `cache.default` where `cache.mode` was. `default: discard` behaves as `mode: discard` did, and
`default: memory` as `mode: memory` with no `memory.max_bytes`: the built-in `memory` instance's budget is fixed at
`DefaultMaxBytes`. A configured `memory.max_bytes` fails to decode once the section is a map: move it to
`cache.memory.<name>.max_bytes` and set `default: <name>`. Move each other store's section under an instance name
(`cache.redis.<name>`) and name it in `default` where it was the mode. Match `ErrUnknownName` where code matched
`ErrUnknownMode`.

## MODIFIED Requirements

### Requirement: Removing values

Forgetting SHALL remove one key. Pulling SHALL return a key's value and remove it. Flushing SHALL remove every value
the cache's instance keeps for this service and no one else's, including values other caches over the same instance
keep.

#### Scenario: A pulled value is gone

- **WHEN** a key is pulled
- **THEN** its value is returned and a second read reports it missing

### Requirement: Store errors reach the caller

An error from the cache's instance SHALL reach the caller of every operation, read-through included, distinct from a
miss, and SHALL never be treated as a miss. The one exception: when a read-through's loader succeeds but storing its
result fails, the caller SHALL get the loaded value without an error, and the failure SHALL be counted.

#### Scenario: A failing store fails the read

- **WHEN** the store fails a get and a key is read
- **THEN** the read returns the store's error, not a miss

#### Scenario: A failed write after a load still returns the value

- **WHEN** a read-through misses, its loader succeeds and the store fails the write
- **THEN** the caller gets the loader's value without an error, the call's outcome stays a miss, and the failure is
  counted on `cache.write_failures`

### Requirement: The memory store keeps values within a byte budget

An instance named `memory` SHALL always be registered, with the default byte budget, and each entry of the `memory`
section SHALL be a further memory instance with the budget it sets. Each SHALL keep values in the process's memory
within its budget, evicting values when the budget is full, and SHALL run nothing in the background. A negative
budget SHALL fail startup when the instance opens, reported under its section.

#### Scenario: A full budget evicts

- **WHEN** a memory instance's budget is 1 KiB and 100 values of 100 bytes are stored
- **THEN** fewer than 100 remain and each that remains reads back intact

#### Scenario: The built-in memory instance needs no section

- **WHEN** `default` is `memory` and the `memory` section is empty
- **THEN** the default cache keeps values in the process within the default budget

### Requirement: The discard store keeps nothing

A store named `discard` SHALL always be registered. Every read SHALL miss, every write and removal SHALL succeed
without keeping anything, and adding and incrementing-or-adding SHALL report success.

#### Scenario: A stored value is never read back

- **WHEN** `default` is `discard` and a value is stored and read back
- **THEN** the read reports it missing

## ADDED Requirements

### Requirement: Stores are declared as named instances

Each store driver's section SHALL hold any number of instances, each named by its key, beside the built-in `memory`
and `discard`. Names SHALL be matched ignoring case, since the config loader lowercases section keys, and SHALL be
unique across drivers; a name declared twice, the built-in names included, or one holding a character other than a
letter, digit, `-`, `_` or `.`, SHALL fail startup.

#### Scenario: Two instances of one driver

- **GIVEN** two memory instances declared under different names
- **WHEN** a value is stored through the cache over one of them
- **THEN** the cache over the other doesn't read it

#### Scenario: A name declared twice fails startup

- **WHEN** a memory instance and a redis instance are declared under the same name
- **THEN** startup fails with `ErrDuplicateStore`

#### Scenario: A name matches whatever its case

- **WHEN** the instance `limiter` is declared and `default` is `Limiter`
- **THEN** the default cache uses the instance `limiter`

### Requirement: The default names the app's default cache

The operator's `default` SHALL name the instance the app's default cache uses. An unset `default`, or one naming no
declared instance, SHALL fail startup, the latter with `ErrUnknownName` naming the declared instances, even when
nothing uses the default cache. Checking it SHALL open nothing: the default instance opens only when something uses
the default cache.

#### Scenario: An unknown default fails startup

- **WHEN** `default` names no declared instance
- **THEN** startup fails with `ErrUnknownName`, naming the declared instances

#### Scenario: An unused default is never opened

- **WHEN** `default` names a declared instance and nothing uses the default cache or asks for that instance
- **THEN** the app starts and the instance is never opened

### Requirement: Caches are handed out by instance name

A consumer SHALL be able to ask for a cache over any declared instance by its name. Every request for one name SHALL
return the same cache, and the cache for `default`'s name SHALL be the app's default cache. A name no instance is
declared under SHALL fail with `ErrUnknownName`, naming the declared instances.

#### Scenario: A named cache keeps values in its own instance

- **GIVEN** `default` is `memory` and a consumer asks for the cache named limiter, another memory instance
- **WHEN** the consumer stores a value through the named cache
- **THEN** the value is kept in limiter, and the default cache doesn't read it

#### Scenario: The default's name returns the default cache

- **WHEN** a consumer asks for the cache `default` names
- **THEN** it gets the app's default cache

#### Scenario: An unknown name fails

- **WHEN** a consumer asks for a cache under a name no instance is declared under
- **THEN** the request fails with `ErrUnknownName`, naming the declared instances

### Requirement: A named cache opens and closes with the app

A cache asked for while the app isn't running SHALL open its instance when the app starts and close it when the app
stops, and an unreachable instance SHALL fail startup. An instance no cache asks for SHALL stay unopened and its
section unchecked. Asking for a cache under a new name while the app runs SHALL fail with `ErrStarted`.

#### Scenario: An unused instance is never opened

- **WHEN** the app starts and no cache was asked for over a declared instance
- **THEN** that instance is never opened, and an invalid section under it fails nothing

#### Scenario: Asking while running fails

- **WHEN** a consumer asks for a cache under a new name after the app has started and before it stops
- **THEN** the request fails with `ErrStarted`

### Requirement: A shared instance opens and closes once

An instance SHALL open once and close once however many caches use it, directly or beneath a layer. An instance
beneath a layer SHALL open before the layer and close after it, and every instance SHALL close only once every cache
over it has stopped. When an instance fails to open, those already opened SHALL be closed and startup SHALL fail.

#### Scenario: An instance used directly and beneath a layer opens once

- **GIVEN** `default` names a layered instance over the instance shared, and a consumer asks for the cache named shared
- **WHEN** the app starts and stops
- **THEN** shared opens once, before the layer, and closes once, after it

#### Scenario: A failed open closes what opened

- **GIVEN** two caches are asked for and the second's instance fails to open
- **WHEN** the app starts
- **THEN** startup fails and the first cache's instance is closed

### Requirement: A layer sits on a declared instance

A layered instance SHALL name the instance beneath it, which SHALL be opened first. One naming no declared instance
SHALL fail startup with `ErrUnknownName`, and one naming an instance that is itself layered SHALL fail startup with
`ErrLayeredUnder`.

#### Scenario: A layer over a layer fails startup

- **WHEN** a layered instance the app uses names another layered instance beneath it
- **THEN** startup fails with `ErrLayeredUnder`

#### Scenario: An unknown instance beneath a layer fails startup

- **WHEN** a layered instance the app uses names no declared instance beneath it
- **THEN** startup fails with `ErrUnknownName`, naming the declared instances

### Requirement: Counts and logs carry the instance's name

When telemetry is configured, a cache handed out by name SHALL label its operation and write-failure counts, and its
warn logs, with its instance's name as `cache.store`, so caches over different instances are told apart.

#### Scenario: Two caches count apart

- **GIVEN** a meter provider and caches over two instances
- **WHEN** each cache serves a read
- **THEN** each read is counted with its own instance's name as `cache.store`
