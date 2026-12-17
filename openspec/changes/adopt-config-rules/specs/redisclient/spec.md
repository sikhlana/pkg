## MODIFIED Requirements

### Requirement: Config defaults and validation

The config SHALL take its endpoint, credentials, topology, TLS and pool size limits as separate fields, with no URL. Zero SHALL mean the default: `max_conns` 10, `min_idle_conns` 0 and `max_idle_conns` 10. Read and write timeouts the developer's settings leave at zero SHALL follow the config's topology: none for a single node and 30s for a cluster or Sentinel. Validation SHALL fail under each key, reporting every problem at once.

#### Scenario: Defaults
- **WHEN** a client is built from a config that sets one address, with no settings
- **THEN** it allows at most 10 connections and no command is cut off by a read timeout

#### Scenario: Defaults on a cluster or Sentinel
- **WHEN** a client is built from a config with several addresses, the cluster flag or a master name, and no read or write timeout in its settings
- **THEN** each read and write is bounded by 30s, so go-redis's own background work can't hang on a half-open connection

#### Scenario: A context deadline bounds a command
- **WHEN** a blocking command runs under a context with a 100ms deadline and nothing arrives
- **THEN** the command returns when the deadline passes

#### Scenario: Too many idle connections
- **WHEN** a config sets `min_idle_conns` 11 and leaves `max_conns` or `max_idle_conns` at its default
- **THEN** validating it fails under `pool.min_idle_conns`

#### Scenario: Every problem at once
- **WHEN** a config has no addresses and `pool.max_conns` -1
- **THEN** validating it reports both, each under its own key

## ADDED Requirements

### Requirement: Timeouts and connection lifetimes are developer settings

The connect, read and write timeouts and the pool's connection lifetime and idle time SHALL come from the developer's settings in the client's Spec, and operator config SHALL hold none of them. Each zero SHALL mean its default: a 10s connect timeout, a 30m lifetime and a 5m idle time, with the read and write timeouts' defaults following the topology. A negative setting SHALL fail building the client, naming its field path, such as `Settings.Pool.ConnMaxLifetime`.

#### Scenario: A negative setting
- **WHEN** a client's settings give a connect timeout of -1s
- **THEN** building it fails with an error naming `Settings.ConnectTimeout`

#### Scenario: Not operator config
- **WHEN** an operator's config file sets `connect_timeout` or `pool.conn_max_lifetime` in a client's section
- **THEN** loading the file fails, naming the unknown key

### Requirement: Client names are lowercase

A client's name SHALL be non-empty and hold only lowercase letters, digits, `-` and `_`. Any other name, one with a capital or a dot included, SHALL fail startup with `ErrInvalidName`, naming the name.

#### Scenario: A name with a capital or a dot
- **WHEN** an app provides a client named `Cache` or `cache.primary`
- **THEN** startup fails with `ErrInvalidName`, naming the name

#### Scenario: A valid name
- **WHEN** an app provides a client named `cache-2_eu` and something injects it
- **THEN** the client is built under that name

### Requirement: Named clients are built from a Spec

A named client's constructor SHALL return the client's Spec, holding the operator's config and the developer's settings, and the client SHALL be built from it. A constructor returning anything else, the config alone included, SHALL fail startup with `ErrInvalidBuild`, naming the client.

#### Scenario: Settings reach a named client
- **WHEN** a named client whose constructor returns a Spec with a connect timeout of -1s in its settings is injected
- **THEN** startup fails with an error naming the client and `Settings.ConnectTimeout`

#### Scenario: A constructor returning the config
- **WHEN** an app provides a client whose constructor returns the config rather than the Spec
- **THEN** startup fails with `ErrInvalidBuild`, naming the client
