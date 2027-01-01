# amqpclient Specification

## Purpose

Builds AMQP 0-9-1 connections for an fx app, or by hand, from operator config, with a connect timeout, heartbeat and reconnect interval the developer sets, and keeps them connected through broker restarts and network drops with rotating credentials and TLS.

## Requirements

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

### Requirement: Addresses are tried in turn

When several addresses are configured, connecting SHALL try them in turn until one accepts, on the first connect and on every reconnect.

#### Scenario: The first host is down
- **WHEN** the config lists an unreachable address followed by a reachable one
- **THEN** the connection is made to the reachable one, on the first connect and after a forced close

### Requirement: A dropped connection reconnects

When the broker closes the connection or the network drops it, the connection SHALL reconnect on its own, waiting the reconnect interval and backing off on repeated failures, without the app restarting.

#### Scenario: Broker restart
- **WHEN** the broker restarts while the app runs
- **THEN** the connection reconnects once the broker is back, and the app keeps running

### Requirement: The password is re-read on every connect

The password SHALL be read from its config value as connections are made, so a password given as a `file:` URI is picked up by the next connection made after the reload interval. The password SHALL be optional. No error or log record SHALL contain the password.

#### Scenario: A rotated password
- **WHEN** the password file changes, the broker accepts only the new password, and the connection is dropped
- **THEN** the reconnect authenticates with the new password

#### Scenario: Credentials stay out of records
- **WHEN** reconnecting fails because the broker rejects the password
- **THEN** no log record or error contains the password

### Requirement: TLS through the client TLS settings

When the TLS settings are enabled, the connection SHALL use TLS, verifying each broker against the configured CA under that broker's own host name unless a server name is set, and presenting the configured key pair, re-reading both as they rotate. With a CA set, several addresses with any IP address among them SHALL require a server name.

#### Scenario: A private CA
- **WHEN** TLS is enabled with the CA that issued the broker's certificate
- **THEN** the connection is made over TLS

#### Scenario: Several brokers
- **WHEN** TLS is enabled with two addresses whose certificates each carry only their own host name
- **THEN** a connection to either broker verifies

### Requirement: Named connections are built where injected and closed on stop

A named connection SHALL be built only when something injects it, through the app's Provider, and SHALL be connected when built, so an unreachable broker or rejected credentials fail building the app with an error naming the client. It SHALL carry the name as RabbitMQ's connection name, and SHALL be closed when the app stops. A name provided twice, or an invalid name, SHALL fail startup.

#### Scenario: Unreachable when built
- **WHEN** a named connection's only host has nothing listening
- **THEN** building the app fails with an error naming the client

#### Scenario: Named in the broker
- **WHEN** a named connection `orders` is connected
- **THEN** the broker lists it with connection name `orders`

#### Scenario: Closed on stop
- **WHEN** an app with a named connection stops
- **THEN** the connection is closed and doesn't reconnect

#### Scenario: Stopped during an outage
- **WHEN** the broker is unreachable and the app stops
- **THEN** stopping returns within its timeout and nothing reconnects; it returns without an error unless a dial in progress outlasts the timeout, in which case the error names the client

### Requirement: Connections built by hand belong to the caller

A connection built through the Provider SHALL register no lifecycle hook and SHALL be closed only by its caller.

#### Scenario: Built by hand
- **WHEN** a caller builds a connection through the Provider and later closes it
- **THEN** it stops reconnecting and the module holds nothing for it

### Requirement: The library logs through the app's logger

The connection's own log output, reconnect attempts and failures among it, SHALL go to the app's logger, carrying the client's name when it has one, with any credentials in a URL masked.

#### Scenario: A failed reconnect
- **WHEN** a reconnect attempt fails
- **THEN** the app's logger receives a record about it, naming the client and containing no password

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
