## MODIFIED Requirements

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

## ADDED Requirements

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
