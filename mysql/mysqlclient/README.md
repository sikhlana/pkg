# mysql/mysqlclient

MySQL connection pools for an fx app, as database/sql's `*sql.DB` over go-sql-driver/mysql, which sqlc's database/sql mode takes. An app declares its pools once, by name, and each is built only where it's injected, pinged when the app starts and closed when it stops; a pool built by hand through the Provider, such as one per tenant, belongs to its caller. Each pool is built from a Spec: the operator's Config, as separate fields rather than a DSN, and the developer's Settings. The password is re-read for every new connection, TLS rotates through [tls/tlsconfig](../../tls/tlsconfig/README.md), times scan in UTC, and pools are instrumented when the app has telemetry.

## Configuration

One Config per pool, as separate fields: there's no DSN. configloader validates it when it loads it; the Provider validates the Config it's handed too. The session variables, timeouts and connection lifetimes aren't operator config: they're the developer's Settings, beside the Config in the pool's Spec (see Usage).

Upgrading to 0.3.0: `params`, `connect_timeout`, `read_timeout`, `write_timeout`, `pool.conn_max_lifetime` and `pool.conn_max_idle_time` are no longer config keys. Set them in code, as `Settings.Params`, `Settings.ConnectTimeout`, `Settings.ReadTimeout`, `Settings.WriteTimeout`, `Settings.Pool.ConnMaxLifetime` and `Settings.Pool.ConnMaxIdleTime` in the Spec the pool's constructor returns, or leave them unset for the same defaults as before. Remove them from the config file, where they fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_ORDERS_DB_READ_TIMEOUT`: a stale variable is ignored without a word. ProvideClient's constructor now returns a `mysqlclient.Spec` rather than a Config, and one still returning the Config fails startup with ErrInvalidBuild; the Provider takes a Spec too, and `WithReloadInterval` is `Settings.ReloadInterval`, set per pool. Pool names are now lowercase letters, digits, `-` and `_`: a name with a capital or a full stop fails startup with ErrInvalidName.

| Field | Type | Description |
|-------|------|-------------|
| host | string | The server's host name or IP address. Required. |
| port | int | The server's port, 0 to 65535. Zero means 3306. |
| dialer | string | The one of the app's dialers that every connection goes through, where host is then resolved. Unset connects directly. See Through a dialer below. |
| user | string | The account the pool connects as. |
| password | configvalue.String | The user's password, or a file: URI. Re-read for every new connection, so a rotated file is picked up without a restart. Unset sends none. |
| database | string | The default database of every connection. Empty selects none. |
| tls | tlsconfig.ClientConfig | Sets the pool's TLS settings when enabled, re-reading the CA and key pair as they rotate. Its problems are reported under tls. See [tls/tlsconfig](../../tls/tlsconfig/README.md) for its fields. |
| pool | PoolConfig | The pool's size limits. See below. |

A missing host, a port out of range, and a negative limit each fail validation under their own key. Every problem is reported at once: a failing key never hides the tls section's.

**No read or write timeout by default.** Unless the Settings set one, a query is bounded by its own context, which the driver honours. Pass one with a deadline.

**TLS.** With tls enabled, a handshake that fails fails the connection; there's no fallback to plaintext. The server is verified against host unless server_name is set, so a host given as an IP address needs a certificate carrying that address, or a server_name the certificate carries. The TLS settings go on the pool's own driver config: the driver's global registry of named TLS configs is never used.

**Times scan in UTC.** DATETIME and TIMESTAMP columns scan into `time.Time` in UTC, as sqlc's generated code expects. That's how the code scans, so it can't be changed. The server hands a TIMESTAMP over in the session's time zone, so each connection sets time_zone to '+00:00' and TIMESTAMPs scan as the instants they hold whatever the server's own zone. Settings.Params can set time_zone, matched in any case, to override it, but TIMESTAMPs then scan shifted by that zone's offset, labelled UTC. DATETIME columns hold no zone and scan as written.

