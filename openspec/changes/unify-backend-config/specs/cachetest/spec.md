# cachetest Specification Delta

## REMOVED Requirements

### Requirement: The fake replaces the app's store

**Reason**: cache has no default cache left for the fake to back, and a cache asked for by name had no fake.

**Migration**: Name the instance to replace when wiring the fake. What it promises is under "The fake replaces the instance a test
names".

## ADDED Requirements

### Requirement: The fake replaces the instance a test names

The fake SHALL back the declared instance a test names, whatever store its config picks or its declaration pins, without the
app's config changing. The other instances SHALL stay as they were. It SHALL keep values in the process like the memory store until
a test changes its behaviour, and SHALL let a test make every store call fail with an error it chooses.

#### Scenario: A failing store reaches the caller

- **WHEN** an app wired with the fake in place of sessions has the fake fail with an error and reads a key through sessions
- **THEN** the read returns an error matching the test's error

#### Scenario: The instance named is faked

- **GIVEN** an app listing rediscache's Module, whose sessions resolves to redis with no address, wired with the fake in place of
  sessions
- **WHEN** the app starts and a value is stored through the cache over sessions
- **THEN** the fake holds it, and no Redis client is built

#### Scenario: Other instances stay real

- **GIVEN** an app listing the memory store, declaring the instances sessions and limiter, and wired with the fake in place of
  sessions
- **WHEN** a value is stored through the cache over limiter
- **THEN** it's kept in limiter's memory store, and the fake doesn't hold it

#### Scenario: Two fakes in one app

- **GIVEN** an app declaring sessions and limiter, each replaced by a fake of its own
- **WHEN** the one in place of limiter is made to fail
- **THEN** reads through limiter fail and reads through sessions don't

#### Scenario: An instance nobody declares

- **WHEN** a test wires the fake in place of an instance the app doesn't declare
- **THEN** startup fails with `ErrUndeclared`, naming the instance and the declared ones
