# Spec Delta

## Purpose

Gives the repo's modules one way to wire themselves into fx: checking instance names, building tags, composing named
instances and singletons from their spec or settings, and checking the names operator config gives against the names
code declared.

## ADDED Requirements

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

Wiring the same instance name twice in one module SHALL fail startup, whatever the instance's result is tagged or
converted to.

#### Scenario: A repeated name

- **WHEN** a module wires two instances named `cache`
- **THEN** startup fails

#### Scenario: A repeated name with an untagged result

- **WHEN** a module wires two instances named `cache`, each provided only as an interface
- **THEN** startup fails

### Requirement: A singleton's settings are optional

A singleton module's build constructor SHALL receive the developer's settings when they were supplied, and the zero
settings otherwise, so a zero field means the module's default, whether or not the module has a Config. Settings
supplied twice SHALL fail startup.

#### Scenario: Settings supplied

- **WHEN** an app lists a singleton module and supplies its settings
- **THEN** the module's build receives those settings

#### Scenario: No settings

- **WHEN** an app lists a singleton module without supplying its settings
- **THEN** the module's build receives the zero settings

#### Scenario: Settings supplied twice

- **WHEN** an app supplies a singleton module's settings twice
- **THEN** startup fails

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