**Through a dialer.** With dialer set, every connection goes through the dialer of that name, within the same connect timeout. The process doesn't look up host itself: the dialer's far side does, so a name that exists only there works. TLS still verifies the server against host unless server_name is set. A name the app has no dialer for fails the build under dialer, naming the ones there are, and nothing falls back to a direct connection. Before it reuses a direct connection, the driver asks its socket whether the server has closed it, and has database/sql take another if so. A connection that shares a tunnel has no socket of its own, so the client checks it instead, by reading for up to 5ms once it has been idle for a second. One that's reused within a second isn't checked, so if the server closed it in that second, one query still fails, with the driver's ErrInvalidConn. [dialer](../../dialer/README.md) says how the operator defines one, and how the app lists the ways out it may use.

### pool

| Field | Type | Description |
|-------|------|-------------|
| max_conns | int | The most open connections the pool holds, in use and idle; a query over the limit waits. Zero means 10. |
| max_idle_conns | int | The most idle connections the pool keeps, never more than max_conns. Zero means 10. |

**The defaults are flat.** database/sql opens connections without limit by default; this pool holds 10 on every machine. Raise it for a busy service.

**Zero always means the default.** database/sql reads zero as no idle connections, or no limit on a lifetime, but here zero means the default, so every setting reads the same way. There's no way to keep no idle connections: max_idle_conns 1 is the fewest. Nor to turn Settings.Pool.ConnMaxLifetime or ConnMaxIdleTime off: set a long duration, such as 8760h, instead. [docs/data-clients.md](../../docs/data-clients.md#one-shape-one-set-of-keys) says why.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the Provider. Builds no pool itself. Takes the app's *slog.Logger, [dialer](../../dialer/README.md)'s *Dialers, trace.TracerProvider and metric.MeterProvider when it has them. |
| ProvideClient | Provides a pool under a name, built through the app's Provider with WithName from the Spec a constructor returns, optionally with an error; a constructor returning anything else, the Config alone included, fails startup with ErrInvalidBuild, naming the pool. Nothing is built, and no file read, unless something injects the pool. Pings it when the app starts, so an unreachable server or rejected credentials fail startup, closing it again when the start fails, and closes it when the app stops. With a metric.MeterProvider in the graph, the pool reports its connections from start to stop. Every failure names the pool. Fails startup with ErrInvalidName for an invalid name, and when a name is provided twice. Further fx annotations apply to the constructor after its own. |
| NameTag | Returns the name tag a pool is provided under: name:"mysqlclient:client:NAME". |
| Provider | Builds a *sql.DB from a Spec and any Options. Validates the Spec's Config, then checks its Settings, naming each problem's field path, such as Settings.ReadTimeout; reads the password and the TLS material, which are then re-read, and fails for material that can't be loaded. Pings nothing and registers nothing: the caller closes the pool. A failure to connect names the server's address. Skips a nil Option. |
| Option | A per-build option of a Provider. |
| WithName | Names the pool: every record it logs, the password's and tlsconfig's included, carries the name as client. An empty name adds nothing. ProvideClient passes it for every pool. |
| ProviderParams | NewProvider's input: an optional Logger, the app's optional Dialers, and the optional providers that instrument the pools. |
| ProviderParams.Logger | Receives the pools' records: the password's and tlsconfig's, as they load and rotate, and the driver's own log output. Nil discards them. |
| ProviderParams.Dialers | The app's dialers, one of which a Config may name. Under fx, [dialer](../../dialer/README.md)'s, when the app lists its Module. Nil is an app with none. |
| ProviderParams.TracerProvider | Starts a client span for every query, statement, transaction and connection when set. Under fx, the app's trace.TracerProvider, when there is one. |
| ProviderParams.MeterProvider | Records the database client operation duration for every call when set. Under fx, the app's metric.MeterProvider, when there is one. With either set the pools are instrumented, the absent one a no-op, never OpenTelemetry's global; with neither set they aren't. |
| NewProvider | Returns a Provider whose pools log through ProviderParams.Logger and are instrumented through its providers. |
| Spec | What a pool is built from: the operator's Config and the developer's Settings, embedded. ProvideClient's constructor returns it, and the Provider takes it. |
| Spec.Config | The pool's operator settings. |
| Settings | A pool's developer settings, the same in every environment. Each zero field means its default. Checked by the Provider, which names each problem's field path. |
| Settings.Params | Session variables set as each connection opens, such as time_zone or sql_mode, with values as MySQL's SET takes them: a string quoted, such as "'+00:00'". time_zone, matched in any case, defaults to '+00:00'; see Times scan in UTC. |
| Settings.ConnectTimeout | Bounds opening a connection, from the dial to the last session variable. Zero means DefaultConnectTimeout. |
| Settings.ReadTimeout | Bounds each read from a connection. Zero means none. |
| Settings.WriteTimeout | Bounds each write to a connection. Zero means none. |
| Settings.Pool | How long the pool keeps its connections. |
| Settings.ReloadInterval | The least time between checks of the pool's password and TLS files for changes. Zero means 30s. A negative interval fails the build, naming Settings.ReloadInterval. |
| PoolSettings | How long a pool keeps its connections: ConnMaxLifetime, how long a connection is kept after it opens, zero meaning DefaultConnMaxLifetime, and ConnMaxIdleTime, how long an idle one is kept, zero meaning DefaultConnMaxIdleTime. |
| Config | A pool's operator settings. Its fields are checked by validate tags and its tls section by its own Validate, so every problem is reported together. |
| PoolConfig | The pool section: the max_conns and max_idle_conns keys above. |
| DefaultPort | 3306, used when port is zero. |
| DefaultConnectTimeout | 10s, used when Settings.ConnectTimeout is zero. |
| DefaultMaxConns | 10, used when max_conns is zero. |
| DefaultMaxIdleConns | 10, used when max_idle_conns is zero. |
| DefaultConnMaxLifetime | 30m, used when PoolSettings.ConnMaxLifetime is zero. |
| DefaultConnMaxIdleTime | 5m, used when PoolSettings.ConnMaxIdleTime is zero. |
| ErrInvalidName | A ProvideClient name that's empty or holds a character other than a lowercase letter, a digit, a hyphen or an underscore. Names the module and the name. fxwiring's ErrInvalidName. |
| ErrInvalidBuild | A ProvideClient constructor that doesn't return a Spec, optionally followed by an error, such as one returning the Config alone. Names the pool and the types. fxwiring's ErrInvalidBuild. |

