# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: The fake replaces the app's connector`
- TO: `### Requirement: The fake replaces the app's store`

## MODIFIED Requirements

### Requirement: The suite runs isolated from other users of the store

The suite SHALL open the store it's given, close the store when the test ends, and use fresh random lock names in
every case, so it can run against a store shared with other tests or in parallel without collisions.

#### Scenario: Two runs against one store

- **WHEN** the suite runs twice in parallel against two stores over one backing service
- **THEN** both runs pass

### Requirement: The fake replaces the app's store

The fake SHALL replace whichever store the app's mode selects, and SHALL lock within the process like `local`
until a test changes its behaviour.

#### Scenario: Locks work under the fake

- **WHEN** an app wired with the fake runs a function under a lock
- **THEN** the function runs and the name is free afterwards

## REMOVED Requirements

### Requirement: The conformance suite proves a connector's contract

**Reason**: Renamed: the store is no longer called a connector.

**Migration**: The same requirement follows under ADDED with the new wording.

### Requirement: The suite tolerates slow connectors

**Reason**: Renamed: the store is no longer called a connector.

**Migration**: The same requirement follows under ADDED with the new wording.

## ADDED Requirements

### Requirement: The conformance suite proves a store's contract

The suite SHALL fail the test, naming the case, unless: a free name is acquired; re-acquiring by its holder succeeds
and resets the TTL; a held name isn't taken by another owner, before or after its holder refreshes it; an expired
lease can be taken; refresh and release by a non-owner change nothing; refresh never takes back an expired lease; a
stale release leaves the new owner holding; racing owners give one winner; names are independent; a cancelled context
returns promptly.

#### Scenario: The local store passes

- **WHEN** the suite runs against lock's `local` store
- **THEN** every case passes

#### Scenario: A store whose release ignores the owner fails

- **WHEN** the suite runs against a store that deletes a name on release whoever holds it
- **THEN** the stale-release case fails, naming the case

#### Scenario: A store whose refresh doesn't extend the lease fails

- **WHEN** the suite runs against a store whose refresh reports success but leaves the lease's original expiry
- **THEN** the held-name case fails, naming the case

### Requirement: The suite tolerates slow stores

Expiry cases SHALL use TTLs of at least a few hundred milliseconds and wait for expiry by polling rather than fixed
sleeps, so a store that adds latency still passes when it meets the contract.

#### Scenario: A store adding latency passes

- **WHEN** the suite runs against a store that adds 20 milliseconds to every call and otherwise meets the contract
- **THEN** every case passes

### Requirement: The suite proves a closed store opens again

The suite SHALL fail the test, naming the case, unless a store that was opened and closed opens again and works, since
an app reopens the same store each time it starts.

#### Scenario: A store that can't reopen fails

- **WHEN** the suite runs against a store that works once but fails after being closed and opened again
- **THEN** the reopen case fails, naming the case, while acquiring a free name on a fresh store passes
