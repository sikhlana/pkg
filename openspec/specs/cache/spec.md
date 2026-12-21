# cache Specification

## Purpose

Lets a service keep values by key for a lifetime, read them back as typed values, compute them on a miss, and count
with them, on instances the code declares by name, each on a store the operator chooses among those the code lists
unless the code pins it, as a tiered instance's is, a cache per instance.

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

### Requirement: The discard store keeps nothing

A store named `discard` SHALL be available when the developer lists it. On an instance whose store resolves to
discard, every read SHALL miss, every write and removal SHALL succeed without keeping anything, and adding and
incrementing-or-adding SHALL report success.

#### Scenario: A stored value is never read back

- **WHEN** an instance's store resolves to discard and a value is stored through the cache over it and read back
- **THEN** the read reports it missing

### Requirement: The default names the app's default cache

The developer's default SHALL name the instance the app's default cache uses, resolved like a mode among the declared
instances: unset, the only one; with several, it's required, and startup fails with `ErrChoiceRequired`; naming none
of them, startup fails with `ErrUndeclared`, naming them; with none declared, with `ErrNothingDeclared`. It SHALL be
resolved even when nothing uses the default cache, opening nothing: the default instance opens only when something
uses the default cache.

#### Scenario: The only instance is the default

- **GIVEN** the declared instance sessions, the only one, and no default set
- **WHEN** a consumer uses the default cache
- **THEN** it's the cache over sessions

#### Scenario: Several instances need a default

- **GIVEN** the declared instances sessions and limiter and no default set
- **WHEN** the app starts
- **THEN** startup fails with `ErrChoiceRequired`, naming the declared instances

#### Scenario: No instance declared fails startup

- **GIVEN** an app that lists cache's Module and declares no instance
- **WHEN** the app starts
- **THEN** startup fails with `ErrNothingDeclared`, naming cache

#### Scenario: An unknown default fails startup

- **WHEN** the default names no declared instance
- **THEN** startup fails with `ErrUndeclared`, naming the declared instances

#### Scenario: An unused default is never opened

- **WHEN** the default names a declared instance and nothing uses the default cache or asks for that instance
- **THEN** the app starts and the instance is never opened

### Requirement: Caches are handed out by instance name

A consumer SHALL be able to ask for a cache over any declared instance by its name, matched exactly. Every request for
one name SHALL return the same cache, and the cache for the default's name SHALL be the app's default cache. A name
that breaks the name rule SHALL fail with `ErrInvalidName` before its declaration is checked, and a name no instance is
declared under SHALL fail with `ErrUndeclared`, naming the declared instances.

#### Scenario: A named cache keeps values in its own instance

- **GIVEN** the default is sessions, a memory instance, and a consumer asks for the cache named limiter, another memory
  instance
- **WHEN** the consumer stores a value through the named cache
- **THEN** the value is kept in limiter, and the default cache doesn't read it

#### Scenario: The default's name returns the default cache

- **WHEN** a consumer asks for the cache the default names
- **THEN** it gets the app's default cache

#### Scenario: An unknown name fails

- **WHEN** a consumer asks for a cache under a name no instance is declared under
- **THEN** the request fails with `ErrUndeclared`, naming the declared instances

#### Scenario: A malformed name fails on its form

- **GIVEN** the declared instance limiter
- **WHEN** a consumer asks for the cache named `Limiter`, or `limiter.v2`
- **THEN** the request fails with `ErrInvalidName`, not `ErrUndeclared`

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

- **GIVEN** the default is a layered instance over the instance shared, and a consumer asks for the cache named shared
- **WHEN** the app starts and stops
- **THEN** shared opens once, before the layer, and closes once, after it

#### Scenario: A failed open closes what opened

- **GIVEN** two caches are asked for and the second's instance fails to open
- **WHEN** the app starts
- **THEN** startup fails and the first cache's instance is closed

### Requirement: A layer sits on a declared instance

A layered instance SHALL name the instance beneath it, which SHALL be opened first. One naming no declared instance
SHALL fail startup with `ErrUndeclared`, naming the declared instances, and one naming an instance that is itself
layered SHALL fail startup with `ErrLayeredUnder`.

#### Scenario: A layer over a layer fails startup

- **WHEN** a layered instance the app uses names another layered instance beneath it
- **THEN** startup fails with `ErrLayeredUnder`

#### Scenario: An unknown instance beneath a layer fails startup

- **WHEN** a layered instance the app uses names no declared instance beneath it
- **THEN** startup fails with `ErrUndeclared`, naming the declared instances

