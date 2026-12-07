# postgres/postgresclient

Postgres connection pools for an fx app, as the `*pgxpool.Pool` sqlc's pgx mode takes. An app declares its pools once, by name, and each is built only where it's injected, pinged when the app starts and closed when it stops; a pool built by hand through the Provider, such as one per tenant, belongs to its caller. Settings come from operator config alone, never from the PG* environment variables, the password is re-read for every new connection, TLS rotates through [tls/tlsconfig](../../tls/tlsconfig/README.md), and pools are instrumented when the app has telemetry.

## Configuration

One Config per pool, as separate fields: there's no connection string. configloader validates it when it loads it; the Provider validates the Config it's handed too.

| Field | Type | Description |
|-------|------|-------------|
| host | string | The server's host name or IP address. Required. |
| port | int | The server's port, 0 to 65535. Zero means 5432. |
| user | string | The role the pool connects as. Required, so the OS user is never the default. |
| password | configvalue.String | The user's password, or a file: URI. Re-read for every new connection, so a rotated file is picked up without a restart. Unset sends none, for trust or certificate authentication. |
| database | string | The database to connect to. Empty means the server's default, a database named after the user. |
| params | map of strings | Runtime parameters sent as each connection opens, such as application_name or search_path. |
| tls | tlsconfig.ClientConfig | Sets the pool's TLS settings when enabled, re-reading the CA and key pair as they rotate. Its problems are reported under tls. See [tls/tlsconfig](../../tls/tlsconfig/README.md) for its fields. |
| connect_timeout | duration | Bounds opening a connection, the TLS handshake and authentication included. Zero means 10s. |
| pool | PoolConfig | The pool's limits. See below. |

A missing host or user, a port out of range, a negative timeout or limit, and a min_idle_conns above max_conns, or its default of 10, with ErrMinIdleConnsAboveMaxConns, each fail validation under their own key. Every problem is reported at once: a failing key never hides the tls section's.

**No read or write timeout.** A query is bounded by its own context. Pass one with a deadline.

**TLS never falls back to plaintext.** With tls enabled, a handshake that fails, or a server that refuses TLS, fails the connection. The server is verified against host unless server_name is set, so a host given as an IP address needs a certificate carrying that address, or a server_name the certificate carries. With tls disabled the pool connects in plaintext only.

**The environment is ignored.** pgx reads the PG* environment variables, ~/.pgpass, ~/.pg_service.conf and ~/.postgresql while it parses a config. The Provider pins every setting those could supply, so none of them changes a pool or fails its build: host, port, user, database, password, passfile, every sslmode and certificate setting, sslnegotiation, connect_timeout, target_session_attrs, the protocol versions, channel_binding, require_auth, and the runtime parameters, which are the params key's alone. PGAPPNAME, PGOPTIONS and PGTZ don't reach the server. PGSERVICE alone can't be pinned, since pgx reads the service file it names whatever the connection string says, so the Provider refuses to build while PGSERVICE or PGSERVICEFILE is set, even to an empty string, failing with ErrServiceEnvironment naming the variable. Unset them in the service's environment.

### pool

| Field | Type | Description |
|-------|------|-------------|
| max_conns | int | The most connections the pool holds, in use and idle; an acquire over the limit waits. Zero means 10. |
| min_idle_conns | int | The fewest idle connections the pool keeps open, dialled in the background as soon as the pool is built. Zero keeps none. |
| conn_max_lifetime | duration | How long a connection is kept after it opens. Zero means 30m. |
| conn_max_idle_time | duration | How long an idle connection is kept. Zero means 5m. |
| health_check_period | duration | The interval between checks of idle connections. Zero means 1m. |

**The defaults are flat.** pgxpool's own default for max_conns follows the CPU count; this one is 10 on every machine. Raise it for a busy service.

