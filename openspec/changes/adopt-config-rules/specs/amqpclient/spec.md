## MODIFIED Requirements

### Requirement: Config defaults and validation

The config SHALL take addresses, a user, a password, a virtual host and TLS as separate fields, with no URL. Zero SHALL mean the default: virtual host `/`. Validation SHALL fail under each key for no addresses, an address without a host or a port from 1 to 65535, or no user, reporting every problem at once.

#### Scenario: Defaults
- **WHEN** a connection is built from a config that sets one address and a user
- **THEN** it connects on virtual host `/`

#### Scenario: Every problem at once
- **WHEN** a config has no addresses and no user
- **THEN** validating it reports both, each under its own key

#### Scenario: An IPv6 address
- **WHEN** the config lists `[::1]:5672`
- **THEN** validating it passes

## ADDED Requirements

### Requirement: Timeouts, heartbeat and reconnect interval are developer settings

The connect timeout, the heartbeat and the reconnect interval SHALL come from the developer's settings in the client's Spec, and operator config SHALL hold none of them. Each zero SHALL mean its default: a 10s connect timeout, a 10s heartbeat and a 5s reconnect interval. A negative setting, or a heartbeat above zero and under 1s, SHALL fail building the connection, naming its field path, such as `Settings.Heartbeat`.

#### Scenario: Defaults
- **WHEN** a connection is built from a config that sets one address and a user, with no settings
- **THEN** it connects with a 10s heartbeat

#### Scenario: A heartbeat under a second
- **WHEN** a connection's settings give a 500ms heartbeat
- **THEN** building it fails with an error naming `Settings.Heartbeat`

#### Scenario: Not operator config
- **WHEN** an operator's config file sets `heartbeat` or `reconnect_interval` in a client's section
- **THEN** loading the file fails, naming the unknown key

### Requirement: Connection names are lowercase

A connection's name SHALL be non-empty and hold only lowercase letters, digits, `-` and `_`. Any other name, one with a capital or a dot included, SHALL fail startup with `ErrInvalidName`, naming the name.

#### Scenario: A name with a capital or a dot
- **WHEN** an app provides a connection named `Orders` or `orders.events`
- **THEN** startup fails with `ErrInvalidName`, naming the name

#### Scenario: A valid name
- **WHEN** an app provides a connection named `orders-2_eu` and something injects it
- **THEN** the connection is built under that name

### Requirement: Named connections are built from a Spec

A named connection's constructor SHALL return the connection's Spec, holding the operator's config and the developer's settings, and the connection SHALL be built from it. A constructor returning anything else, the config alone included, SHALL fail startup with `ErrInvalidBuild`, naming the connection.

#### Scenario: Settings reach a named connection
- **WHEN** a named connection whose constructor returns a Spec with a connect timeout of -1s in its settings is injected
- **THEN** startup fails with an error naming the connection and `Settings.ConnectTimeout`

#### Scenario: A constructor returning the config
- **WHEN** an app provides a connection whose constructor returns the config rather than the Spec
- **THEN** startup fails with `ErrInvalidBuild`, naming the connection