### Requirement: Counts and logs carry the instance's name

When telemetry is configured, a cache handed out by name SHALL label its operation and write-failure counts, and its
warn logs, with its instance's name as `cache.instance`, so caches over different instances are told apart.

#### Scenario: Two caches count apart

- **GIVEN** a meter provider and caches over two instances
- **WHEN** each cache serves a read
- **THEN** each read is counted with its own instance's name as `cache.instance`

### Requirement: Update changes a value atomically

Updating a key SHALL hand a function the key's value, remaining lifetime and whether it holds one, and SHALL store
what the function returns only if the key is unchanged since the read, otherwise reading and calling it again, then
failing with `ErrContended`, storing nothing. Declining to write, or removing a missing key, SHALL write nothing.

#### Scenario: Concurrent updates lose nothing

- **WHEN** 50 goroutines each update one key by reading a number and storing it plus one, retrying on `ErrContended`
- **THEN** the key holds 50

#### Scenario: The function sees the remaining lifetime

- **GIVEN** a key stored with a lifetime of 10 seconds, 4 seconds ago
- **WHEN** it's updated
- **THEN** the function sees about 6 seconds left, and the lifetime it returns replaces it

#### Scenario: Declining to write changes nothing

- **WHEN** the function declines to write
- **THEN** the key keeps its value and lifetime, and the update reports nothing written

#### Scenario: Removing a missing key writes nothing

- **GIVEN** a key that holds nothing
- **WHEN** it's updated with a function returning a lifetime of zero
- **THEN** the update reports nothing written

### Requirement: Update reads beneath a layer

On a layered instance, updating SHALL read the value and lifetime from the instance beneath and SHALL still write
through the layer, so a copy the layer keeps, which may be stale, never decides what the function sees.

#### Scenario: A stale copy doesn't decide the update

- **GIVEN** a layered instance whose layer still holds an old value for a key the instance beneath has since changed
- **WHEN** the key is updated through the layer
- **THEN** the function sees the newer value, and its write succeeds

#### Scenario: A copy's lifetime doesn't decide the update

- **GIVEN** a layered instance whose layer reports 1 second left on its copy of a key stored beneath for 10 seconds
- **WHEN** the key is updated through the layer
- **THEN** the function sees about 10 seconds left

### Requirement: A layer reports what the store beneath holds

A layered store SHALL report the keys, values and lifetimes the instance beneath holds, apart from copies it keeps that
are stale until it drops them.

#### Scenario: A layer reads back what's beneath

- **GIVEN** a layered instance over an instance holding a key for 10 seconds, with no write to the key since
- **WHEN** the key is read through the layer
- **THEN** it returns the value beneath, with about 10 seconds left

### Requirement: Stores are listed by the developer

cache SHALL register no store of its own accord. The memory and discard stores SHALL each be available only when the
developer lists it, and any other store only when the developer lists the module that registers it. A store name
registered twice SHALL fail startup with `ErrDuplicateStore`.

#### Scenario: Upgrading without a store fails startup

- **GIVEN** an app that lists cache's Module and declares the instance sessions, but lists no store
- **WHEN** the app starts
- **THEN** startup fails with `ErrNothingDeclared`, naming cache

#### Scenario: Discard is there only when listed

- **GIVEN** an app that lists only the memory store and declares the instance sessions
- **WHEN** sessions' `store` is `discard`
- **THEN** startup fails with `ErrUndeclared`, naming memory as the only store listed

#### Scenario: A store registered twice fails startup

- **WHEN** two stores are registered under the name memory
- **THEN** startup fails with `ErrDuplicateStore`, naming memory

### Requirement: Instances are declared in code

Every cache instance SHALL be declared by the developer, by name, whether plainly or through a store module's own
declaration, such as a tiered layer's. A name SHALL hold only lowercase letters, digits, `-` and `_`, and SHALL be
matched exactly; any other name SHALL fail startup with `ErrInvalidName`, naming cache and the name, and a name
declared twice SHALL fail startup with `ErrDuplicateInstance`.

#### Scenario: Two instances over one store keep values apart

- **GIVEN** the memory store and the declared instances sessions and limiter, each resolving to it
- **WHEN** a value is stored through the cache over sessions
- **THEN** the cache over limiter doesn't read it

#### Scenario: A name with a capital fails startup

- **WHEN** the developer declares the instance `Sessions`
- **THEN** startup fails with `ErrInvalidName`, naming cache and the name

#### Scenario: A name declared twice fails startup

