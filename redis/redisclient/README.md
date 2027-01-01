# redis/redisclient

Redis clients for an fx app, as go-redis v9's `redis.UniversalClient`: a single node, a cluster or a Sentinel-managed primary, chosen by the config as go-redis chooses. An app declares its clients once, by name, and each is built only where it's injected, pinged when the app starts and closed when it stops; a client built by hand through the Provider belongs to its caller. Each client is built from a Spec: the operator's Config, as separate fields rather than a URL, and the developer's Settings. The password is re-read for every new connection, TLS rotates through [tls/tlsconfig](../../tls/tlsconfig/README.md), each command is bounded by its context's deadline alone on a single node, and on a cluster or Sentinel also by a 30s socket timeout (DefaultTopologyTimeout) unless the Settings set a read or write timeout, and clients are instrumented when the app has telemetry.

## Configuration

One Config per client, as separate fields: there's no URL. configloader validates it when it loads it; the Provider validates the Config it's handed too. The timeouts and connection lifetimes aren't operator config: they're the developer's Settings, beside the Config in the client's Spec (see Usage).

Upgrading to 0.3.0: `connect_timeout`, `read_timeout`, `write_timeout`, `pool.conn_max_lifetime` and `pool.conn_max_idle_time` are no longer config keys. Set them in code, as `Settings.ConnectTimeout`, `Settings.ReadTimeout`, `Settings.WriteTimeout`, `Settings.Pool.ConnMaxLifetime` and `Settings.Pool.ConnMaxIdleTime` in the Spec the client's constructor returns, or leave them unset for the same defaults as before. Remove them from the config file, where they fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_SESSIONS_REDIS_READ_TIMEOUT`: a stale variable is ignored without a word. ProvideClient's constructor now returns a `redisclient.Spec` rather than a Config, and one still returning the Config fails startup with ErrInvalidBuild; the Provider takes a Spec too, and `WithReloadInterval` is `Settings.ReloadInterval`, set per client. Client names are now lowercase letters, digits, `-` and `_`: a name with a capital or a full stop fails startup with ErrInvalidName.

| Field | Type | Description |
|-------|------|-------------|
| addrs | list of strings | The host:port addresses: the node, the cluster's seed nodes, or the Sentinels. Required. |
| master_name | string | The primary's name, as the Sentinels know it. Set, the client finds the primary through the Sentinels at addrs. |
| cluster | bool | Makes a single address a cluster, for a managed cluster behind one discovery endpoint, such as ElastiCache's or Memorystore's. Several addresses are a cluster without it. |
| user | string | The ACL user the client authenticates as. Empty is the default user. Set without a password, or with an empty one, the client still authenticates as that user, with an empty password, as an ACL nopass user expects. |
| password | configvalue.String | The user's password, or a file: URI. Re-read for every new connection, so a rotated file is picked up without a restart. Unset sends none. |
| sentinel_user | string | The ACL user the client authenticates to the Sentinels as, with an empty password when sentinel_password is unset or empty. Needs master_name. |
| sentinel_password | configvalue.String | The password the client authenticates to the Sentinels with, or a file: URI. Needs master_name. Read once, when the client is built: it doesn't rotate. |
| dialer | string | The one of the app's dialers that every connection goes through, to the node, each node of a cluster, or the Sentinels and the primary. Unset connects directly. See Through a dialer below. |
| database | int | The database number. Zero means 0. A cluster has only database 0. |
| tls | tlsconfig.ClientConfig | Sets the client's TLS settings when enabled, re-reading the CA and key pair as they rotate. Its problems are reported under tls. See [tls/tlsconfig](../../tls/tlsconfig/README.md) for its fields. |
| pool | PoolConfig | The pool's size limits, per node. See below. |

