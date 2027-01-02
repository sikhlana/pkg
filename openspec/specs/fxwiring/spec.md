# fxwiring Specification

## Purpose

Gives the repo's modules one way to wire themselves into fx: checking instance names, building tags, composing named
instances and singletons from their spec or settings, and checking the names operator config gives against the names
code declared.

## Requirements

### Requirement: Names are checked

A name fxwiring takes, for an instance or a declaration, SHALL be non-empty and hold only lowercase ASCII letters,
digits, `-` and `_`, so operator config can reach it as a map key; any other SHALL fail startup with an error matching
the invalid-name sentinel that names the module and the name. The sentinel SHALL be one value, so a module re-exporting
it matches the same errors.

#### Scenario: An invalid name

- **WHEN** a module wires instances named `grpc server`, `Orders` and `api.v1`
- **THEN** startup fails with the invalid-name sentinel, naming the module and each name

#### Scenario: A valid name

- **WHEN** a module wires an instance named `orders-v1_2`
- **THEN** the instance is wired

### Requirement: Tags follow the repo's format

The tags fxwiring builds SHALL be `name:"<module>:<purpose>:<name>"` for an instance's result and
`group:"<module>:<purpose>:<name>"` for one instance's group, so a tag a module writes by hand matches the one fxwiring
builds.

#### Scenario: An instance's result tag

- **WHEN** the result tag of the `client` of redisclient's instance `cache` is built
- **THEN** it is `name:"redisclient:client:cache"`

### Requirement: An instance is built from its own spec

Each instance SHALL be built by the module's build constructor from the instance's name and the spec its own
constructor returns, and provided under the result tag or interface the module gives. An instance's spec SHALL be
visible only to that instance's build, so two instances' specs never collide and nothing else can inject one.

#### Scenario: Two instances, two specs

- **WHEN** a module wires instances `a` and `b`, each from a spec constructor returning a different spec
- **THEN** the result injected under `a`'s tag was built from `a`'s name and spec, and `b`'s from `b`'s

#### Scenario: A spec stays private

- **WHEN** a constructor outside the instance's wiring asks for the spec under the instance's own tag
- **THEN** startup fails because nothing provides it there

#### Scenario: Tagged inputs beside the build's own dependencies

- **WHEN** a module's build takes the name, the spec, an input the module tags by the instance's name, and a struct of
  its other dependencies
- **THEN** the instance is built with each of them

### Requirement: A name is wired once

Wiring the same instance name twice in one module SHALL fail startup, whatever kind each is declared under and whatever
the instance's result is tagged or converted to.

#### Scenario: A repeated name

- **WHEN** a module wires two instances named `cache`
- **THEN** startup fails

#### Scenario: A repeated name with an untagged result

- **WHEN** a module wires two instances named `cache`, each provided only as an interface
- **THEN** startup fails

#### Scenario: One name under two kinds

- **WHEN** a module wires an instance named `cache` and another named `cache` declared under a different kind
- **THEN** startup fails

### Requirement: A singleton's settings are optional

A singleton module's build constructor SHALL receive the developer's settings when they were supplied, and the zero
settings otherwise, so a zero field means the module's default, whether or not the module has a Config. Settings
supplied twice SHALL fail startup. Settings of any type but the module's own SHALL fail rather than reach the build as
the zero settings.

#### Scenario: Settings supplied

- **WHEN** an app lists a singleton module and supplies its settings
- **THEN** the module's build receives those settings

#### Scenario: No settings

- **WHEN** an app lists a singleton module without supplying its settings
- **THEN** the module's build receives the zero settings

#### Scenario: Settings supplied twice

- **WHEN** an app supplies a singleton module's settings twice
- **THEN** startup fails

#### Scenario: Settings of another type

- **WHEN** an app provides a singleton module's settings from a constructor returning another package's settings, or a
  pointer to the module's own
- **THEN** wiring fails, naming the module, and the build never receives the zero settings in their place

### Requirement: A build of the wrong shape fails startup

A build that isn't a func of the documented shape returning one value, optionally followed by an error (nil or
variadic included), a spec constructor not returning exactly the spec the build takes, and a names constructor not
returning a string slice SHALL fail startup with an error matching the invalid-build sentinel that names the module,
the instance where there is one, and the types, rather than crashing or failing on a tag the caller never wrote.

#### Scenario: A nil build

- **WHEN** a module wires an instance named `cache` with a nil build
- **THEN** startup fails with the invalid-build sentinel, naming the module and `cache`

#### Scenario: A variadic build

