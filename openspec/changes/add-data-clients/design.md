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

(Filled in by task 1.3 and the implementation.)

## Rollup at archive

`docs/data-clients.md` is written in this change (task 1.2) with Decisions 2, 3, 5 and 6. At archive, check it still matches what was built.
