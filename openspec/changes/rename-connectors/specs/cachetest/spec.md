# Spec Delta

## MODIFIED Requirements

### Requirement: The suite runs isolated and tolerates slow stores

The suite SHALL open the store it's given, over a fresh memory store when it layers over another, close the
store when the test ends, use fresh random keys in every case, and wait for expiry by polling rather than fixed
sleeps, so it can share a store with other tests and pass against a store that adds latency.

#### Scenario: A store adding latency passes

- **WHEN** the suite runs against a store that adds 20 milliseconds to every call and otherwise meets the contract
- **THEN** every case passes