- **WHEN** a module wires an instance whose build takes its last input variadically
- **THEN** startup fails with the invalid-build sentinel

#### Scenario: A nil names constructor

- **WHEN** a module checks operator names with a nil names constructor
- **THEN** startup fails with the invalid-build sentinel, naming the module

#### Scenario: A spec of another type

- **WHEN** a consumer's spec constructor for the instance `cache` returns a pointer to the spec the build takes
- **THEN** startup fails with the invalid-build sentinel, naming the module, `cache` and both types

### Requirement: Operator names must be declared

Every instance's name, and every name a module declares for a kind, SHALL join that module's declared set for the kind,
a repeated declaration counting once. A check over the names operator config gives SHALL fail startup with an error
matching the undeclared-name sentinel for each one no declaration matches exactly, naming the config key the operator
wrote and the declared names, in sorted order.

#### Scenario: An undeclared name

- **GIVEN** a module that declared the queues `orders` and `emails`
- **WHEN** operator config gives entries under `queues.renders` and `queues.audits`
- **THEN** startup fails with the undeclared-name sentinel, naming `queues.audits` then `queues.renders`, and the
  declared `emails` and `orders`

#### Scenario: A name declared twice

- **GIVEN** a module that declared the queue `orders` twice
- **WHEN** operator config gives an entry under `queues.orders`
- **THEN** the check passes

#### Scenario: Instances count as declared

- **GIVEN** a module that wired the instance `cache`
- **WHEN** operator config names the instance `cache`
- **THEN** the check passes

### Requirement: A choice resolves among declared names

Resolving a choice, such as a `mode`, SHALL fail with an error matching the nothing-declared sentinel when no name was
declared, whatever was chosen. Otherwise it SHALL return the chosen name when declared and the only declared name when
none was chosen, and fail with the choice-required sentinel when none was chosen among several, or the undeclared-name
sentinel when the chosen name wasn't declared, each naming the config key and the declared names.

#### Scenario: One declared, none chosen

- **GIVEN** the only declared backend is `redis`
- **WHEN** `mode` is unset
- **THEN** the choice resolves to `redis`

#### Scenario: Several declared, none chosen

- **GIVEN** the declared backends are `local` and `redis`
- **WHEN** `mode` is unset
- **THEN** resolving fails with the choice-required sentinel, naming `mode`, `local` and `redis`

#### Scenario: Nothing declared

- **WHEN** no backend was declared and `mode` is `redis`
- **THEN** resolving fails with the nothing-declared sentinel, naming `mode`

#### Scenario: An undeclared choice

- **GIVEN** the only declared backend is `redis`
- **WHEN** `mode` is `local`
- **THEN** resolving fails with the undeclared-name sentinel, naming `mode` and `redis`

### Requirement: A module's instances are built by registered factories

A module SHALL be able to have what its instances run on, such as a cache's stores, registered through the graph: each under a
name, with a constructor returning a factory that builds one from an instance's name and its config section. The module SHALL
collect them from the group `group:"<module>:<noun>::registered"`. A constructor of any other shape SHALL fail startup with
`ErrInvalidBuild`, and a name registered twice with the module's own sentinel.

#### Scenario: A factory with dependencies

- **WHEN** a constructor takes a value from the graph and returns a factory
- **THEN** every instance that resolves to its name is built by that factory, from its own name and section

#### Scenario: A constructor that returns no factory

- **WHEN** a module's consumer registers a constructor that returns the store itself
- **THEN** startup fails with `ErrInvalidBuild`, naming the module, the name and the type

#### Scenario: A name registered twice

- **WHEN** two factories are registered under one name
- **THEN** startup fails with the module's sentinel, naming the name

### Requirement: Each factory gets the section under its name

An instance's sections SHALL be the fields of the app's own struct, each belonging to the factory its config key names, as
configloader reads that key, squashed structs included. A section that names no registered factory SHALL fail startup with
`ErrUndeclared`, and one of another type than its factory takes with `ErrInvalidBuild`, naming the field. A factory with no
section SHALL get a zero one.

#### Scenario: A squashed struct of sections

- **GIVEN** an app's struct that squashes another, which holds the redis section
- **WHEN** an instance resolves to redis
- **THEN** its factory gets that section

#### Scenario: A section nothing takes

- **WHEN** the app's struct holds a section whose key names no registered factory
- **THEN** startup fails with `ErrUndeclared`, naming the field and the registered names

#### Scenario: A factory the struct doesn't mention

- **WHEN** an instance resolves to a factory the app's struct has no section for
- **THEN** it's built from a zero section
