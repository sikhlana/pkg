# Spec Delta

## ADDED Requirements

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