## Usage

### Standalone

Build a pool through a Provider and close it when you're done with it. Nothing connects until the first query:

```go
p := mysqlclient.NewProvider(mysqlclient.ProviderParams{Logger: logger})

db, err := p(mysqlclient.Spec{
	Config: mysqlclient.Config{
		Host:     "orders-db.internal",
		User:     "orders",
		Password: configvalue.Literal(password),
		Database: "orders",
	},
	Settings: mysqlclient.Settings{Params: map[string]string{"sql_mode": "'TRADITIONAL'"}},
}, mysqlclient.WithName("orders"))
if err != nil {
	return err
}
defer db.Close()

queries := store.New(db) // sqlc's generated code takes the *sql.DB as it is
```

The Provider is how an app holds one pool per tenant: build each as its tenant is first seen and close it when the tenant goes. The module keeps nothing for a pool it didn't provide, so closing it is all the clean-up there is. A pool built by hand reports no pool metrics, since the module can't tell when it's closed.

The pool returns the driver's errors as they are. To match a failure by name, such as a duplicate entry, and see whether it's worth retrying, pass them through [mysql/mysqlfaults](../mysqlfaults/README.md) where the query is made.

### With fx

A module that owns a database owns its pool. Its `Module` provides the pool with `ProvideClient` and a constructor that returns the pool's Spec: the Config, usually embedded in the module's own, and the module's settings for the pool, such as the session variables its queries rely on:

