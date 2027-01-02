# Spec Delta

## ADDED Requirements

### Requirement: A pool can connect through a named dialer

The config SHALL take the name of one of the app's dialers. Every connection the pool makes SHALL then go through it, leaving
the host name to be resolved on the dialer's far side. Unset, the pool SHALL connect directly. A name no dialer has SHALL fail
the pool's build under `dialer`.

#### Scenario: Through a dialer

- **GIVEN** a database whose name resolves only on the far side of the dialer private
- **WHEN** a pool with `dialer: private` and that name as its host runs a query
- **THEN** the query succeeds

#### Scenario: A mistyped dialer

- **WHEN** a pool's `dialer` names no dialer
- **THEN** its build fails, naming the key and the dialers there are, and nothing is dialled

### Requirement: A cancelled query stops on the server through a dialer too

When a query's context ends, a pool using a dialer SHALL return as promptly as a direct one, and SHALL ask the server to stop
the query, as a direct one does.

#### Scenario: A query that outlasts its context

- **WHEN** a pool with `dialer: private` runs a query of 30s with a context of 300ms
- **THEN** it returns once the context ends, and a second later the server isn't running the query
