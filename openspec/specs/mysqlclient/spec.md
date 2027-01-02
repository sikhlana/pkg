# mysqlclient Specification

## Purpose

Builds MySQL connection pools through database/sql for an fx app, or by hand for one pool per tenant, from operator config, with timeouts and connection lifetimes the developer sets, rotating credentials and TLS, and instruments them when the app has telemetry.

## Requirements

### Requirement: Config defaults and validation

The config SHALL take a host, port, user, password, database, TLS settings and pool size limits as separate fields, with no DSN. Zero SHALL mean the default: port 3306, `max_conns` 10 and `max_idle_conns` 10. Validation SHALL fail under each key for a missing host, a port out of range, or a negative limit, reporting every problem at once.

#### Scenario: Defaults
- **WHEN** a pool is built from a config that sets only the host
- **THEN** it connects to port 3306 and allows at most 10 connections

#### Scenario: Every problem at once
- **WHEN** a config has no host and `max_conns` -1
- **THEN** validating it reports both, each under its own key

### Requirement: The password is re-read for every new connection

The password SHALL be read from its config value each time the pool opens a connection, so a password given as a `file:` URI is picked up as the file rotates, without a restart. No error or record SHALL contain the password.

#### Scenario: A rotated password
- **WHEN** the password file changes and the server accepts only the new password
- **THEN** connections opened after the change authenticate, and existing ones keep working

#### Scenario: A bad password
- **WHEN** the server rejects the password
- **THEN** the error names the client, when it has a name, and the host, but not the password

#### Scenario: No password
- **WHEN** a config sets no password and the server requires none
- **THEN** the pool connects

### Requirement: TLS through the client TLS settings

When the TLS settings are enabled, the pool SHALL verify the server against the configured CA and present the configured key pair, re-reading both as they rotate.

#### Scenario: A private CA
- **WHEN** TLS is enabled with the CA that issued the server's certificate and no server name is set
- **THEN** the pool connects over TLS, verifying the certificate against the host

### Requirement: Times scan in UTC

DATETIME and TIMESTAMP columns SHALL scan into `time.Time`, in UTC, without any setting.

#### Scenario: A DATETIME column
- **WHEN** a query selects a DATETIME value
- **THEN** it scans into a `time.Time` whose location is UTC

### Requirement: Named clients are built where injected and checked at start

A named client SHALL be built only when something injects it, through the app's Provider, and SHALL be pinged when the app starts, so an unreachable server or rejected credentials fail startup with an error naming the client. It SHALL be closed when the app stops. A name provided twice, or an invalid name, SHALL fail startup.

#### Scenario: Unreachable at start
- **WHEN** a named client's host has nothing listening
- **THEN** starting the app fails with an error naming the client

#### Scenario: Not injected
- **WHEN** an app provides a named client that nothing injects
- **THEN** no pool is built and no connection is attempted

#### Scenario: Closed on stop
- **WHEN** an app with a named client stops
- **THEN** the pool is closed

### Requirement: Clients built by hand belong to the caller

A pool built through the Provider SHALL NOT be pinged or closed by the module, and SHALL register no lifecycle hook, so a caller can build and close one pool per tenant at any time.

#### Scenario: One pool per tenant
- **WHEN** a caller builds a pool through the Provider and later closes it
- **THEN** the module holds nothing for it afterwards, and building another for a new tenant works

### Requirement: Clients are instrumented when the app has telemetry

When a tracer provider or meter provider is given to the Provider, through the fx graph or by hand, queries SHALL get spans and duration metrics from them, never from OpenTelemetry's globals, with a no-op for an absent one. Spans SHALL carry the SQL text and never the query parameters. A failed query's span SHALL record the MySQL error number and an error status, never the error's message, which can repeat a parameter's value. With neither given, nothing SHALL be instrumented.

#### Scenario: A traced query
- **WHEN** a recording tracer provider is in the app and a query with a parameter runs
- **THEN** the provider records a span carrying the SQL text and not the parameter's value

#### Scenario: A failed query
- **WHEN** a recording tracer provider is in the app and an insert fails on a duplicate unique value given as a parameter
- **THEN** the span records the MySQL error number, and the value appears in none of its attributes, events or status