Every problem is reported at once, each under its own key: missing addresses; an address that isn't a non-empty host, a host name or an IP address with an IPv6 one in brackets, and a port from 1 to 65535, under addrs[i] with ErrInvalidAddress; a negative database; a negative limit; a min_idle_conns above max_conns or max_idle_conns, or their defaults of 10, under pool.min_idle_conns with ErrMinIdleConnsAboveMaxConns or ErrMinIdleConnsAboveMaxIdleConns; the tls section's problems; a database other than 0 on a cluster, whether chosen by several addresses or by cluster, under database with ErrDatabaseInCluster; cluster with master_name, under cluster with ErrClusterWithMasterName, since go-redis would quietly choose Sentinel; and sentinel_user or sentinel_password without master_name, under its key with ErrSentinelWithoutMasterName, since it would be ignored.

**The topology.** One address gives a single node, several addresses or cluster a cluster, and master_name a Sentinel-managed primary found through the addresses.

**No read or write timeout by default on a single node.** Unless the Settings set one, a command is bounded by its context's deadline: the client always honours context deadlines on socket reads and writes, and with no timeout set it applies none of its own, where go-redis's default would cut every read off after 5s. go-redis reads only the deadline, so cancelling a context that has none doesn't interrupt a blocking read. Pass a context with a deadline, especially to blocking commands such as BLPOP. Waiting for a free connection is left to the context too: go-redis would give up after 30s, or the read timeout and a second, so the client sets its pool timeout long enough that it never decides first.

**Cluster and Sentinel timeouts.** On a cluster or a Sentinel-managed primary, the read and write timeouts default to 30s instead. go-redis reloads a cluster's slots after a MOVED reply, and asks the Sentinels for the primary, on a context with no deadline, so without a socket timeout a half-open connection would hang that work for good and the cluster map would stop refreshing. A blocking command on such a client is cut off after 30s too: raise Settings.ReadTimeout to run longer ones.

**TLS.** A single node is verified against its address's host unless server_name is set, so a host given as an IP address needs a certificate carrying that address. A cluster's nodes, and the primary a Sentinel names, are dialled at addresses only known once the client runs, often IP addresses, and verified against the host each is dialled at. One announced by IP address can't be verified that way, so a TLS cluster or Sentinel setup whose nodes announce IPs needs a server_name every node's certificate carries.

**Through a dialer.** With dialer set, every connection goes through the dialer of that name: to the node, to each node a cluster announces, and to the Sentinels and the primary they name. The process never looks up a host name itself, so names and addresses are those of the dialer's far side. TLS works as it does directly, each node verified under the same name. Opening one connection, its TLS handshake included, is bounded by the connect timeout. A server that's about to move is asked not to name another address, and the client reconnects to the one it has. A name the app has no dialer for fails the build under dialer, naming the ones there are, and nothing falls back to a direct connection. [dialer](../../dialer/README.md) says how the operator defines one, and how the app lists the ways out it may use.

**A command that can't connect tries up to four times through a dialer.** When go-redis dials a single node itself, a failed dial fails the command. Given a dialer it dials again, up to four times in all, since it can't know that the next dial would reach the same server. A command that goes to a cluster's node that's down does the same. With TLS, a server that accepts the connection and never answers the handshake fails the command after one. So on a server that never answers, a command with no deadline of its own takes a little over four connect timeouts, where a direct one takes about one. The command's own deadline bounds all of it, so give it one. Seeds or Sentinels that can't be reached cost what they cost a direct client, and so does a primary that's down behind a Sentinel, which a direct client also dials four times.

**An idle connection through a dialer is checked by reading it.** Before go-redis reuses a connection, it asks the connection's socket whether the server has closed it. One that shares a tunnel has no socket of its own, so the client checks it instead, by reading for up to 5ms once it has been idle for a second. What's lost within a second of its last use isn't noticed in time. go-redis makes four attempts at a command and each can take another dead connection, so when a server closes its connections, or a dialer loses its own, one command can still fail for every four connections used in that last second. With TLS go-redis checks no connection, through a dialer or not, so there that holds however long they were idle.

