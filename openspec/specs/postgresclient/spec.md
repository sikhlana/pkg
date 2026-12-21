# postgresclient Specification

## Purpose

Builds Postgres connection pools for an fx app, or by hand for one pool per tenant, from operator config, with timeouts and connection lifetimes the developer sets, rotating credentials and TLS, and instruments them when the app has telemetry.

## Requirements

### Requirement: Config defaults and validation

The config SHALL take a host, port, user, password, database, TLS settings and pool size limits as separate fields, with no DSN. Zero SHALL mean the default: port 5432, `max_conns` 10 and `min_idle_conns` 0. Validation SHALL fail under each key for a missing host or user, a bad port, a negative limit, or too many idle connections, all at once.

#### Scenario: Defaults
- **WHEN** a pool is built from a config that sets only the host and user
- **THEN** it connects to port 5432 and allows at most 10 connections

#### Scenario: Too many idle connections
- **WHEN** a config sets `min_idle_conns` 11 and leaves `max_conns` at its default
- **THEN** validating it fails under `pool.min_idle_conns`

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
- **WHEN** TLS is enabled with the CA that issued the server's certificate
- **THEN** the pool connects over TLS

#### Scenario: No plaintext fallback
- **WHEN** TLS is enabled with a CA that didn't issue the server's certificate, and the server also accepts plaintext
- **THEN** connecting fails, and no plaintext connection is made

### Requirement: The environment doesn't change a client

A pool SHALL connect as its config and settings say whatever `PG*` environment variables, `.pgpass` or `pg_service.conf` hold. Since pgx reads the service file whatever the connection string says, building a pool SHALL fail with an exported sentinel naming the variable while `PGSERVICE` or `PGSERVICEFILE` is set.

#### Scenario: Environment set
- **WHEN** `PGHOST`, `PGUSER`, `PGPASSWORD`, `PGOPTIONS` and `PGSSLMODE` are set to other values and a pool is built from a config and settings
- **THEN** it connects to the config's host as the config's user, with the config's TLS settings and the settings' runtime parameters

#### Scenario: Environment naming missing certificates
- **WHEN** `PGSSLMODE` is `verify-full` and `PGSSLROOTCERT` names a missing file, and a pool is built from a config with TLS disabled
- **THEN** the pool builds and connects

#### Scenario: PGSERVICE set
- **WHEN** `PGSERVICE` is set and a pool is built from a config
- **THEN** building fails with the service-environment error, naming `PGSERVICE` and not its value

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

When a tracer provider or meter provider is given to the Provider, through the fx graph or by hand, queries SHALL get spans and duration metrics from them, never from OpenTelemetry's globals, with a no-op for an absent one. Spans SHALL carry the SQL text and never the query parameters. A failed query's span SHALL record the error's SQLSTATE and an error status, never the error's message, which can repeat a parameter's value. With neither given, nothing SHALL be instrumented.

#### Scenario: A traced query
- **WHEN** a recording tracer provider is in the app and a query with a parameter runs
- **THEN** the provider records a span carrying the SQL text and not the parameter's value

#### Scenario: A failed query
- **WHEN** a recording tracer provider is in the app and a query fails because a parameter isn't a valid uuid
- **THEN** the span records the SQLSTATE, and the parameter's value appears in none of its attributes, events or status

#### Scenario: Nothing given
- **WHEN** no tracer or meter provider is given, and OpenTelemetry's globals record
- **THEN** a query records nothing in the globals

### Requirement: Named clients report pool metrics

When a meter provider is present, a named client SHALL report its pool's connection counts (in use, idle, waiting) from start until it's closed. A pool built by hand through the Provider SHALL NOT, since the module can't tell when its caller closes it.

#### Scenario: Pool metrics
- **WHEN** a named client runs with a recording meter provider and a query holds a connection
- **THEN** the provider records a connection in use for that client

### Requirement: Runtime parameters, timeouts and connection lifetimes are developer settings

The runtime parameters, the connect timeout and the pool's connection lifetime, idle time and health check period SHALL come from the developer's settings in the client's Spec, and operator config SHALL hold none of them. Each zero SHALL mean its default: no runtime parameters, a 10s connect timeout, a 30m lifetime, a 5m idle time and a 1m health check period. A negative setting SHALL fail building the pool, naming its field path, such as `Settings.Pool.HealthCheckPeriod`.

#### Scenario: Runtime parameters from the settings
- **WHEN** a pool's settings give the runtime parameter `application_name` as `billing`
- **THEN** each of its connections reports `application_name` `billing`

#### Scenario: A negative setting
- **WHEN** a pool's settings give a health check period of -1m
- **THEN** building it fails with an error naming `Settings.Pool.HealthCheckPeriod`

#### Scenario: Not operator config
- **WHEN** an operator's config file sets `params` or `pool.health_check_period` in a client's section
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