- **WHEN** the instance sessions is declared plainly and again as a tiered layer
- **THEN** startup fails with `ErrDuplicateInstance`, naming sessions

### Requirement: The cache section names only declared instances

Each key under the cache section SHALL name a declared instance and hold that instance's config. A key naming no
declared instance SHALL fail startup with `ErrUndeclared`, naming the key and the declared instances, before anything
opens. A declared instance with no entry SHALL behave as one whose entry is empty.

#### Scenario: An unknown instance key fails startup

- **GIVEN** the declared instances sessions and limiter
- **WHEN** the cache section holds an entry under sesions
- **THEN** startup fails with `ErrUndeclared`, naming the entry sesions and the declared limiter and sessions, and no
  instance opens

#### Scenario: An instance with no entry uses its store's defaults

- **GIVEN** an app that lists only the memory store and declares the instance sessions
- **WHEN** the cache section holds nothing and a value is stored through the cache over sessions
- **THEN** the value reads back, kept in the process within the default budget

#### Scenario: A leftover default key fails at load

- **WHEN** the cache section still holds `default: sessions`
- **THEN** loading the config fails, since `default` holds no instance's config

### Requirement: Each instance's store resolves among the listed stores

An instance not pinned to a store SHALL resolve its `store` among the listed stores, leaving out every store
registered to serve only pinned instances: unset, the only one; with several, it's required, and startup fails with
`ErrChoiceRequired`; naming none of them, startup fails with `ErrUndeclared`; with none listed, with
`ErrNothingDeclared`. Each error SHALL name the instance's `store` key and the stores. Every declared instance SHALL
resolve at startup, whether or not a cache uses it.

#### Scenario: One store needs no choice

- **GIVEN** an app that lists only the memory store, and the instance sessions whose entry leaves `store` unset
- **WHEN** a value is stored through the cache over sessions
- **THEN** it's kept in the process's memory

#### Scenario: Several stores need a choice

- **GIVEN** an app that lists the memory store and rediscache's Module
- **WHEN** the instance sessions leaves `store` unset
- **THEN** startup fails with `ErrChoiceRequired`, naming sessions' `store` key, memory and redis

#### Scenario: A store not listed fails startup

- **GIVEN** an app that lists only the memory store
- **WHEN** the instance sessions has `store: redis`
- **THEN** startup fails with `ErrUndeclared`, naming sessions' `store` key and memory

#### Scenario: An unused instance still resolves

- **GIVEN** an app that lists the memory store and rediscache's Module, and an instance no cache uses that leaves
  `store` unset
- **WHEN** the app starts
- **THEN** startup fails with `ErrChoiceRequired`, and nothing opens

#### Scenario: A store serving only pinned instances isn't a choice

- **GIVEN** an app that lists the memory store and a store registered to serve only pinned instances, and the
  instance limiter declared plainly
- **WHEN** limiter leaves `store` unset
- **THEN** limiter resolves to memory

### Requirement: An instance can be pinned to a store

An instance MAY be declared pinned to a store, and SHALL then use that store whatever other stores are listed, with no
`store` needed in its entry. A `store` naming the pinned store SHALL be accepted, and one naming any other store SHALL
fail startup with `ErrPinnedStore`, naming the instance, the store given and the pinned store. A store registered to
serve only pinned instances SHALL serve no other instance.

#### Scenario: A pinned instance needs no store key

- **GIVEN** an app that lists the memory store and rediscache's Module, and the instance hot pinned to a store
  registered to serve only pinned instances
- **WHEN** hot's entry leaves `store` unset
- **THEN** hot uses its pinned store

#### Scenario: A pinned instance given another store fails startup

- **GIVEN** the instance hot pinned to the tiered store
- **WHEN** hot's entry has `store: redis`
- **THEN** startup fails with `ErrPinnedStore`, naming hot, redis and tiered

### Requirement: Every instance's store is built at startup

Every declared instance's store SHALL be built at startup, from its entry's section for that store, whether or not a
cache uses the instance, and building it SHALL open nothing. A failure building one, or a store's check across the
instances it serves, SHALL fail startup before any instance opens.

#### Scenario: A failure building an unused instance fails startup

- **GIVEN** a store whose build fails for an instance no cache uses
- **WHEN** the app starts
- **THEN** startup fails and no instance opens

### Requirement: Only the chosen store's section is checked

An instance's entry MAY hold a section for each store the app's cache config names, keyed by the store's name. Only
the section of the store the instance resolves to SHALL be checked, when the instance opens; other stores' sections
SHALL be left unchecked, so environments can differ by `store` alone. A section under a store name the app's cache
config doesn't name SHALL fail at load as an unknown key.

