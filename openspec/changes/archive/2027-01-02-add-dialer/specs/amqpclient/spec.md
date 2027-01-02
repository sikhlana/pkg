# Spec Delta

## MODIFIED Requirements

### Requirement: Timeouts, heartbeat and reconnect interval are developer settings

The connect timeout, the heartbeat and the reconnect interval SHALL come from the developer's settings in the client's Spec, and operator config SHALL hold none of them. Each zero SHALL mean its default: a 10s connect timeout, a 10s heartbeat and a 1s reconnect interval. A negative setting, or a heartbeat above zero and under 1s, SHALL fail building the connection, naming its field path, such as `Settings.Heartbeat`.

#### Scenario: Defaults
- **WHEN** a connection is built from a config that sets one address and a user, with no settings
- **THEN** it connects with a 10s heartbeat

#### Scenario: A drop with the defaults
- **WHEN** the broker closes a connection that was built with no settings
- **THEN** the connection waits no more than 1s before its first attempt to reconnect

#### Scenario: A heartbeat under a second
- **WHEN** a connection's settings give a 500ms heartbeat
- **THEN** building it fails with an error naming `Settings.Heartbeat`

#### Scenario: Not operator config
- **WHEN** an operator's config file sets `heartbeat` or `reconnect_interval` in a client's section
- **THEN** loading the file fails, naming the unknown key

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
