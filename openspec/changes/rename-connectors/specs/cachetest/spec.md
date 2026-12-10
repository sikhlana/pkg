# Spec Delta

## MODIFIED Requirements

### Requirement: The suite runs isolated and tolerates slow stores

The suite SHALL open the store it's given, over a fresh memory store when it layers over another, close the
store when the test ends, use fresh random keys in every case, and wait for expiry by polling rather than fixed
sleeps, so it can share a store with other tests and pass against a store that adds latency.

#### Scenario: A store adding latency passes

- **WHEN** the suite runs against a store that adds 20 milliseconds to every call and otherwise meets the contract
- **THEN** every case passes

## ADDED Requirements

### Requirement: The suite proves a closed store opens again

The suite SHALL fail the test, naming the case, unless a store that was opened and closed opens again and works, since
an app reopens the same store each time it starts.

#### Scenario: A store that can't reopen fails

- **WHEN** the suite runs against a store that works once but fails after being closed and opened again
- **THEN** the reopen case fails, naming the case, while storing a value and reading it back on a fresh store passes