**Closing a client whose connections are checked like that takes about 6ms for each idle one.** go-redis checks them all as it closes, one after another: about 60ms at the default maximum of 10, and the same again for each node of a cluster. No command is held up by it but one that's handing its connection back.

### pool

| Field | Type | Description |
|-------|------|-------------|
| max_conns | int | The most connections the pool holds for commands, per node; a command over the limit waits, for as long as its context allows. Zero means 10. |
| min_idle_conns | int | The fewest idle connections the pool keeps open, per node, dialled in the background as soon as the client is built. Zero keeps none. It can't exceed max_conns or max_idle_conns. |
| max_idle_conns | int | The most idle connections the pool keeps, per node. Zero means 10. |

**The defaults are flat.** go-redis's own pool size follows the CPU count; this one is 10 on every machine. Raise it for a busy service.

**Zero always means the default.** go-redis reads a zero max_idle_conns as no limit, but here zero means the default, so every setting reads the same way. max_idle_conns 1 is the fewest idle connections a pool can be limited to, and there's no way to turn Settings.Pool.ConnMaxLifetime or ConnMaxIdleTime off: set a long duration, such as 8760h, instead. go-redis keeps a separate pool of up to 10 connections for pipelines, and one for Pub/Sub, outside max_conns. [docs/data-clients.md](../../docs/data-clients.md#one-shape-one-set-of-keys) says why.

## Exported Members