```go
package orders

// Config is the orders module's operator config: its pool's settings.
type Config struct {
	DB mysqlclient.Config `mapstructure:"db"`
}

var Module = fx.Module("orders",
	mysqlclient.ProvideClient("orders", func(c Config) mysqlclient.Spec {
		return mysqlclient.Spec{
			Config:   c.DB,
			Settings: mysqlclient.Settings{Params: map[string]string{"sql_mode": "'TRADITIONAL'"}},
		}
	}),
	fx.Provide(fx.Annotate(NewRepository, fx.ParamTags(mysqlclient.NameTag("orders")))),
)

func NewRepository(db *sql.DB) *Repository {
	return &Repository{queries: store.New(db)}
}
```

The app lists `mysqlclient.Module` once. A command that never injects the pool never builds it, never reads its files and never connects:

```toml
[orders.db]
host = "orders-db.internal"
user = "orders"
password = "file:///var/run/secrets/orders-db/password"
database = "orders"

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

	DB *sql.DB `name:"mysqlclient:client:orders"`
}) httphealth.CheckFunc {
	return func(ctx context.Context) error {
		return p.DB.PingContext(unsampled(ctx))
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

database/sql starts its connection opener as the pool is built. A named pool is built when something injects it, before the app starts, so an app that fails between the build and its start leaves that goroutine running until the process exits. [docs/data-clients.md](../../docs/data-clients.md#goroutines-start-when-a-pool-is-built) says why the build isn't deferred.

#### Instrumentation

When the app provides a `trace.TracerProvider` or a `metric.MeterProvider`, as [telemetry](../../telemetry/README.md)'s modules do, every pool the Provider builds is instrumented through otelsql: each query, statement, transaction and connection gets a client span, a child of the span in the call's context, and the `db.client.operation.duration` metric. A pool built by hand is instrumented the same way when its `ProviderParams` sets either. Pools propagate no trace context to the server, so the module takes no propagator.

Spans carry the SQL text, never the query's arguments, which carry the data. A failed call's span records the MySQL error number, as db.response.status_code and as the recorded exception, with an error status, never the error's message: a MySQL error often repeats the offending value, such as a duplicate entry. A failure with no error number records as a plain mysql error, and a cancelled or expired context as itself.

A named pool also reports its connections while the app runs, through the app's `metric.MeterProvider`, with `db.client.connection.pool.name` set to its name: otelsql's `db.sql.connection.open` by status (inuse and idle), `db.sql.connection.max_open`, the cumulative waits, `db.sql.connection.wait` and `db.sql.connection.wait_duration`, and the connections closed by each limit. They're unregistered when the pool closes. [docs/data-clients.md](../../docs/data-clients.md#pool-metrics-are-for-named-clients-only) says why a pool built by hand has none.

#### Settings per pool

Each pool's developer settings, such as a shorter reload interval, go in the Settings of the Spec its constructor returns, so two pools can differ:

```go
mysqlclient.ProvideClient("orders", func(c Config) mysqlclient.Spec {
	return mysqlclient.Spec{Config: c.DB, Settings: mysqlclient.Settings{ReloadInterval: 10 * time.Second}}
})
```

A Settings problem, such as a negative timeout, fails the build with an error naming the pool and the field path, such as Settings.ReadTimeout. It's checked where the pool is built, so a command that never injects the pool doesn't report it; the app's own tests that build the pool catch it.

#### Logging

Records go through the app's `*slog.Logger`, each carrying the pool's name as `client`: `mysql password loaded` and `mysql password reloaded` at Info as a file-backed password loads and rotates, and `reading mysql password failed, keeping the last good one` at Warn, naming the file and never the password, and tlsconfig's as the TLS material does. go-sql-driver's own log output, the connection errors it reports beside the ones it returns, comes as `mysql driver` at Warn, with the driver's line as `text`, through each pool's own logger rather than the driver's default on standard error; nothing process-wide is set. The pool logs nothing per query; tracing and metrics need none.
