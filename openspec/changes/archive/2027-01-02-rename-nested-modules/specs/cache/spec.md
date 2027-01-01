# Spec Delta

## MODIFIED Requirements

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

- **GIVEN** an app listing rediscache's Module whose cache config names a `redis` section of tieredcache's section type
- **WHEN** the app starts
- **THEN** startup fails with `ErrInvalidBuild`, naming both types

#### Scenario: A store with no section builds from zero sections

- **GIVEN** an app listing a store its cache config names no section for, and an instance resolving to that store
- **WHEN** the app starts
- **THEN** startup succeeds, and the store builds the instance from a zero section
