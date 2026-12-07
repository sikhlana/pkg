# mysqlclient Specification

## Purpose

Builds MySQL connection pools through database/sql for an fx app, or by hand for one pool per tenant, from operator config with rotating credentials and TLS, and instruments them when the app has telemetry.

## Requirements

### Requirement: Config defaults and validation

The config SHALL take a host, port, user, password, database, runtime parameters, TLS settings, connect, read and write timeouts and pool settings as separate fields, with no DSN. Zero SHALL mean the default: port 3306, `max_conns` 10, `max_idle_conns` 10, `conn_max_lifetime` 30m, `conn_max_idle_time` 5m and `connect_timeout` 10s. Validation SHALL fail under each key for a missing host, a port out of range, or a negative timeout or limit, reporting every problem at once.

#### Scenario: Defaults
- **WHEN** a pool is built from a config that sets only the host
- **THEN** it connects to port 3306, allows at most 10 connections, and sets no read or write timeout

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