#### Scenario: Nothing given
- **WHEN** no tracer or meter provider is given, and OpenTelemetry's globals record
- **THEN** a query records nothing in the globals

### Requirement: Named clients report pool metrics

When a meter provider is present, a named client SHALL report its pool's connection counts (in use, idle, waiting) from start until it's closed. A pool built by hand through the Provider SHALL NOT, since the module can't tell when its caller closes it.

#### Scenario: Pool metrics
- **WHEN** a named client runs with a recording meter provider and a query holds a connection
- **THEN** the provider records a connection in use for that client

### Requirement: Runtime parameters, timeouts and connection lifetimes are developer settings

The runtime parameters, the connect, read and write timeouts and the pool's connection lifetime and idle time SHALL come from the developer's settings in the client's Spec, and operator config SHALL hold none of them. Each zero SHALL mean its default: a 10s connect timeout, no read or write timeout, a 30m lifetime and a 5m idle time. A negative setting SHALL fail building the pool, naming its field path, such as `Settings.ReadTimeout`.

#### Scenario: Defaults
- **WHEN** a pool is built with no settings
- **THEN** it sets no read or write timeout, so a query is bounded by its context alone

#### Scenario: Runtime parameters from the settings
- **WHEN** a pool's settings give the runtime parameter `sql_mode` as `'ANSI_QUOTES'`
- **THEN** each of its connections has the session `sql_mode` `ANSI_QUOTES`

#### Scenario: A negative setting
- **WHEN** a pool's settings give a read timeout of -1s
- **THEN** building it fails with an error naming `Settings.ReadTimeout`

#### Scenario: Not operator config
- **WHEN** an operator's config file sets `params` or `read_timeout` in a client's section
- **THEN** loading the file fails, naming the unknown key

### Requirement: Client names are lowercase

A client's name SHALL be non-empty and hold only lowercase letters, digits, `-` and `_`. Any other name, one with a capital or a dot included, SHALL fail startup with `ErrInvalidName`, naming the name.

#### Scenario: A name with a capital or a dot
- **WHEN** an app provides a client named `Main` or `main.replica`
- **THEN** startup fails with `ErrInvalidName`, naming the name

#### Scenario: A valid name
- **WHEN** an app provides a client named `main-replica_2` and something injects it
- **THEN** the client is built under that name

### Requirement: Named clients are built from a Spec

A named client's constructor SHALL return the client's Spec, holding the operator's config and the developer's settings, and the client SHALL be built from it. A constructor returning anything else, the config alone included, SHALL fail startup with `ErrInvalidBuild`, naming the client.

#### Scenario: Settings reach a named client
- **WHEN** a named client whose constructor returns a Spec with a connect timeout of -1s in its settings is injected
- **THEN** startup fails with an error naming the client and `Settings.ConnectTimeout`

#### Scenario: A constructor returning the config
- **WHEN** an app provides a client whose constructor returns the config rather than the Spec
- **THEN** startup fails with `ErrInvalidBuild`, naming the client

### Requirement: A pool can connect through a named dialer

The config SHALL take the name of one of the app's dialers. Every connection the pool makes SHALL then go through it, leaving
the host name to be resolved on the dialer's far side, within the same connect timeout. Unset, the pool SHALL connect directly.
A name no dialer has SHALL fail the pool's build under `dialer`. A query SHALL NOT fail for an idle connection through a dialer
that the server closed, unless the connection was in use less than a second before the query.

#### Scenario: Through a dialer

- **GIVEN** a database whose name resolves only on the far side of the dialer private
- **WHEN** a pool with `dialer: private` and that name as its host runs a query
- **THEN** the query succeeds

#### Scenario: The server closes the idle connections

- **GIVEN** a pool through a dialer whose connections have no socket, with several of them idle for more than a second
- **WHEN** the server closes those connections, the way to it stays up, and the app runs queries
- **THEN** every query succeeds, on new connections

#### Scenario: A mistyped dialer

- **WHEN** a pool's `dialer` names no dialer
- **THEN** its build fails, naming the key and the dialers there are, and nothing is dialled
