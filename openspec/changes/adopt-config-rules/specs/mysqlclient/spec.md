## MODIFIED Requirements

### Requirement: Config defaults and validation

The config SHALL take a host, port, user, password, database, TLS settings and pool size limits as separate fields, with no DSN. Zero SHALL mean the default: port 3306, `max_conns` 10 and `max_idle_conns` 10. Validation SHALL fail under each key for a missing host, a port out of range, or a negative limit, reporting every problem at once.

#### Scenario: Defaults
- **WHEN** a pool is built from a config that sets only the host
- **THEN** it connects to port 3306 and allows at most 10 connections

#### Scenario: Every problem at once
- **WHEN** a config has no host and `max_conns` -1
- **THEN** validating it reports both, each under its own key

## ADDED Requirements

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
