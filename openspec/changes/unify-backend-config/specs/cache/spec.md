# cache Specification Delta

## REMOVED Requirements

### Requirement: The default names the app's default cache

**Reason**: Every cache is asked for by its instance's name. With a default, declaring a second instance stopped an app from starting
until someone named one.

**Migration**: Ask for the cache by the name the default gave, and drop cache's settings.

### Requirement: Caches are handed out by instance name

**Reason**: It tied a name to the default cache, which is gone.

**Migration**: None beyond the default's. The rest is under "A cache is asked for by its instance's name".

### Requirement: A double can replace the default cache's instance

**Reason**: There's no default to replace.

**Migration**: Replace the instance by name, as "A double can replace an instance's store" says.

## MODIFIED Requirements

### Requirement: A shared instance opens and closes once

An instance SHALL open once and close once however many caches use it, directly or beneath a layer. An instance
beneath a layer SHALL open before the layer and close after it, and every instance SHALL close only once every cache
over it has stopped. When an instance fails to open, those already opened SHALL be closed and startup SHALL fail.

#### Scenario: An instance used directly and beneath a layer opens once

- **GIVEN** a consumer asks for the cache over a layered instance that sits on the instance shared, and another for the cache named
  shared
- **WHEN** the app starts and stops
- **THEN** shared opens once, before the layer, and closes once, after it

#### Scenario: A failed open closes what opened

- **GIVEN** two caches are asked for and the second's instance fails to open
- **WHEN** the app starts
- **THEN** startup fails and the first cache's instance is closed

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

#### Scenario: An app with no instance

- **WHEN** an app lists cache's Module and declares no instance
- **THEN** startup succeeds

### Requirement: Every instance's store is built at startup

Every declared instance's store SHALL be built at startup, from its entry's section for that store, whether or not a
cache uses the instance, and building it SHALL open nothing. One a double replaces SHALL NOT be built. A failure building one, or a
store's check across the instances it serves, SHALL fail startup before any instance opens.

#### Scenario: A failure building an unused instance fails startup

- **GIVEN** a store whose build fails for an instance no cache uses
- **WHEN** the app starts
- **THEN** startup fails and no instance opens

### Requirement: Each instance's store resolves among the listed stores

An instance neither pinned to a store nor replaced by a double SHALL resolve its `store` among the listed stores, leaving out every store
registered to serve only pinned instances: unset, the only one; with several, it's required, and startup fails with
`ErrChoiceRequired`; naming none of them, startup fails with `ErrUndeclared`; with none listed, with
`ErrNothingDeclared`. Each error SHALL name the instance's `store` key and the stores. Every one SHALL resolve at
startup, used or not.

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

## ADDED Requirements

### Requirement: A name can be checked without using its instance

A consumer SHALL be able to check that an instance is declared under a name, failing as asking for its cache would for a malformed or
undeclared one. Checking SHALL hand out no cache and SHALL NOT make the instance open.

#### Scenario: Checking a declared name

- **GIVEN** the declared instance sessions, on a Redis that's down, which nothing asks for
- **WHEN** a consumer checks the name sessions as the app is built
- **THEN** the check passes, and the app starts

#### Scenario: Checking an undeclared name

- **WHEN** a consumer checks a name no instance is declared under
- **THEN** the check fails with `ErrUndeclared`, naming the declared instances

### Requirement: A cache is asked for by its instance's name

A consumer SHALL ask for the cache over a declared instance by the instance's name, matched exactly, and cache SHALL hand out no
unnamed default. Every request for one name SHALL return the same cache. A name that breaks the name rule SHALL fail with `ErrInvalidName` before its declaration is
checked, and a name no instance is declared under SHALL fail with `ErrUndeclared`, naming the declared instances. An instance
nothing asks for SHALL never be opened.

#### Scenario: Each cache keeps values in its own instance

- **GIVEN** two memory instances, sessions and limiter, and a consumer of each
- **WHEN** a value is stored through the cache over limiter
- **THEN** it's kept in limiter, and the cache over sessions doesn't read it

#### Scenario: A second instance changes nothing for the first

- **GIVEN** an app that declares the instance sessions and asks for it
- **WHEN** the instance limiter is declared as well
- **THEN** the app starts with no other change, and sessions works as before

#### Scenario: One name, one cache

- **WHEN** two consumers ask for the cache named sessions
- **THEN** both get the same cache

#### Scenario: An unknown name fails

- **WHEN** a consumer asks for a cache under a name no instance is declared under
- **THEN** the request fails with `ErrUndeclared`, naming the declared instances

#### Scenario: A malformed name fails on its form

- **GIVEN** the declared instance limiter
- **WHEN** a consumer asks for the cache named `Limiter`, or `limiter.v2`
- **THEN** the request fails with `ErrInvalidName`, not `ErrUndeclared`

#### Scenario: An instance nothing asks for

- **GIVEN** the declared instance reports, which resolves to redis, and nothing that asks for it
- **WHEN** the app starts while that Redis is down
- **THEN** startup succeeds

### Requirement: A double can replace an instance's store

A test SHALL be able to put a store of its own in place of a declared instance's, by the instance's name and without changing the
app's config. That instance's choice SHALL then not be resolved, its section not checked and its own store not built, a pinned one
included; the other instances SHALL stay as they were. Replacing an instance nobody declares SHALL fail startup with
`ErrUndeclared`, and replacing one twice with `ErrDuplicateInstance`.

#### Scenario: A replaced instance needs no config

- **GIVEN** an app listing the memory and redis stores, whose sessions leaves `store` unset, and a double in place of sessions
- **WHEN** the app starts and a value is stored through the cache over sessions
- **THEN** startup succeeds and the double holds the value

#### Scenario: The other instances stay real

- **GIVEN** the memory instances sessions and limiter, and a double in place of sessions
- **WHEN** a value is stored through the cache over limiter
- **THEN** it's kept in the process, and the double doesn't hold it

#### Scenario: An instance nobody declares

- **WHEN** a double is put in place of an instance the app doesn't declare
- **THEN** startup fails with `ErrUndeclared`, naming the instance and the declared ones

#### Scenario: One instance replaced twice

- **WHEN** two doubles are put in place of sessions
- **THEN** startup fails with `ErrDuplicateInstance`, naming sessions
