# Design

## Context

See proposal.md for why. The patterns this change follows already exist on `origin/main`:

- `http/httpclient`: a `Provider` (`func(cfg Config, opts ...Option) (*http.Client, error)`) from `NewProvider(ProviderParams)`, `ProvideClient(name, constructor, anns...)` building named clients lazily through the app's Provider with `WithName(name)`, `NameTag(name)`, `ErrInvalidName`, and per-name failures. It instruments with the optional tracer provider, meter provider and propagator on `ProviderParams` (`auto-instrument-http`).
- `config/configvalue`: `Value.Open` returns a `Reloader` whose `Get` re-reads a `file:` value after its interval, keeping the last good value.
- `tls/tlsconfig`: `ClientConfig.TLSConfig(logger, opts...)` returns a `*tls.Config` that re-reads its CA and key pair as they rotate.
- `idio/go-modules`' redis, mysql and postgres providers are the prior art; their archived `mysql-postgres-providers` design chose the native `*pgxpool.Pool`, the consumer-owned lifecycle for pools built per tenant, and `*sql.DB` for MySQL.

The decisions below were settled with Saif in explore on 2026-12-07.

## Goals / Non-Goals

**Goals:**

- One shape, one set of keys and one set of defaults across the three clients, so an operator reads one table.
- Credentials rotate without a restart.
- Telemetry follows the constitution's injection rule, with nothing sensitive on spans.

**Non-Goals:**

- DSN or URL config.
- Pool caching or eviction for many tenants; that's the caller's, through the Provider.
- Migrations, query builders, or sqlc wiring beyond returning the pool sqlc takes.
- A health check helper; the app wires `httphealth.ProvideCheck` with the client's own ping.
- `amqp/amqpclient`.

## Decisions

### 1. Layout and exposure

`postgres/postgresclient`, `mysql/mysqlclient` and `redis/redisclient` follow `<group>/<group><name>`, so later siblings (`redis/redislock`, `amqp/amqpclient`) have a group. Each mirrors `httpclient`:

- `Module` provides the `Provider`.
- `Provider` is `func(cfg Config, opts ...Option) (T, error)`, where `T` is `*pgxpool.Pool`, `*sql.DB` or `redis.UniversalClient`.
- `ProvideClient(name, constructor, anns...)` and `NameTag(name)`, with `WithName` and `ErrInvalidName`.

`ProvideClient` builds through the app's Provider, then appends an `fx.Hook` to ping the client in `OnStart` and close it in `OnStop`. Pool metrics register in `OnStart` and unregister in `OnStop` too (Decision 6). The ping error names the client.

Building through the Provider by hand pings nothing and registers nothing: the caller closes what it builds. That's `go-modules`' consumer-owned lifecycle, still right for one pool per tenant.

### 2. Config: separate fields, shared keys and defaults

There's no DSN or URL field. A DSN holds the password inline, so a file-backed password couldn't rotate, and a URL brought back `go-modules`' TLS-versus-scheme reconciliation (`ErrTLSURLConflict`).

| Key | Postgres | MySQL | Redis | Default |
|-----|----------|-------|-------|---------|
| host, port | yes | yes | (addrs) | port 5432 / 3306 |
| addrs, master_name, cluster | | | yes | none; cluster false |
| sentinel_user, sentinel_password (configvalue.String) | | | yes | none |
| user | yes (required) | yes | yes | none |
| password (configvalue.String) | yes | yes | yes | none |
| database | yes | yes | yes (a number) | none; Redis 0 |
| params | yes (runtime parameters) | yes (session variables) | | none |
| tls (tlsconfig.ClientConfig) | yes | yes | yes | disabled |
| connect_timeout | yes | yes | yes | 10s |
| read_timeout, write_timeout | | yes | yes | none |
| pool.max_conns | MaxConns | MaxOpenConns | PoolSize | 10 |
| pool.min_idle_conns | MinIdleConns (pgx 5.7+) | | MinIdleConns | 0 (no constant: 0 is legitimate) |
| pool.max_idle_conns | | MaxIdleConns | MaxIdleConns | 10 |
| pool.conn_max_lifetime | MaxConnLifetime | ConnMaxLifetime | ConnMaxLifetime | 30m |
| pool.conn_max_idle_time | MaxConnIdleTime | ConnMaxIdleTime | ConnMaxIdleTime | 5m |
| pool.health_check_period | HealthCheckPeriod | | | 1m |

