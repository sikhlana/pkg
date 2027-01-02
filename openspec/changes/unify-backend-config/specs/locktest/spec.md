# locktest Specification Delta

## REMOVED Requirements

### Requirement: The conformance suite proves a store's contract

**Reason**: lock's in-process store is called memory, which one of its scenarios names.

**Migration**: None. The suite's cases are as they were, under "The conformance suite proves a store keeps lock's contract".

## MODIFIED Requirements

### Requirement: The fake replaces the app's store

The fake SHALL replace the app's store, whichever its config picks and however many it lists, without the config changing, and
SHALL lock within the process like `memory` until a test changes its behaviour.

#### Scenario: Locks work under the fake

- **WHEN** an app wired with the fake runs a function under a lock
- **THEN** the function runs and the name is free afterwards

#### Scenario: The app's own store is left alone

- **GIVEN** an app listing the redis store, whose config picks it and gives it no address, wired with the fake
- **WHEN** the app starts and runs a function under a lock
- **THEN** the function runs, and no Redis client is built

## ADDED Requirements

### Requirement: The conformance suite proves a store keeps lock's contract

The suite SHALL fail the test, naming the case, unless: a free name is acquired; re-acquiring by its holder succeeds
and resets the TTL; a held name isn't taken by another owner, before or after its holder refreshes it; an expired
lease can be taken; refresh and release by a non-owner change nothing; refresh never takes back an expired lease; a
stale release leaves the new owner holding; racing owners give one winner; names are independent; a cancelled context
returns promptly.

#### Scenario: The memory store passes

- **WHEN** the suite runs against lock's `memory` store
- **THEN** every case passes

#### Scenario: A store whose release ignores the owner fails

- **WHEN** the suite runs against a store that deletes a name on release whoever holds it
- **THEN** the stale-release case fails, naming the case

#### Scenario: A store whose refresh doesn't extend the lease fails

- **WHEN** the suite runs against a store whose refresh reports success but leaves the lease's original expiry
- **THEN** the held-name case fails, naming the case