#### Scenario: An unchosen, incomplete section fails nothing

- **GIVEN** the instance sessions resolving to memory, whose entry also holds a `redis` section with no `key_prefix`
- **WHEN** the app starts and uses the cache over sessions
- **THEN** startup succeeds and no Redis client is built

#### Scenario: Environments differ by store alone

- **GIVEN** two configs for one app listing the memory store and rediscache's Module, alike but for sessions' `store`,
  `memory` in one and `redis` in the other, each with the same `redis` section
- **WHEN** the app starts on each and stores a value through the cache over sessions
- **THEN** the first keeps the value in the process and the second in Redis

#### Scenario: A section for a store the config doesn't name fails at load

- **GIVEN** an app whose cache config names only the `redis` section beside cache's own `memory`
- **WHEN** an instance's entry holds a `tiered` section
- **THEN** loading the config fails, reporting the unknown key

### Requirement: The app's store sections match the registered stores

Each store section the app's cache config names SHALL be keyed by a registered store's name and typed as that store's
section. A section naming no registered store SHALL fail startup with `ErrUndeclared`, naming the field and the
registered stores, and one of another type SHALL fail startup with `ErrInvalidBuild`, naming both types. A registered
store the app's cache config names no section for SHALL build its instances from zero sections.

#### Scenario: A section for no registered store fails startup

- **GIVEN** an app whose cache config names a `redis` section, and rediscache's Module isn't listed
- **WHEN** the app starts
- **THEN** startup fails with `ErrUndeclared`, naming the `redis` field and the registered stores

#### Scenario: A section of the wrong type fails startup

- **GIVEN** an app listing rediscache's Module whose cache config names a `redis` section of cachetiered's section type
- **WHEN** the app starts
- **THEN** startup fails with `ErrInvalidBuild`, naming both types

#### Scenario: A store with no section builds from zero sections

- **GIVEN** an app listing a store its cache config names no section for, and an instance resolving to that store
- **WHEN** the app starts
- **THEN** startup succeeds, and the store builds the instance from a zero section

### Requirement: Each memory instance keeps values within a byte budget

Each instance whose store resolves to memory SHALL keep values in the process's memory within the byte budget its
entry's `memory.max_size` sets, a size as configsize decodes it, or the default budget when it's unset, evicting
values when the budget is full, and SHALL run nothing in the background. A negative budget SHALL fail startup when the
instance opens, reported under its section.

#### Scenario: A full budget evicts

- **WHEN** a memory instance's budget is 1 KiB and 100 values of 100 bytes are stored
- **THEN** fewer than 100 remain and each that remains reads back intact

#### Scenario: A budget written with a unit

- **WHEN** an instance resolving to memory has a `memory.max_size` of `1KiB`, and 100 values of 100 bytes are stored
  through the cache over it
- **THEN** fewer than 100 remain and each that remains reads back intact

#### Scenario: A memory instance needs no section

- **WHEN** an instance resolves to memory and its entry holds no `memory` section
- **THEN** the cache over it keeps values in the process within the default budget

### Requirement: A double can replace the default cache's instance

The default cache SHALL be built over the resolved default as cache provides it: the default's name, with no store
of its own, meaning the declared instance's. A replacement holding a store of its own, as a test double gives, SHALL
make the default cache use that store under the replacement's name without declaring it; the declared instances, the
default's resolution and every cache asked for by name SHALL stay as they were, and the replacement's name SHALL fail
like any undeclared name.

#### Scenario: A replaced default keeps named caches real

- **GIVEN** the default resolving to sessions, and the resolved default replaced with an undeclared instance fake on a
  store of its own
- **WHEN** a value is stored through the default cache
- **THEN** it's kept in fake's store, and the cache named sessions doesn't read it

#### Scenario: A double changes the resolved value's store

- **GIVEN** the default resolving to sessions, and a double that sets a store of its own on the value it's given
- **WHEN** a value is stored through the default cache
- **THEN** it's kept in the double's store, and the cache named sessions doesn't read it

#### Scenario: A replacement leaves the default's resolution alone

- **GIVEN** the declared instance sessions, the only one, no default set, and the resolved default replaced with an
  undeclared instance fake
- **WHEN** the app starts
- **THEN** startup succeeds and the default cache uses fake

#### Scenario: The replacement's name isn't declared

- **GIVEN** the resolved default replaced with an undeclared instance fake
- **WHEN** a consumer asks for the cache named fake
- **THEN** the request fails with `ErrUndeclared`, naming the declared instances