| Name | Description |
|------|-------------|
| Module | Provides the Provider. Builds no client itself. Takes the app's *slog.Logger, trace.TracerProvider and [dialer](../../dialer/README.md)'s *Dialers when it has them; ProvideClient takes its metric.MeterProvider, and while the app runs installs its *slog.Logger as go-redis's logger with InstallLogger. |
| InstallLogger | Sends go-redis's own log output to a *slog.Logger at Warn until the returned function uninstalls it. go-redis's logger is process-wide, so records go to the most recently installed logger still installed, and once none is left, go-redis's own default logger, on standard error, is put back. That replaces a logger the app set through redis.SetLogger before, or logging.Disable, since go-redis has no getter to restore it from. A nil logger discards. Calling the uninstall function again does nothing. |
| ProvideClient | Provides a client under a name, built through the app's Provider with WithName from the Spec a constructor returns, optionally with an error; a constructor returning anything else, the Config alone included, fails startup with ErrInvalidBuild, naming the client. Nothing is built, and no file read, unless something injects the client. Pings it when the app starts, so an unreachable server or rejected credentials fail startup, closing it again when the start fails, and closes it when the app stops. The ping ends half a second before the app's time to start is up, or a tenth of what's left when that's less, so a server that never answers fails startup with an error that names the client and the last dial that failed. With a metric.MeterProvider in the graph, the client records each command's duration and reports its pool from the moment it's built, so a cluster node a constructor creates before start is reported too, until it's closed. Every failure names the client. Fails startup with ErrInvalidName for an invalid name, and when a name is provided twice. Further fx annotations apply to the constructor after its own. |
| NameTag | Returns the name tag a client is provided under: name:"redisclient:client:NAME". |
| Provider | Builds a redis.UniversalClient from a Spec and any Options: a *redis.Client for one address or a master name, a *redis.ClusterClient for several addresses or cluster. Validates the Spec's Config, then checks its Settings, naming each problem's field path, such as Settings.ConnectTimeout; reads the passwords and the TLS material, which are then re-read, except the Sentinel password, and fails for material that can't be loaded. Pings nothing and registers nothing: the caller closes the client. Skips a nil Option. |
| Option | A per-build option of a Provider. |
| WithName | Names the client: every record it logs, the passwords' and tlsconfig's included, carries the name as client. An empty name adds nothing. ProvideClient passes it for every client. |
| ProviderParams | NewProvider's input: an optional Logger, the app's optional Dialers, and the optional tracer provider that traces the clients. There's no meter provider: go-redis's per-command metrics come only with its pool metrics, which ProvideClient records for named clients from the app's metric.MeterProvider. |
| ProviderParams.Logger | Receives the clients' records: the passwords' and tlsconfig's, as they load and rotate. Nil discards them. |
| ProviderParams.Dialers | The app's dialers, one of which a Config may name. Under fx, [dialer](../../dialer/README.md)'s, when the app lists its Module. Nil is an app with none. |
| ProviderParams.TracerProvider | Starts a client span for every command and pipeline when set. Under fx, the app's trace.TracerProvider, when there is one. |
| NewProvider | Returns a Provider whose clients log through ProviderParams.Logger and are traced through its TracerProvider. |
| Spec | What a client is built from: the operator's Config and the developer's Settings, embedded. ProvideClient's constructor returns it, and the Provider takes it. |
| Spec.Config | The client's operator settings. |
| Settings | A client's developer settings, the same in every environment. Each zero field means its default. Checked by the Provider, which names each problem's field path. |
| Settings.ConnectTimeout | Bounds opening a connection: the client dials once, rather than go-redis's five attempts. It bounds each connection, not the command waiting for one, which can dial again: see Through a dialer above. Zero means DefaultConnectTimeout. |
| Settings.ReadTimeout | Bounds each read from a connection. Zero means none for a single node, and DefaultTopologyTimeout for a cluster or Sentinel. |
| Settings.WriteTimeout | Bounds each write to a connection. Zero means none for a single node, and DefaultTopologyTimeout for a cluster or Sentinel. |
| Settings.Pool | How long the pool keeps its connections. |
| Settings.ReloadInterval | The least time between checks of the client's password and TLS files for changes. Zero means 30s. A negative interval fails the build, naming Settings.ReloadInterval. |
| PoolSettings | How long a pool keeps its connections, per node: ConnMaxLifetime, how long a connection is kept after it opens, zero meaning DefaultConnMaxLifetime, and ConnMaxIdleTime, how long an idle one is kept, zero meaning DefaultConnMaxIdleTime. |
| Config | A client's operator settings. Its tls section is checked by its own Validate, its pool section by PoolConfig.Validate and its Topology by Topology.Validate, so every problem is reported together. |
| Config.Topology | Where the client connects: the addrs, master_name, cluster, sentinel_user, sentinel_password and database keys, which sit at the top level of the client's config section. |
| Topology | The topology section of a Config: Addrs, MasterName, Cluster, SentinelUser, SentinelPassword and Database. |
| Topology.Validate | Returns every problem with the topology, each under its key: no addresses, an invalid address with ErrInvalidAddress, a negative database, and ErrDatabaseInCluster, ErrClusterWithMasterName and ErrSentinelWithoutMasterName. It carries no validate tags, so it runs alongside the rest of the Config's checks. |
| PoolConfig | The pool section: the max_conns, min_idle_conns and max_idle_conns keys above. |
| PoolConfig.Validate | Returns every problem with the pool section, each under its key: a negative limit, ErrMinIdleConnsAboveMaxConns and ErrMinIdleConnsAboveMaxIdleConns. It carries no validate tags, so it runs alongside the rest of the Config's checks. |
| DefaultConnectTimeout | 10s, used when Settings.ConnectTimeout is zero. |
| DefaultTopologyTimeout | 30s, the read and write timeout of a cluster or Sentinel client when Settings.ReadTimeout or Settings.WriteTimeout is zero. |
| DefaultMaxConns | 10, used when max_conns is zero. |
| DefaultMaxIdleConns | 10, used when max_idle_conns is zero. |
| DefaultConnMaxLifetime | 30m, used when PoolSettings.ConnMaxLifetime is zero. |
| DefaultConnMaxIdleTime | 5m, used when PoolSettings.ConnMaxIdleTime is zero. |
| ErrInvalidAddress | An address that isn't a non-empty host and a port from 1 to 65535, with an IPv6 host in brackets. |
| ErrDatabaseInCluster | A database other than 0 on a cluster. |
| ErrClusterWithMasterName | cluster together with master_name. |
| ErrSentinelWithoutMasterName | sentinel_user or sentinel_password without master_name. |
| ErrMinIdleConnsAboveMaxConns | A min_idle_conns above max_conns, or its default, which would keep every connection open. |
| ErrMinIdleConnsAboveMaxIdleConns | A min_idle_conns above max_idle_conns, or its default, which would have go-redis close returned connections past the limit and dial again to refill, over and over. |
| ErrInvalidName | A ProvideClient name that's empty or holds a character other than a lowercase letter, a digit, a hyphen or an underscore. Names the module and the name. fxwiring's ErrInvalidName. |
| ErrInvalidBuild | A ProvideClient constructor that doesn't return a Spec, optionally followed by an error, such as one returning the Config alone. Names the client and the types. fxwiring's ErrInvalidBuild. |