Saif chose flat, predictable defaults over each library's own, which are CPU-based for pgxpool and go-redis, unlimited for `database/sql`'s open connections, and a 3s read timeout in go-redis. Zero means the default through an unexported resolver beside each `Default*` constant. Validate tags check shape; negative values fail under their own key, and every problem is reported at once.

Read and write timeouts default to none, so each query or command is bounded by its own context, as everywhere else in the repo. For Redis that takes two settings, since go-redis reads 0 as its 3s default and ignores context deadlines on socket I/O otherwise: an unset timeout maps to -1 (none), and `ContextTimeoutEnabled` is always on. MySQL's driver reads 0 as none and honours query contexts.

The keys are shared where the library has the knob: Postgres has no `max_idle_conns`, MySQL no `min_idle_conns`, and only Postgres has `health_check_period`. `user` and `database` mean the same in all three; Redis's `database` is its database number.

MySQL's driver always gets `ParseTime` on and `Loc` set to UTC, so DATETIME and TIMESTAMP columns scan into `time.Time` in UTC, as sqlc's generated code expects. They're how the code scans, not operator config, so they're fixed; the README says so (Saif's choice).

Redis topology is go-redis's own dispatch through `NewUniversalClient`: one address gives a single node, several give a cluster, and a master name gives Sentinel. `cluster: true` maps to go-redis's `IsClusterMode`, so a managed cluster behind one discovery endpoint (ElastiCache, Memorystore) is a cluster too (Saif's choice). A non-zero `database` on a cluster, by address count or by `cluster`, fails validation with `ErrDatabaseInCluster`, since a cluster has only database 0. With a master name, `sentinel_user` and `sentinel_password` authenticate to the Sentinels, apart from the master's credentials (Saif's choice). The Sentinel password is re-read per connection if go-redis offers a hook for it. If it doesn't (task 1.3 checks), it's read once at build and doesn't rotate, and the README says so. `cluster` together with `master_name` fails validation with `ErrClusterWithMasterName`, since go-redis would silently pick Sentinel. Sentinel credentials without a master name fail with `ErrSentinelWithoutMasterName`, since they'd be ignored.

### 3. Credentials re-read per connection

The password is optional: with none set, the Provider opens nothing and sends no password, for Redis without auth and Postgres trust or certificate auth. When set, the Provider opens the password `configvalue.String` into a `Reloader`, with the interval from `WithReloadInterval`, which also feeds tlsconfig, as in httpclient. Each library asks for credentials as it connects:

- pgx: `pgxpool.Config.BeforeConnect` sets `ConnConfig.Password` from `Reloader.Get`.
- go-sql-driver: `mysql.Config` gets the `BeforeConnect` option, which sets `Passwd`. The DB is opened with `mysql.NewConnector`, not `sql.Open` with a DSN.
- go-redis: `Options.CredentialsProviderContext` returns the username and `Reloader.Get`'s password; cluster and failover options take the same.

A rotated file is picked up by connections opened after the reloader's interval; existing connections keep working. The `Reloader`'s errors and records never contain the value.

### 4. TLS and pgx's environment

`ClientConfig.TLSConfig` gives a rotating `*tls.Config`, set on pgx's `ConnConfig.TLSConfig`, go-sql-driver's `Config.TLS` (through `NewConnector`, so the driver's global `RegisterTLSConfig` registry is never used), and go-redis's `Options.TLSConfig`. When the operator set no `server_name`, the Provider sets the returned config's `ServerName` to the host for pgx and MySQL, whose drivers otherwise leave it empty and fail the handshake; go-redis takes it from the address. The README says an IP host needs `server_name`, and that a TLS Redis cluster whose nodes announce IP addresses needs a `server_name` every node's certificate carries, since a redirect dials the announced IP.

`pgxpool.NewWithConfig` only accepts a config from `pgxpool.ParseConfig`, which merges `PG*` environment variables, `.pgpass` and `pg_service.conf`, and with no `sslmode` builds a TLS attempt with a plaintext fallback. Saif chose to neutralise that rather than document an exception to the constitution's environment rule. The Provider parses `"sslmode=disable"`: a setting in the connection string beats the environment before pgx validates anything, and with `disable` pgx reads no certificate file, so a stray `PGSSLMODE`, `PGSSLROOTCERT` or `PGSSLCERT` can't fail the build. It then overwrites every field the Config owns: host, port, user, database, password (cleared when unset, so `.pgpass` never supplies one), connect timeout, the runtime parameters (replaced wholesale with the Config's, dropping `PGAPPNAME` and `PGOPTIONS`), the target session attributes, the SSL negotiation, the TLS config (nil when disabled), and `Fallbacks`, always nil. So a failed TLS handshake never falls back to plaintext, and no `PG*` variable changes a client. `user` is required, so the OS user is never the default. The README lists what's overridden. Task 1.3 lists every environment value that can still make `ParseConfig` fail or read a file. `PGSERVICE` and `PGSERVICEFILE` may be the ones a connection string can't override; whatever remains is recorded under "Decided during implementation" and put to Saif before it's documented as an exception.

### 5. Goroutines start when a pool is built

pgxpool starts its health-check goroutine, `database/sql` its connection opener, and go-redis its pool, as each is built, and `min_idle_conns > 0` dials straight away. A named client is built when something injects it, before start, so an app that fails after the build but before start leaves those goroutines behind, since fx runs no `OnStop` for hooks that never started.

Saif accepted this and it's documented in each README. Deferring the build to `OnStart` would mean hiding the concrete pool type that sqlc and callers need.

### 6. Telemetry by injection

`ProviderParams` takes `TracerProvider` and `MeterProvider`, both optional. It instruments when either is present, with a no-op for the absent one, so no instrumentation ever falls back to OpenTelemetry's globals.

There's no `Propagator`: database clients propagate no trace context to the server. The constitution's rule is reworded to "the providers its instrumentation uses" (task 1.1).

- **Postgres:** `ConnConfig.Tracer` is otelpgx's tracer. SQL text goes on spans; query parameters stay off, which is otelpgx's default and is set explicitly so a library default can't change it.
- **MySQL:** `otelsql.OpenDB(connector, ...)` with the MySQL `db.system` attribute. SQL text on, arguments off.
- **Redis:** `redisotel.InstrumentTracing` with the statement option turned off, so a span names the command and never carries its arguments, key or value. `redisotel.InstrumentMetrics` gives per-command metrics.
- **Pool metrics** (otelpgx's stats, otelsql's DB stats, redisotel's pool metrics) are registered only for named clients, in `OnStart`, and unregistered in `OnStop`, carrying `db.client.connection.pool.name` set to the client's name. A pool built by hand through the Provider gets spans but no pool callback: the module can't tell when its caller closes it, and a callback would keep a closed pool alive. Postgres and MySQL clients built by hand also get per-operation metrics. For Redis, per-command metrics may come bundled with the pool callback in redisotel, so a Redis client built by hand gets spans only unless task 1.3 finds the two can be separated. A named Redis client gets per-command metrics attached in `ProvideClient`, and each client's pool metrics are reported exactly once: through redisotel when it bundles them, otherwise through the meter-callback fallback in Risks, never both. Task 1.3 checks each library's unregister handle.

The README's health check example runs the ping with an unsampled span context (a valid trace and span id with the sampled flag cleared, since an invalid span context counts as no parent), so readiness probes don't create a root span every few seconds under the default parent-based sampler. Saif chose this over changing httphealth.

### 7. Tests

The unit tests cover config validation, defaults, option mapping and fx wiring, with no server. Integration tests use testcontainers-go's Postgres, MySQL and Redis modules, skip under `-short`, and cover:

- a real ping and query;
- password rotation (`ALTER USER` or `CONFIG SET` plus rewriting the file);
- TLS with a private CA;
- spans and metrics through recording providers;
- named-client start and stop.

CI's runners have Docker. testcontainers-go lands in each client module's `go.mod`, since Go has no test-only requirements, so consumers' module graphs list it but never build it. Saif chose this over environment-driven service containers.

### Dependencies

These are the de facto clients and their maintained OpenTelemetry instrumentations; hand-rolling a driver or instrumentation isn't an option.

| Module | Requires |
|--------|----------|
| postgresclient | github.com/jackc/pgx/v5, github.com/exaring/otelpgx |
| mysqlclient | github.com/go-sql-driver/mysql, github.com/XSAM/otelsql |
| redisclient | github.com/redis/go-redis/v9, github.com/redis/go-redis/extra/redisotel/v9 |
| all three | config/configvalidator, config/configvalue, tls/tlsconfig, OpenTelemetry's trace and metric API packages, fx, testcontainers-go and its module for the store (tests) |

None is heavy enough to need a subpackage: each module exists only to wrap its library.

## Risks / Trade-offs

- [A library's default for statements or parameters differs from what the design assumes] → Each is set explicitly. Task 1.3 checks the option names against the pinned versions before coding.
- [A pool-metrics API offers no unregister] → Then named clients register through the meter's own callback, `metric.Meter.RegisterCallback`, which returns a `Registration`, reading the pool's stats. Postgres reads `pool.Stat()`, MySQL `db.Stats()` and Redis `PoolStats()`.
- [Leaked goroutines on a failed build] → Accepted (Decision 5).
- [testcontainers-go in the module graphs] → Accepted (Decision 7). Consumers don't compile it.
- [A flat `max_conns` of 10 is low for a busy service] → It's an explicit, documented default an operator raises per service, chosen over library defaults that vary by machine.

## Migration Plan

New modules, so nothing to migrate. One pull request adds all three, the docs and the constitution wording. Each module requires only published siblings, so they release together.

## Open Questions

None.

## Decided during implementation

Task 1.3 checked the pinned versions in the module cache: pgx v5.13.0, otelpgx v0.14.0, go-sql-driver/mysql v1.11.0, otelsql v0.44.0, go-redis v9.24.1 and redisotel v9.24.1.

- **otelpgx, statements and parameters.** SQL text is on by default (`logSQLStatement`); the only knob is `WithDisableSQLStatementInAttributes`, so there's nothing to pass to keep it on. Parameters are off by default and the only knob, `WithIncludeQueryParameters(filter)`, turns them on. The Provider passes it with a filter that refuses every statement, so parameters stay off even if the default flips. Connection details (host, port, user, database) go on connect spans; no password.
- **otelpgx, metrics.** `NewTracer` with a meter provider records `db.client.operation.duration` per query, independent of pool stats, so a pool built by hand gets per-operation metrics. `RecordStats` discards the `Registration` it gets and returns only an error, so it can't be unregistered: named Postgres clients take Risks' fallback, a `RegisterCallback` reading `pool.Stat()` (acquired, idle, total and max connections, and the cumulative count and time of acquires that waited for an empty pool) under the module's own meter. pgxpool keeps no count of acquires waiting right now, so "waiting" is the cumulative count of acquires that had to wait, as `database/sql` and go-redis report it.
- **otelsql.** SQL text is on unless `SpanOptions.DisableQuery`; the Provider passes `SpanOptions{}` explicitly. otelsql has no option to record arguments, so they never go on spans. `OpenDB` with a meter provider records `db.client.operation.duration` per call. `RegisterDBStatsMetrics` returns a `metric.Registration`, so named MySQL clients use it and unregister on stop.
- **redisotel.** `WithDBStatement(false)` turns the statement off; the span is named for the command (`cmd.FullName()`), and `DefaultCommandFilter` already skips AUTH and HELLO. `InstrumentMetrics` registers the pool callbacks and the per-command hook (`db.client.connections.use_time`) together, with no way to take one without the other, so a Redis client built by hand gets spans only. A named client calls `InstrumentMetrics` as `ProvideClient` builds it (moved from `OnStart` by round 6, fix 2) with `WithCloseChan`, closed in `OnStop` or on a failed start, which unregisters the pool callbacks; the hook stays on the closed client. redisotel unregisters on a goroutine of its own once the channel closes, so a collection in the moments after stop can still see the pool. That reports pool metrics once, through redisotel, never the fallback. The pool name goes on as `pool.name` (redisotel's) and `db.client.connection.pool.name`. A cluster client registers nodes as they're created, so instrumenting at build covers every node.
- **pgx's `MinIdleConns`** exists in v5.13.0.
- **go-redis timeouts.** `ReadTimeout`/`WriteTimeout` of -1 mean no timeout; 0 means go-redis's default, which is 5s in v9.24.1, not the 3s the design assumed. `ContextTimeoutEnabled` exists and is copied to cluster and failover options by `UniversalOptions`.
- **Sentinel credentials.** go-redis builds Sentinel connections from the static `SentinelUsername` and `SentinelPassword` in `sentinelOptions`, with no credentials hook, so the Sentinel password is read once at build and doesn't rotate; the README says so. The master's credentials rotate through `CredentialsProviderContext`.
- **TLS server name.** pgx uses `ConnConfig.TLSConfig` as given, so the Provider sets `ServerName` to the host when the operator set none. go-sql-driver v1.11 sets `ServerName` to the host in `NewConnector` only when `InsecureSkipVerify` is off, and tlsconfig turns it on to verify in its own hooks, so the MySQL Provider sets it too (found by the TLS integration test). go-redis dials through `tls.Dialer`, which takes the name from the address.
- **pgx's environment.** `pgconn.ParseConfig` fills from the environment: `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER`, `PGPASSWORD`, `PGPASSFILE`, `PGAPPNAME`, `PGCONNECT_TIMEOUT`, `PGSSLMODE`, `PGSSLKEY`, `PGSSLCERT`, `PGSSLCERTMODE`, `PGSSLSNI`, `PGSSLROOTCERT`, `PGSSLPASSWORD`, `PGSSLNEGOTIATION`, `PGTARGETSESSIONATTRS`, `PGSERVICE`, `PGSERVICEFILE`, `PGTZ`, `PGOPTIONS`, `PGMINPROTOCOLVERSION`, `PGMAXPROTOCOLVERSION`, `PGCHANNELBINDING` and `PGREQUIREAUTH`, and from `~/.pgpass`, `~/.pg_service.conf` and `~/.postgresql/`. Decision 4's claim that `sslmode=disable` reads no certificate file is wrong: `configTLS` reads `sslrootcert` before it looks at the mode, so `PGSSLROOTCERT` naming a missing file fails even with `disable`. An invalid `PGPORT`, `PGSSLCERTMODE`, `PGCONNECT_TIMEOUT`, `PGTARGETSESSIONATTRS`, protocol version, `PGCHANNELBINDING` or `PGREQUIREAUTH` fails the parse too, an empty `user` triggers the OS user lookup, and an empty password reads `.pgpass`. So instead of `"sslmode=disable"` alone, the Provider parses a connection string that pins every one of those keys (`host`, `port`, `user`, `dbname`, `password`, `passfile`, `sslmode=disable`, `sslrootcert`, `sslcert`, `sslkey`, `sslcertmode`, `sslnegotiation`, `connect_timeout`, `target_session_attrs`, both protocol versions, `channel_binding`, `require_auth`), each beating the environment, then overwrites the fields the Config owns as Decision 4 lists. A probe with every variable above set to a hostile or invalid value parsed and kept the pinned values. What remains: `defaultSettings` stats (never reads) `~/.postgresql/postgresql.crt`, `postgresql.key` and `root.crt`, and **`PGSERVICE` can't be pinned**, since the key's presence alone makes pgx read the service file (`PGSERVICEFILE`, or `~/.pg_service.conf`), failing the build when the file or the service is missing. When it exists, its settings sit under the pinned ones, so the only ones that reach a client are those the Config doesn't own: pgx's `statement_cache_capacity`, `description_cache_capacity` and `default_query_exec_mode`, the pool's `pool_min_conns`, and the Kerberos names. The Provider resets `MinConns`, `MaxConnLifetimeJitter` and the Kerberos names; pgx's three cache settings it leaves, since pgx exports no defaults to reset them to. `PGSERVICE` was put to Saif, who chose to fail the build rather than document an exception (below).
- **`PGSERVICE` fails the build (Saif's choice).** The Provider refuses to build while `PGSERVICE` or `PGSERVICEFILE` is set, even to an empty string, with the exported `ErrServiceEnvironment` naming the variable and never its value. The check runs before `ParseConfig`, so pgx never reads the service file. The postgresclient spec gains a scenario for it.
- **Driver logs go to the app's logger (Saif's choice).** go-sql-driver's `Config.Logger` is set per connector to an adapter over the pool's logger (`mysql driver` at Warn, the line as `text`), so nothing process-wide is set. go-redis takes its logger only through `redis.SetLogger`, so redisclient keeps a package-level registry of installed loggers, an explicit exception to the no-global-mutable-state red line granted by Saif for this change. It copies telemetry's error sink (`telemetry/sink.go`): `InstallLogger` returns an uninstall function, records go to the most recently installed logger still installed, and once none is left go-redis's own default logger is put back with `logging.Enable` (the repo's depguard bans the standard `log` package, so the module doesn't build a copy of it). Module installs the app's logger in `OnStart` and uninstalls it in `OnStop`, and named clients depend on the install so it starts before them and stops after them; with no logger in the graph nothing is installed. Without fx nothing is installed and the README shows the call. No linter flags `redis.SetLogger`, so the call carries a comment naming the exception rather than a nolint directive, which nolintlint would report as unused.

## Review fixes

Round 1 (each found by review, confirmed with a test that failed first):

1. TLS to an IP host with no server_name failed every handshake with tlsconfig's `ErrNoServerName`: its verifier takes the name from `ClientConfig.ServerName` when the config is built, crypto/tls sends no SNI for an IP address, and setting `ServerName` on the built config afterwards never reached it. postgresclient and mysqlclient now copy the host into `server_name` before the build, and redisclient does for a single node. A cluster's or Sentinel's nodes are dialled at addresses only known later, so for nodes announced by IP the README requires a shared `server_name`, as Decision 4 said.
2. mysqlclient marked every call with arguments as failed: go-sql-driver answers `driver.ErrSkip` (with `InterpolateParams` off) so database/sql prepares instead, and otelsql recorded it as an error span and an `error.type` measurement. `SpanOptions.DisableErrSkip` and `WithDisableSkipErrMeasurement(true)` are now set.
3. redisclient's `hostname_port` tag rejected every IPv6 address and accepted `:6379`. Addresses are now checked in `Validate` with `net.SplitHostPort` (non-empty host, port 1 to 65535), under `addrs[i]` with the new `ErrInvalidAddress`. Being in `Validate`, an address problem is reported once the tags pass, like the other combinations. postgresclient and mysqlclient already took an IPv6 host; tests now pin it.
4. redisclient connected a `user` with no password as the default user, since go-redis skips AUTH without `AuthEmptyPassword`; likewise `sentinel_user`. Both now authenticate with an empty password.
5. redisclient's `ProvideClient` needed the unexported logger install only `Module` provides; it's now optional, and the README says go-redis's logger is installed only when `Module` is listed.

Round 2:

1. A named client whose start failed was never closed, since fx runs no `OnStop` for a hook whose `OnStart` failed, so its health check and dialers kept dialling the dead host. Every error path in `start` now closes the pool or client before returning.
2. mysqlclient's "times scan in UTC" only held on a server whose session time zone was UTC: the server hands a TIMESTAMP over in the session's zone and the driver labels it UTC. Each connection now sets `time_zone` to `'+00:00'` unless `params.time_zone` overrides it, which the README documents along with the shift an override brings.
3. postgresclient's stop waited in `pgxpool.Close` for every acquired connection, so a held one kept its `OnStop` from ever returning. fx gives up at its deadline either way and stops running the remaining hooks, so the gain is that the hook returns, with an error naming the client that fx records, and doesn't leak a goroutine blocked for good; the pool closes in the background once the connection is released. `database/sql`'s `Close` and go-redis's don't wait, so mysqlclient and redisclient were left as they are.
4. redisclient's address and TLS checks sat in `Config.Validate`, which configvalidator skips while any tag beneath the Config fails, so problems came in batches. A root `Validate` owns its whole branch, so the topology fields (`addrs`, `master_name`, `cluster`, `sentinel_user`, `sentinel_password`, `database`) moved into a `Topology` struct, a named field squashed into `Config` (its keys stay top-level: mapstructure decodes, and configvalidator keys, a squash tag on a named field as on an embedded one, which a load through configloader of a YAML section with a negative connect_timeout and a database on a cluster confirmed, reporting both at once under the section's keys). `Topology` carries no validate tags, so its `Validate` always runs and checks the addresses, the database and the combinations, reporting no addresses and a negative database as the tags would have. `Config.Validate` is gone, so tls validates in its own branch as in postgresclient and mysqlclient. A Go caller now writes `Topology: redisclient.Topology{Addrs: ...}`.
5. The redisclient README gained an `ErrInvalidAddress` row and names it in the validation paragraph.

Round 3:

1. With redisclient's pool saturated, a command failed with `ErrPoolTimeout` after go-redis's 30s whatever its context allowed: go-redis sets `PoolTimeout` to the read timeout and a second only when that's positive, and the module's -1 landed in the 30s branch. go-redis has no value for no limit, so the Provider sets `PoolTimeout` to a hundred years, leaving the wait to the context as "bounded by its own context" intends, read timeout or not.
2. redisclient's last uninstall calls `logging.Enable()`, so a logger the app set before, or `logging.Disable()`, gives way to go-redis's default; go-redis has no getter to restore it from. InstallLogger's godoc and the README say so.
3. mysqlclient looked `time_zone` up case-sensitively, so `TIME_ZONE` got the UTC default beside it, and UTC won. MySQL's variable names aren't case-sensitive; the lookup now uses `strings.EqualFold`.
4. The PGSERVICE check reads the environment, which the constitution allowed only telemetry. Saif chose the check, so `openspec/config.yaml` now records it beside telemetry's exception.
5. Task 2.3's text still described parsing an empty string; it now names the pinned connection string and the `ErrServiceEnvironment` check. Round-2 fix 4 no longer cites a local-only path.

Round 4:

1. Parameter values reached spans through error messages: otelpgx records the error and sets its message as the status description, otelsql records the error, and database errors often repeat the offending value ("Duplicate entry 'alice@example.com' for key 'users.email'", "invalid input syntax for type uuid: \"tenant-42-secret\""). Saif's decision: record only the error code. otelsql's hooks can only skip recording, status included, or add attributes, and otelpgx has no hook, so each module hands its instrumentation a tracer provider wrapper (`spanerrors.go`) whose spans record a code-only error in place of the real one (`SQLSTATE 22P02`, `MySQL error 1062`, a plain `postgres error` or `mysql error` without a code, a context error as itself) and set the status with no description. otelpgx adds `pgx.sql_state` itself; mysqlclient adds `db.response.status_code` through otelsql's span-error attributes getter. The caller still gets the full error. Both specs' instrumentation requirements say so.
2. redisclient's `ProviderParams.MeterProvider` fed no metrics on the Provider path and only decided whether a no-op tracing hook was installed. It's gone: the Provider traces only when `TracerProvider` is set, and `ProvideClient` keeps taking the graph's `metric.MeterProvider` for named clients' metrics. The redisclient spec's instrumentation requirement says the meter provider is for named clients.
3. `min_idle_conns` above the resolved `max_conns` passed validation in postgresclient and redisclient, keeping every connection open. Both `PoolConfig`s lost their validate tags for a `Validate` that checks the negatives (reported as the gte tag would) and the new `ErrMinIdleConnsAboveMaxConns` under `pool.min_idle_conns`, running alongside the tags as round 2 did for `Topology`.
4. **Zero means the default, a deliberate exception.** The constitution says not to pair a `Default*` constant with zero where zero is a legitimate value, and zero is a real setting for `max_idle_conns` (none, or no limit in go-redis) and the lifetimes and idle times (no limit). Saif chose "zero means the default" in explore so every key reads the same way and a config with a key left out is predictable. Each README says how close an operator can get: `max_idle_conns` 1 is the fewest idle connections, and a lifetime or idle time can't be turned off, only set long, such as `8760h`.

Round 5:

1. redisclient let `min_idle_conns` exceed the resolved `max_idle_conns`, and go-redis then closes each connection returned past `MaxIdleConns` and dials again to refill `MinIdleConns`, over and over. `PoolConfig.Validate` reports it under `pool.min_idle_conns` with the new `ErrMinIdleConnsAboveMaxIdleConns`.
2. **Cluster and Sentinel timeouts (Saif's choice).** With no read timeout, go-redis's own work on a cluster or Sentinel topology, a slot reload after MOVED or Sentinel discovery, runs on `context.Background()` with no deadline at all, so a half-open connection could hang it for good and stop the cluster map refreshing. A single node keeps no read or write timeout; for several addresses, the cluster flag or a master name, an unset `read_timeout` or `write_timeout` is `DefaultTopologyTimeout`, 30s. An operator running long blocking commands on a cluster raises it. This refines Decision 2's "no read or write timeouts by default" for those topologies; the spec's defaults requirement says both.
3. go-redis tries a failed dial `DialerRetries` times, 5 by default, each with the full `DialTimeout`. `DialerRetries` is the attempt count including the first in v9.24.1, so the Provider sets 1, and `connect_timeout` bounds opening a connection.
4. Module's godoc named the meter provider and left out the logger install; it now names what the Provider takes, what named clients take and the InstallLogger hook.
5. `docs/data-clients.md` claimed the 10-idle default everywhere; pgxpool has no such limit, so it now says MySQL and Redis.

Round 6:

1. Redis spans could carry keys and values through errors: redisotel records the error and sets its message as the status description, and error replies can repeat arguments ("ERR unknown command 'JSON.SET', with args beginning with: 'session:42' ..."). Saif's code-only decision for SQL applies: redisclient hands redisotel the same kind of tracer-provider wrapper, whose spans record the reply's prefix (ERR, WRONGTYPE, NOPERM) as `db.response.status_code` and as a code-only exception, with a status that has no description. The redisclient spec's spans requirement says so.
2. A named Redis cluster client missed pool metrics for nodes created before `OnStart`: redisotel's `InstrumentMetrics` hooks `OnNewNode` only from the call on, and fx runs every injecting constructor before start. `ProvideClient` now instruments as it builds the client, closing the unregister channel on stop or a failed start, and closing the client if instrumenting fails. Pool metrics are still reported once, through redisotel. Like the goroutines in Decision 5, an app that fails between the build and its start leaves the registration behind until the process exits.
3. mysqlclient's address-naming connector sat inside otelsql's, so otelsql recorded `error.type` `*fmt.wrapError` for every failed connect. otelsql only builds its connector in `OpenDB` or from a driver's `OpenConnector`, so the mysql connector is handed to `otelsql.WrapDriver` as a driver whose `OpenConnector` returns it, and the address connector wraps otelsql's from outside. Callers still see the address; otelsql records the driver's own type.
4. The root README, redisclient's README and its package doc still said every command was bounded by its context alone; they now say a cluster or Sentinel is also bounded by `DefaultTopologyTimeout` unless a timeout is set.
5. Named clients take `metric.MeterProvider` as an optional parameter of `ProvideClient`'s constructor in all three modules, since only they report pool metrics. The constitution's instrumentation bullet now allows a provider in "the constructor of what it instruments" beside Params and ProviderParams.

Round 7:

1. A set but empty Redis password (an empty secret file, one truncated mid-rotation) skipped AUTH, since go-redis sends it only for a non-empty password or a user with `AuthEmptyPassword`, and the client ran as the default user. `AuthEmptyPassword` is now on whenever `user` is set, and `SentinelAuthEmptyPassword` whenever `sentinel_user` is.
2. redisclient took a reply's first word as its code whatever it was, so a reply with no code, such as a Lua script's `redis.error_reply("alice@example.com not allowed")`, put data on the span. A word counts as a code only when it's upper-case letters, digits and underscores starting with a letter; otherwise the span records a plain `redis error`.
3. go-redis sets socket deadlines from `ctx.Deadline()` alone, so on a single node with no read timeout a context cancelled without a deadline doesn't interrupt a blocking read. The defaults stay; the godoc, config comments, READMEs and docs now say a command is bounded by its context's deadline, and that cancelling a context with none doesn't stop a blocking read.
4. The redisotel bullet under "Decided during implementation" now says `InstrumentMetrics` runs at build, as round 6 fix 2 moved it.
5. redisclient's logger comments narrated the change; they now keep only the reason, that go-redis takes its logger no other way than process-wide.
6. mysqlclient's comma-ok assertion on otelsql's driver guarded a case that can't happen; it's a direct assertion now.

## Rollup at archive

`docs/data-clients.md` is written in this change (task 1.2) with Decisions 2, 3, 5 and 6. At archive, check it still matches what was built.

## Outcome

What happened against this design, recorded at archive (2026-12-07):

- Shipped in one pull request: postgres/postgresclient, mysql/mysqlclient and redis/redisclient at 0.1.0, docs/data-clients.md, and the constitution's instrumentation and environment wording.
- Saif's decisions during implementation:
  - PGSERVICE or PGSERVICEFILE set fails the build;
  - driver logs go through the app's logger, Redis through a process-wide install as an explicit exception to the no-global-state rule;
  - failed operations record only the error code on spans;
  - cluster and Sentinel Redis clients default to 30s read and write timeouts.
- Deviations and review fixes: see "Decided during implementation" and the seven rounds under "Review fixes". The review ended at its seven-round cap with no finding left open.
- Durable rationale is in docs/data-clients.md.
- Follow-ups left open:
  - Sentinel has no integration test;
  - a TLS cluster behind a managed endpoint is untested;
  - amqp/amqpclient is the next change.
