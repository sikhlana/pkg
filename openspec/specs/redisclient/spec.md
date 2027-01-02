# redisclient Specification

## Purpose

Builds Redis clients for an fx app, or by hand, single, cluster or Sentinel from operator config, with timeouts and connection lifetimes the developer sets, rotating credentials and TLS, and instruments them when the app has telemetry.

## Requirements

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

### Requirement: The topology follows the config

One address SHALL give a single-node client, several addresses or the cluster flag a cluster client, and a master name a Sentinel client over the given addresses, authenticating to the Sentinels with the Sentinel credentials. A database number other than 0 on a cluster, the cluster flag with a master name, or Sentinel credentials without a master name SHALL each fail validation with an exported sentinel.

#### Scenario: A cluster
- **WHEN** a config sets three addresses and no master name
- **THEN** the client talks to them as a cluster

#### Scenario: A cluster behind one endpoint
- **WHEN** a config sets one address and the cluster flag
- **THEN** the client talks to it as a cluster, following redirects

#### Scenario: Conflicting topology
- **WHEN** a config sets both the cluster flag and a master name
- **THEN** validating it fails with the cluster-with-master-name error

#### Scenario: Sentinel credentials without a master name
- **WHEN** a config sets a Sentinel password and no master name
- **THEN** validating it fails with the Sentinel-without-master-name error

#### Scenario: A database in a cluster
- **WHEN** a config sets two addresses, no master name and database 2
- **THEN** validating it fails with the database-in-cluster error

### Requirement: The password is re-read for every new connection

The password SHALL be read from its config value each time the client opens a connection, so a password given as a `file:` URI is picked up as the file rotates, without a restart. No error or record SHALL contain the password.

#### Scenario: A rotated password
- **WHEN** the password file changes and the server accepts only the new password
- **THEN** connections opened after the change authenticate

#### Scenario: A bad password
- **WHEN** the server rejects the password
- **THEN** the error names the client, when it has a name, but not the password

#### Scenario: No password
- **WHEN** a config sets no password and the server requires none
- **THEN** the client connects

### Requirement: TLS through the client TLS settings

When the TLS settings are enabled, the client SHALL verify the server against the configured CA and present the configured key pair, re-reading both as they rotate.

#### Scenario: A private CA
- **WHEN** TLS is enabled with the CA that issued the server's certificate
- **THEN** the client connects over TLS

### Requirement: Named clients are built where injected and checked at start

A named client SHALL be built only when something injects it, through the app's Provider, and SHALL be pinged when the app starts, so an unreachable server or rejected credentials fail startup with an error naming the client. It SHALL be closed when the app stops. A name provided twice, or an invalid name, SHALL fail startup.

#### Scenario: Unreachable at start
- **WHEN** a named client's address has nothing listening
- **THEN** starting the app fails with an error naming the client

#### Scenario: Not injected
- **WHEN** an app provides a named client that nothing injects
- **THEN** no client is built and no connection is attempted

#### Scenario: Closed on stop
- **WHEN** an app with a named client stops
- **THEN** the client is closed

### Requirement: Clients built by hand belong to the caller

A client built through the Provider SHALL NOT be pinged or closed by the module, and SHALL register no lifecycle hook.

#### Scenario: Built by hand
- **WHEN** a caller builds a client through the Provider and later closes it
- **THEN** the module holds nothing for it afterwards

### Requirement: Clients are instrumented when the app has telemetry

When a tracer provider is given to the Provider, by fx or by hand, commands SHALL get spans from it, never from OpenTelemetry's globals; with none given, the Provider SHALL install no tracing. With a meter provider in the app, named clients SHALL also get per-command duration metrics. Spans SHALL carry the command's name, never its arguments, and a failed command's span its error reply's prefix, never the reply.

#### Scenario: A traced command
- **WHEN** a recording tracer provider is in the app and `SET session:42 secret` runs
- **THEN** the provider records a span naming the command, with neither the key nor the value in its attributes

#### Scenario: A failed command
- **WHEN** a recording tracer provider is in the app and an unknown command runs with a secret argument
- **THEN** the span records the reply's prefix, ERR, and the argument appears in none of its attributes, events or status

#### Scenario: Command metrics for a named client
- **WHEN** a named client runs with a recording meter provider and a command runs
- **THEN** the provider records the command's duration for that client

#### Scenario: Nothing given
- **WHEN** no tracer provider is given, and OpenTelemetry's globals record
- **THEN** a command records nothing in the globals

### Requirement: Named clients report pool metrics

When a meter provider is present, a named client SHALL report its pool's connection counts from start until it's closed. A client built by hand through the Provider SHALL NOT, since the module can't tell when its caller closes it.

#### Scenario: Pool metrics
- **WHEN** a named client runs with a recording meter provider and a command holds a connection
- **THEN** the provider records a connection in use for that client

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

### Requirement: A client can connect through a named dialer

The config SHALL take the name of one of the app's dialers. Every connection the client makes SHALL then go through it, to each
node of a cluster and to Sentinel and the primary it names, all resolved on the dialer's far side. Unset, the client SHALL
connect directly. A name no dialer has SHALL fail the client's build under `dialer`.

#### Scenario: Through a dialer

- **GIVEN** a Redis whose name resolves only on the far side of the dialer private
- **WHEN** a client with `dialer: private` and that name as its address runs a command
- **THEN** the command succeeds

#### Scenario: A cluster behind a dialer

- **GIVEN** a cluster whose nodes announce addresses only the dialer's far side reaches
- **WHEN** a client with `dialer: private` and one of its addresses uses keys on every node
- **THEN** every command succeeds

#### Scenario: A name the process can't resolve

- **GIVEN** a process whose own resolver can't resolve the host name, and counts what it's asked
- **WHEN** a client with `dialer: private` and that name as its address is built and used
- **THEN** the command succeeds, and the process's resolver was never asked for that name

#### Scenario: A mistyped dialer

- **WHEN** a client's `dialer` names no dialer
- **THEN** its build fails, naming the key and the dialers there are, and nothing is dialled

### Requirement: A lost idle connection costs no command

Without TLS, a command SHALL NOT fail for an idle connection through a dialer that the server closed, unless the connection was in
use less than a second before the command. A push the server sent to an idle connection SHALL reach its handler.

#### Scenario: The server closes the idle connections

- **GIVEN** a client through a dialer whose connections have no socket, with more of them idle for over a second than the attempts
  go-redis makes at a command
- **WHEN** the server closes those connections, the way to it stays up, and the app runs commands
- **THEN** every command succeeds, on new connections

#### Scenario: A push to an idle connection

- **GIVEN** a client through a dialer whose connections have no socket, with a handler for a push
- **WHEN** the server sends that push to a connection that's idle, and the app runs a command more than a second later
- **THEN** the handler gets the whole push, and the command succeeds on the same connection

### Requirement: TLS works the same through a dialer

With TLS enabled, a client using a dialer SHALL verify each node exactly as it does when it connects directly. Opening each
connection, its handshake included, SHALL take no longer than the connect timeout.

#### Scenario: TLS through a dialer

- **GIVEN** a Redis with TLS whose certificate names the host in the client's config
- **WHEN** a client with TLS and `dialer: private` connects
- **THEN** it connects, and with a certificate for another host it fails