## Usage

### Standalone

Build a client through a Provider and close it when you're done with it. Nothing connects until the first command:

```go
p := redisclient.NewProvider(redisclient.ProviderParams{Logger: logger})

rdb, err := p(redisclient.Spec{
	Config: redisclient.Config{
		Topology: redisclient.Topology{Addrs: []string{"sessions.internal:6379"}},
		Password: configvalue.Literal(password),
	},
	Settings: redisclient.Settings{ConnectTimeout: 2 * time.Second},
}, redisclient.WithName("sessions"))
if err != nil {
	return err
}
defer rdb.Close()
```

The module keeps nothing for a client it didn't provide, so closing it is all the clean-up there is. A client built by hand reports no pool or per-command metrics, since the module can't tell when it's closed.

The client returns go-redis's errors as they are. To match a failure by name, such as a wrong type or a cache miss, and see whether it's worth retrying, pass them through [redis/redisfaults](../redisfaults/README.md) where the command is run.

Without fx nothing routes go-redis's own log output, which goes to standard error. Install the app's logger for as long as it should receive it:

```go
uninstall := redisclient.InstallLogger(logger)
defer uninstall()
```

### With fx

A module that owns a cache owns its client. Its `Module` provides the client with `ProvideClient` and a constructor that returns the client's Spec: the Config, usually embedded in the module's own, and the module's settings for the client, if any:

```go
package sessions

// Config is the sessions module's operator config: its client's settings.
type Config struct {
	Redis redisclient.Config `mapstructure:"redis"`
}

var Module = fx.Module("sessions",
	redisclient.ProvideClient("sessions", func(c Config) redisclient.Spec {
		return redisclient.Spec{
			Config:   c.Redis,
			Settings: redisclient.Settings{ReadTimeout: 2 * time.Second},
		}
	}),
	fx.Provide(fx.Annotate(NewStore, fx.ParamTags(redisclient.NameTag("sessions")))),
)

func NewStore(rdb redis.UniversalClient) *Store {
	return &Store{rdb: rdb}
}
```

The app lists `redisclient.Module` once. A command that never injects the client never builds it, never reads its files and never connects:

```toml
[sessions.redis]
addrs = ["sessions.abc123.clustercfg.euw1.cache.amazonaws.com:6379"]
cluster = true
user = "sessions"
password = "file:///var/run/secrets/sessions-redis/password"

[sessions.redis.tls]
enabled = true

[sessions.redis.pool]
max_conns = 25
```

A Sentinel-managed primary names the Sentinels and the primary instead:

```toml
[sessions.redis]
addrs = ["sentinel-0.internal:26379", "sentinel-1.internal:26379", "sentinel-2.internal:26379"]
master_name = "sessions"
sentinel_password = "file:///var/run/secrets/sessions-sentinel/password"
password = "file:///var/run/secrets/sessions-redis/password"
```

#### Health checks

The module adds no check of its own. Wire one with [httphealth](../../http/httphealth/README.md)'s `ProvideCheck` and the client's ping. Ping with an unsampled span context, so readiness probes every few seconds don't each start a trace under a parent-based sampler; an invalid span context wouldn't do, since it counts as no parent:

