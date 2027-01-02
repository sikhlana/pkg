# fxwiring Specification Delta

## ADDED Requirements

### Requirement: An app's config is taken in one call

A module SHALL be able to take its operator config from a constructor the app gives, which may take anything from the graph, in
one call. A constructor that returns any type but the module's own config, or whose sections aren't a struct, SHALL fail startup with
`ErrInvalidBuild`, naming the module and the type. One whose own inputs nothing provides SHALL fail
startup, rather than count as an app that gave no config.

#### Scenario: A config built from the graph

- **WHEN** an app's constructor takes the app's loaded config and returns the module's
- **THEN** the module gets that config

#### Scenario: A pointer to the config

- **WHEN** an app's constructor returns a pointer to the module's config
- **THEN** startup fails with `ErrInvalidBuild`, naming the module and the pointer's type

#### Scenario: A struct that embeds the config

- **GIVEN** a module whose config is a struct, and an app's struct that embeds it beside a section of its own
- **WHEN** the app's constructor returns that struct
- **THEN** startup fails with `ErrInvalidBuild`, naming the module and the app's type

#### Scenario: Sections that aren't a struct

- **WHEN** an app's constructor returns the module's config over a map of sections
- **THEN** startup fails with `ErrInvalidBuild`, naming the module and the sections' type

#### Scenario: A missing input

- **GIVEN** an app's constructor that takes a type nothing provides
- **WHEN** the app starts
- **THEN** startup fails with fx's error, naming the type

#### Scenario: No config given

- **WHEN** an app lists the module and gives no config
- **THEN** the module is built as if the config were empty

### Requirement: A module with one instance registers factories that take no name

A module an app has one of SHALL be able to register what it runs on through factories that take a section and no name. Each
SHALL be checked against the app's sections as any other is, and get the section under the name it's registered under, or a zero
one. A constructor whose factory takes a name and a section SHALL fail startup with `ErrInvalidBuild`.

#### Scenario: A factory that takes its section alone

- **GIVEN** a module with one instance, and a factory registered as redis that takes a redis section
- **WHEN** the module's config picks redis
- **THEN** the factory gets the app's redis section

#### Scenario: A factory that wants a name

- **GIVEN** a module with one instance
- **WHEN** a constructor is registered whose factory takes a name and a section
- **THEN** startup fails with `ErrInvalidBuild`, naming the module, the name it's registered under and the type

## MODIFIED Requirements

### Requirement: A choice resolves among declared names

Resolving a choice, such as the one `store` or `backend` gives, SHALL fail with an error matching the nothing-declared sentinel when no name was
declared, whatever was chosen. Otherwise it SHALL return the chosen name when declared and the only declared name when
none was chosen, and fail with the choice-required sentinel when none was chosen among several, or the undeclared-name
sentinel when the chosen name wasn't declared, each naming the config key and the declared names.

#### Scenario: One declared, none chosen

- **GIVEN** the only declared backend is `redis`
- **WHEN** `backend` is unset
- **THEN** the choice resolves to `redis`

#### Scenario: Several declared, none chosen

- **GIVEN** the declared backends are `local` and `redis`
- **WHEN** `backend` is unset
- **THEN** resolving fails with the choice-required sentinel, naming `backend`, `local` and `redis`

#### Scenario: Nothing declared

- **WHEN** no backend was declared and `backend` is `redis`
- **THEN** resolving fails with the nothing-declared sentinel, naming `backend`

#### Scenario: An undeclared choice

- **GIVEN** the only declared backend is `redis`
- **WHEN** `backend` is `local`
- **THEN** resolving fails with the undeclared-name sentinel, naming `backend` and `redis`
