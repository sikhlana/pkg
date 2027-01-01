# Spec Delta

## ADDED Requirements

### Requirement: A connection can go through a named dialer

The config SHALL take the name of one of the app's dialers. Every connect and reconnect SHALL then go through it, for each
address, leaving host names to be resolved on the dialer's far side, within the same connect timeout. Unset, it SHALL connect
directly. A name no dialer has SHALL fail the connection's build under `dialer`.

#### Scenario: Through a dialer, before the app starts

- **GIVEN** a broker whose name resolves only on the far side of the dialer private
- **WHEN** something injects a connection with `dialer: private` and that name as its address
- **THEN** it's connected once the app is built

#### Scenario: A reconnect

- **WHEN** the broker closes a connection made through a dialer
- **THEN** the connection reconnects through the same dialer

#### Scenario: A mistyped dialer

- **WHEN** a connection's `dialer` names no dialer
- **THEN** its build fails, naming the key and the dialers there are, and nothing is dialled
