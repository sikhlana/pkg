# locktest Specification

## Purpose

Gives connector authors a conformance suite that proves a lock connector honours the contract, and gives app tests a
fake that can hold names and fail the store on demand.

## Requirements

### Requirement: The conformance suite proves a connector's contract

The suite SHALL fail the test, naming the case, unless: a free name is acquired; re-acquiring by its holder succeeds
and resets the TTL; a held name isn't taken by another owner, before or after its holder refreshes it; an expired
lease can be taken; refresh and release by a non-owner change nothing; refresh never takes back an expired lease; a
stale release leaves the new owner holding; racing owners give one winner; names are independent; a cancelled context
returns promptly.

#### Scenario: The local connector passes

- **WHEN** the suite runs against lock's `local` connector
- **THEN** every case passes

#### Scenario: A connector whose release ignores the owner fails

- **WHEN** the suite runs against a connector that deletes a name on release whoever holds it
- **THEN** the stale-release case fails, naming the case

#### Scenario: A connector whose refresh doesn't extend the lease fails

- **WHEN** the suite runs against a connector whose refresh reports success but leaves the lease's original expiry
- **THEN** the held-name case fails, naming the case

### Requirement: The suite runs isolated from other users of the store

The suite SHALL open the connector it's given, close the store when the test ends, and use fresh random lock names in
every case, so it can run against a store shared with other tests or in parallel without collisions.

#### Scenario: Two runs against one store

- **WHEN** the suite runs twice in parallel against connectors sharing one store
- **THEN** both runs pass

### Requirement: The suite tolerates slow connectors

Expiry cases SHALL use TTLs of at least a few hundred milliseconds and wait for expiry by polling rather than fixed
sleeps, so a connector whose store adds latency still passes when it meets the contract.

#### Scenario: A connector adding latency passes

- **WHEN** the suite runs against a connector that adds 20 milliseconds to every call and otherwise meets the contract
- **THEN** every case passes

### Requirement: The fake replaces the app's connector

The fake SHALL replace whichever connector the app's mode selects, and SHALL lock within the process like `local`
until a test changes its behaviour.

#### Scenario: Locks work under the fake

- **WHEN** an app wired with the fake runs a function under a lock
- **THEN** the function runs and the name is free afterwards

### Requirement: The fake can hold a name for another owner

A test SHALL be able to mark a name as held by another owner, so every attempt to acquire it reports not acquired
until the test frees it.

#### Scenario: A held name skips a run

- **WHEN** a test marks `nightly` as held and the app runs a function under the lock `nightly`
- **THEN** the function isn't called and the run reports it didn't run

### Requirement: The fake can fail the store

A test SHALL be able to make every acquire, refresh and release fail with an error it chooses, so the app's error
paths can be tested; opening and closing the store keep working, so the app still starts and stops.

#### Scenario: A failing store reaches the caller

- **WHEN** a test makes the store fail with an error and the app acquires a lock
- **THEN** the acquire returns an error matching the test's error