**Zero always means the default.** pgx reads a zero lifetime or idle time as its own setting, but here zero means the default, so every setting reads the same way. There's no way to turn conn_max_lifetime, conn_max_idle_time or health_check_period off: set a long duration, such as 8760h, instead. [docs/data-clients.md](../../docs/data-clients.md#one-shape-one-set-of-keys) says why.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the Provider. Builds no pool itself. Takes the app's *slog.Logger, trace.TracerProvider and metric.MeterProvider when it has them. |
| ProvideClient | Provides a pool under a name, built through the app's Provider with WithName from the Config a constructor returns, optionally with an error. Nothing is built, and no file read, unless something injects the pool. Pings it when the app starts, so an unreachable server or rejected credentials fail startup, closing it again when the start fails, and closes it when the app stops. Stop returns when its context ends, naming the pool, even while a connection is still held; the pool then closes once it's released. With a metric.MeterProvider in the graph, the pool reports its connections from start to stop. Every failure names the pool. Fails startup with ErrInvalidName for an invalid name, and when a name is provided twice. Further fx annotations apply to the constructor after its own. |
| NameTag | Returns the name tag a pool is provided under: name:"postgresclient:client:NAME". |
| Provider | Builds a *pgxpool.Pool from a Config and any Options. Validates the Config, reads the password and the TLS material, which are then re-read, and fails for material that can't be loaded, and with ErrServiceEnvironment while PGSERVICE or PGSERVICEFILE is set. Pings nothing and registers nothing: the caller closes the pool. Skips a nil Option. |
| Option | A per-build setting of a Provider. |
| WithName | Names the pool: every record it logs, the password's and tlsconfig's included, carries the name as client. An empty name adds nothing. ProvideClient passes it for every pool. |
| WithReloadInterval | Sets the least time between checks of the pool's password and TLS files for changes. Zero means 30s. A negative interval fails the build of a pool with a password or TLS enabled. Developer wiring, not operator config: under fx, set it through a decoration of the Provider. |
| ProviderParams | NewProvider's input: an optional Logger, and the optional providers that instrument the pools. |
| ProviderParams.Logger | Receives the pools' records: the password's and tlsconfig's, as they load and rotate. Nil discards them. |
| ProviderParams.TracerProvider | Starts a client span for every query, batch, copy, prepare and connection when set. Under fx, the app's trace.TracerProvider, when there is one. |
| ProviderParams.MeterProvider | Records the database client operation duration for every query when set. Under fx, the app's metric.MeterProvider, when there is one. With either set the pools are instrumented, the absent one a no-op, never OpenTelemetry's global; with neither set they aren't. |
| NewProvider | Returns a Provider whose pools log through ProviderParams.Logger and are instrumented through its providers. |
| Config | A pool's operator settings. Its fields are checked by validate tags, its tls section by its own Validate and its pool section by PoolConfig.Validate, so every problem is reported together. |
| PoolConfig | The pool section: the max_conns, min_idle_conns, conn_max_lifetime, conn_max_idle_time and health_check_period keys above. |
| PoolConfig.Validate | Returns every problem with the pool section, each under its key: a negative limit or duration, and ErrMinIdleConnsAboveMaxConns. It carries no validate tags, so it runs alongside the rest of the Config's checks. |
| DefaultPort | 5432, used when port is zero. |
| DefaultConnectTimeout | 10s, used when connect_timeout is zero. |
| DefaultMaxConns | 10, used when max_conns is zero. |
| DefaultConnMaxLifetime | 30m, used when conn_max_lifetime is zero. |
| DefaultConnMaxIdleTime | 5m, used when conn_max_idle_time is zero. |
| DefaultHealthCheckPeriod | 1m, used when health_check_period is zero. |
| ErrServiceEnvironment | Fails a pool's build while PGSERVICE or PGSERVICEFILE is set. Carries the variable's name, never its value. |
| ErrMinIdleConnsAboveMaxConns | A min_idle_conns above max_conns, or its default, which would keep every connection open. |
| ErrInvalidName | A ProvideClient name that's empty or holds a character other than a letter, a digit, -, _ or the full stop. Carries the name. |

## Usage

### Standalone

Build a pool through a Provider and close it when you're done with it. Nothing connects until the first query:

```go
p := postgresclient.NewProvider(postgresclient.ProviderParams{Logger: logger})

pool, err := p(postgresclient.Config{
	Host:     "orders-db.internal",
	User:     "orders",
	Password: configvalue.Literal(password),
	Database: "orders",
}, postgresclient.WithName("orders"))
if err != nil {
	return err
}
defer pool.Close()

queries := db.New(pool) // sqlc's generated code takes the pool as it is
```

The Provider is how an app holds one pool per tenant: build each as its tenant is first seen and close it when the tenant goes. The module keeps nothing for a pool it didn't provide, so closing it is all the clean-up there is. A pool built by hand reports no pool metrics, since the module can't tell when it's closed.

The pool returns pgx's errors as they are. To match a failure by name, such as a unique violation, and see whether it's worth retrying, pass them through [postgres/postgresfaults](../postgresfaults/README.md) where the query is made.

### With fx

A module that owns a database owns its pool. Its `Module` provides the pool with `ProvideClient` and a constructor that returns the pool's Config, usually embedded in the module's own:

