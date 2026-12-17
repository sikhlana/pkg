# Spec Delta

## MODIFIED Requirements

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