```go
httphealth.ProvideCheck("sessions-redis", func(p struct {
	fx.In

	Redis redis.UniversalClient `name:"redisclient:client:sessions"`
}) httphealth.CheckFunc {
	return func(ctx context.Context) error {
		return p.Redis.Ping(unsampled(ctx)).Err()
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

#### Goroutines start when a client is built

go-redis starts its pool as the client is built, and a non-zero min_idle_conns dials straight away. A named client is built when something injects it, before the app starts, so an app that fails between the build and its start leaves those goroutines running until the process exits. [docs/data-clients.md](../../docs/data-clients.md#goroutines-start-when-a-pool-is-built) says why the build isn't deferred.

#### Instrumentation

When the app provides a `trace.TracerProvider`, as [telemetry](../../telemetry/README.md)'s modules do, every client the Provider builds is traced through redisotel: each command and pipeline gets a client span named for the command, a child of the span in the command's context. A client built by hand is traced the same way when its `ProviderParams` sets one. Clients propagate no trace context to the server, so the module takes no propagator.

Spans carry the command's name and never its arguments: a Redis command's arguments are its keys and values, and a key often names a user or a session. A failed command's span records the error reply's code, such as ERR, WRONGTYPE or NOPERM, when its first word is shaped like one (upper-case letters, digits and underscores, starting with a letter), as db.response.status_code and as the recorded exception, with an error status, never the reply itself, which can repeat the command's arguments. An error that isn't a reply, or a reply with no code, such as a Lua script's own message, records as a plain redis error, and a cancelled or expired context as itself.

A named client, with a `metric.MeterProvider` in the graph, also records each command's and pipeline's duration, `db.client.connections.use_time`, and reports its pool from the moment it's built until it closes: `db.client.connections.usage` by state (used and idle), the limits, and the cumulative hits, misses, waits and timeouts, all with `db.client.connection.pool.name` set to its name. The pool metrics are unregistered when the client closes. redisotel attaches the per-command metrics and the pool metrics together, so a client built by hand has neither: [docs/data-clients.md](../../docs/data-clients.md#pool-metrics-are-for-named-clients-only) says why.

#### Settings per client

Each client's developer settings, such as a shorter reload interval, go in the Settings of the Spec its constructor returns, so two clients can differ:

```go
redisclient.ProvideClient("sessions", func(c Config) redisclient.Spec {
	return redisclient.Spec{Config: c.Redis, Settings: redisclient.Settings{ReloadInterval: 10 * time.Second}}
})
```

A Settings problem, such as a negative timeout, fails the build with an error naming the client and the field path, such as Settings.ReadTimeout. It's checked where the client is built, so a command that never injects the client doesn't report it; the app's own tests that build the client catch it.

#### Logging

Records go through the app's `*slog.Logger`, each carrying the client's name as `client`: `redis password loaded` and `redis password reloaded` at Info as a file-backed password loads and rotates, `reading redis password failed, keeping the last good one` at Warn, and `redis sentinel password loaded` once, each naming the file and never the password, and tlsconfig's as the TLS material does. The client logs nothing per command; tracing and metrics need none.

go-redis's own log output, such as a pool's failed dials, comes as `redis client` at Warn, with go-redis's line as `text`. go-redis takes its logger process-wide through redis.SetLogger, so this module keeps a package-level registry of installed loggers: an exception to the repo's no-global-mutable-state rule. Module installs the app's logger when the app starts and uninstalls it when it stops, after the named clients have closed. It's installed only when the app lists Module: an app that provides the Provider another way installs nothing unless it calls InstallLogger. With two apps in one process, records go to the most recently installed logger still installed; once none is left, go-redis's own default logger, on standard error, is put back, replacing any logger the app set through redis.SetLogger, or logging.Disable, before the first install: go-redis has no getter to restore it from. The lines carry no client name, since go-redis's logger is shared by every client in the process.