```go
package orders

// Config is the orders module's operator config: its pool's settings.
type Config struct {
	DB postgresclient.Config `mapstructure:"db"`
}

var Module = fx.Module("orders",
	postgresclient.ProvideClient("orders", func(c Config) postgresclient.Config {
		return c.DB
	}),
	fx.Provide(fx.Annotate(NewRepository, fx.ParamTags(postgresclient.NameTag("orders")))),
)

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{queries: db.New(pool)}
}
```

The app lists `postgresclient.Module` once. A command that never injects the pool never builds it, never reads its files and never connects:

```toml
[orders.db]
host = "orders-db.internal"
user = "orders"
password = "file:///var/run/secrets/orders-db/password"
database = "orders"

[orders.db.params]
application_name = "orders"

[orders.db.tls]
enabled = true
ca = "file:///etc/orders-db/ca.pem"

[orders.db.pool]
max_conns = 25
```

#### Health checks

The module adds no check of its own. Wire one with [httphealth](../../http/httphealth/README.md)'s `ProvideCheck` and the pool's ping. Ping with an unsampled span context, so readiness probes every few seconds don't each start a trace under a parent-based sampler; an invalid span context wouldn't do, since it counts as no parent:

```go
httphealth.ProvideCheck("orders-db", func(p struct {
	fx.In

	Pool *pgxpool.Pool `name:"postgresclient:client:orders"`
}) httphealth.CheckFunc {
	return func(ctx context.Context) error {
		return p.Pool.Ping(unsampled(ctx))
	}
})

// unsampled returns ctx carrying a valid span context with the sampled flag cleared.
func unsampled(ctx context.Context) context.Context {
	var traceID trace.TraceID

	var spanID trace.SpanID

	_, _ = rand.Read(traceID[:])
	_, _ = rand.Read(spanID[:])

	return trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID,
		SpanID:  spanID,
	}))
}
```

#### Goroutines start when a pool is built

pgxpool starts its health check as the pool is built, and a non-zero min_idle_conns dials straight away. A named pool is built when something injects it, before the app starts, so an app that fails between the build and its start leaves those goroutines running until the process exits. [docs/data-clients.md](../../docs/data-clients.md#goroutines-start-when-a-pool-is-built) says why the build isn't deferred.

#### Instrumentation

When the app provides a `trace.TracerProvider` or a `metric.MeterProvider`, as [telemetry](../../telemetry/README.md)'s modules do, every pool the Provider builds is instrumented through otelpgx: each query, batch, copy, prepare and connection gets a client span, a child of the span in the query's context, and the `db.client.operation.duration` metric. A pool built by hand is instrumented the same way when its `ProviderParams` sets either. Pools propagate no trace context to the server, so the module takes no propagator.

Spans carry the SQL text, never the query's parameters, which carry the data. A failed query's span records the error's SQLSTATE, as pgx.sql_state and as the recorded exception, with an error status, never the error's message: a Postgres error often repeats the offending value, such as an invalid uuid or a duplicate key. A failure with no SQLSTATE records as a plain postgres error, and a cancelled or expired context as itself. Connection spans carry the host, port, user and database, never the password.

A named pool also reports its connections while the app runs, through the app's `metric.MeterProvider`, with `db.client.connection.pool.name` set to its name: `pgxpool.acquired_connections`, `pgxpool.idle_connections`, `pgxpool.total_connections`, `pgxpool.max_connections`, and the cumulative count and time of acquires that waited for an empty pool, `pgxpool.empty_acquire` and `pgxpool.empty_acquire_wait_time`. They're unregistered when the pool closes. [docs/data-clients.md](../../docs/data-clients.md#pool-metrics-are-for-named-clients-only) says why a pool built by hand has none.

#### Decorating the Provider

Every pool `ProvideClient` provides is built through the Provider, so an `fx.Decorate` of the Provider at the app's root applies to every pool. It's how fx-built pools get per-build options, such as a shorter reload interval:

```go
fx.Decorate(func(p postgresclient.Provider) postgresclient.Provider {
	return func(cfg postgresclient.Config, opts ...postgresclient.Option) (*pgxpool.Pool, error) {
		return p(cfg, append(opts, postgresclient.WithReloadInterval(10*time.Second))...)
	}
})
```

#### Logging

Records go through the app's `*slog.Logger`, each carrying the pool's name as `client`: `postgres password loaded` and `postgres password reloaded` at Info as a file-backed password loads and rotates, and `reading postgres password failed, keeping the last good one` at Warn, naming the file and never the password, and tlsconfig's as the TLS material does. The pool logs nothing per query; tracing and metrics need none.
