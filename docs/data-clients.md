# Data and messaging clients

`postgres/postgresclient`, `mysql/mysqlclient` and `redis/redisclient` build pools for Postgres, MySQL and Redis, and `amqp/amqpclient` builds connections to RabbitMQ. Each module's README lists its keys and shows how to use it: [postgresclient](../postgres/postgresclient/README.md), [mysqlclient](../mysql/mysqlclient/README.md), [redisclient](../redis/redisclient/README.md) and [amqpclient](../amqp/amqpclient/README.md). The [constitution](../openspec/config.yaml) owns the patterns they share with every other module. This page says why they're shaped the way they are. The full discussions are in the [add-data-clients](../openspec/changes/archive/2026-12-07-add-data-clients/design.md) and [add-amqpclient](../openspec/changes/archive/2026-12-07-add-amqpclient/design.md) changes. The AMQP client shares the data clients' config, rotation, TLS and logging rules; the last section covers where it differs.

## One shape, one set of keys

The three clients have the same exposure as `http/httpclient`: a `Provider` that builds a client from a Spec, the operator's Config beside the developer's Settings, for clients built by hand such as one pool per tenant, and `ProvideClient(name, ...)` for named clients an app declares once. A key means the same thing in all three wherever the library has the knob, so `pool.max_conns` is pgxpool's `MaxConns`, `database/sql`'s `MaxOpenConns` and go-redis's `PoolSize`. A key a library has no knob for is left out of that client rather than ignored.

The defaults are flat and the same everywhere: 10 connections, no idle minimum, 10 idle connections kept (for MySQL and Redis; pgxpool has no such limit), a 30-minute lifetime, a 5-minute idle time and a 10-second connect timeout. The libraries' own defaults differ: pgxpool and go-redis size the pool from the CPU count, `database/sql` opens connections without limit, and go-redis cuts off a read after 5 seconds. A default that changes with the machine a pod lands on can't be read off a config file, and a flat 10 is a number an operator raises per service on purpose.

There are no read or write timeouts by default. Each query or command is bounded by its own context, as every call in the repo is. For Redis that means the context's deadline: go-redis reads only the deadline for its socket timeouts, so cancelling a context that has none doesn't interrupt a blocking read. For Redis that takes two settings: an unset timeout becomes go-redis's "none", since its zero means 5 seconds, and `ContextTimeoutEnabled` is always on, since go-redis otherwise ignores a context's deadline on socket reads.

Redis clusters and Sentinel setups are the exception, which Saif chose: their read and write timeouts default to 30s. go-redis does work of its own on those topologies, reloading the cluster's slots after a MOVED reply or asking the Sentinels for the primary, on a context with no deadline. With no socket timeout either, a half-open connection would hang that work for good, and the cluster map would stop refreshing. A single node has no such work, so it keeps no timeout. An app running long blocking commands on a cluster raises `Settings.ReadTimeout` in the client's Spec: timeouts on calls to a dependency are relaxed developer defaults, the same in every environment, not operator config.

`Settings.ConnectTimeout` bounds opening a connection. go-redis would otherwise try a failed dial five times, each with the full timeout, so the Redis client dials once.

## No DSN or URL

Each Config has separate fields only. A DSN or URL holds the password inline, so a password from a rotating file couldn't be kept apart from the rest of it, and a URL's scheme (`rediss://`, `sslmode=`) says something about TLS that the `tls` section says too, so the two would need reconciling. `go-modules` had exactly that reconciliation, and an error for when they disagreed.

## Credentials are re-read per connection

The password is a `configvalue.String`, opened into a reloader when the Provider builds the client. Each library asks for credentials as it opens a connection, and the module answers from the reloader: pgxpool's `BeforeConnect`, go-sql-driver's `BeforeConnect` option, and go-redis's `CredentialsProviderContext`. So a password file the platform rotates is picked up by the next connection opened after the reloader's interval, and connections already open keep working. Nothing restarts and no pool is rebuilt.

Two exceptions follow from the libraries. go-redis authenticates to Sentinels with a static password, so `sentinel_password` is read once, at build. And pgx reads the `PG*` environment variables, `.pgpass` and `pg_service.conf` while parsing a config, so the Postgres Provider pins every setting the environment could supply in the connection string it parses, then overwrites the fields its Config owns. `PGSERVICE` is the one variable that can't be pinned: its presence alone makes pgx read the service file. Rather than let it through as an exception, the Provider refuses to build while `PGSERVICE` or `PGSERVICEFILE` is set, so no environment variable ever reaches a pool.

## Goroutines start when a pool is built

pgxpool starts its health check, `database/sql` its connection opener and go-redis its pool as each is built, and a non-zero `min_idle_conns` dials straight away. A named client is built when something injects it, which is before the app starts. If the app then fails before it starts, fx runs no `OnStop` for hooks that never started, so those goroutines are left behind until the process exits. Building in `OnStart` instead would mean injecting something other than the pool, and sqlc and every caller want the concrete `*pgxpool.Pool`, `*sql.DB` or `redis.UniversalClient`. A process that failed to start exits anyway, so the leak was accepted. A named client whose own start fails, its ping or its pool metrics, closes itself before it returns the error, since fx won't run its `OnStop` either.

Stopping is bounded by its context. pgxpool's `Close` waits for every acquired connection to be released, so a held connection, such as a LISTEN loop or rows never closed, would keep a Postgres client's `OnStop` from returning. It closes in the background instead and returns an error naming the client when the context ends first. `database/sql`'s and go-redis's `Close` don't wait.

## What goes on spans

Telemetry follows the constitution's injection rule: a tracer or meter provider in the graph, or on `ProviderParams` by hand, instruments every client the Provider builds, and nothing reads OpenTelemetry's globals. Database clients propagate no trace context to the server, so they take no propagator.

- Postgres and MySQL spans carry the SQL text, which is what makes a slow query findable, and never the query's parameters, which carry the data. Each is set explicitly, so a library's default changing can't put parameters on spans. A failed query's span records the error's code, the SQLSTATE or the MySQL error number, and an error status, never the message: database errors often repeat the offending value ("Duplicate entry 'alice@example.com'", "invalid input syntax for type uuid"). Neither otelpgx, otelsql nor redisotel can be told to keep the message off, so each module hands its instrumentation a tracer provider whose spans record a code-only error in place of the real one, and set the status with no description. The caller still gets the full error.
- Redis spans carry the command's name only. A Redis command's arguments are its keys and values, and a key often names a user or session, so the whole statement stays off. Error replies can repeat the arguments too ("ERR unknown command ..., with args beginning with: 'session:42'"), so a failed command's span keeps only the reply's prefix, such as ERR or WRONGTYPE, through the same code-only tracer provider.

## Pool metrics are for named clients only

Pool metrics are an asynchronous callback the meter calls on every collection, reading the pool's statistics. The callback holds the pool, so it has to be unregistered when the pool closes, or it keeps a closed pool alive and reports it forever. A named client's lifetime is the app's, so `ProvideClient` registers the callback in `OnStart` and unregisters it in `OnStop`. Redis registers when it builds the client instead: redisotel instruments a cluster's nodes as they're created, and a constructor that uses the client before start would otherwise create nodes nothing reports. A pool built by hand through the Provider is closed whenever its caller decides, which the module can't see, so it gets spans and, for Postgres and MySQL, per-query duration metrics, but no pool callback. go-redis's instrumentation bundles per-command metrics with the pool callback, so a Redis client built by hand gets spans only.

pgxpool's own instrumentation can't be unregistered, so the Postgres module registers its own callback reading `pool.Stat()`. MySQL and Redis use their instrumentations' callbacks, which can.

## Driver logs go to the app's logger

go-sql-driver and go-redis log some errors themselves, beside the ones they return, to standard error by default. Both are routed to the app's logger, so nothing escapes slog. go-sql-driver takes a logger per connector, so each MySQL pool logs through its own logger, name included, and nothing process-wide is set.

go-redis takes its logger only process-wide, through `redis.SetLogger`. Routing it means a package-level registry in redisclient, an exception to the [constitution](../openspec/config.yaml)'s no-global-mutable-state rule that Saif granted for this. It's shaped like telemetry's error sink: Module installs the app's logger while the app runs, records go to the most recently installed logger still installed, so two apps in one process don't fight over it, and with none installed go-redis's own default applies. A client built without fx gets nothing installed; its app calls `InstallLogger` itself.

## An unsampled ping for health checks

Each README's health check wires `httphealth.ProvideCheck` with the client's own ping. A readiness probe runs every few seconds, and an instrumented ping with no parent would start a root span each time under the default parent-based sampler. The examples ping with a context carrying an unsampled span context, a valid trace and span id with the sampled flag cleared, so the sampler drops the ping's span. An invalid span context wouldn't do: it counts as no parent at all.

## The AMQP client

`amqp/amqpclient` hands out go-rabbitmq's `*rabbitmq.Conn` rather than a connection of its own. amqp091 connections never reconnect, and recovering channels, re-declaring topology and resetting publisher-confirm tags after a reconnect are fiddly, solved problems: go-rabbitmq solves them below the publishers and consumers that will come later. A pre-1.0 type in the API is the price; wrapping it would have been speculative while our own modules are its only consumers. The client is only a connection: no publishers, consumers, payloads, topology or telemetry, which come with the publisher and consumer modules.

Credentials rotate through go-rabbitmq's `Resolver`, asked for broker URLs on every connect and reconnect. Ours builds `amqp://` URLs from the separate fields and the password as it is now. URLs carry the password, so validation runs amqp091's own parser on them, since an unparsable URL comes back inside an error. The logger adapter masks URLs in string and error arguments, and errors name the address, never the URL.

TLS happens in the dial rather than through amqp091, because amqp091 writes the first host into a shared server name, so a second broker would be verified under the first broker's name. Each dial clones the TLS settings with the dialled host as the server name. The connect timeout's deadline stays on through the AMQP handshake, so a broker that accepts TCP and then stalls fails within the connect timeout.

go-rabbitmq dials while building, so a named connection connects when something injects it, and an unreachable broker fails building the app rather than starting it. Closing waits on the lock a reconnect holds through a dial, so stop is bounded by its context and returns an error naming the client when a dial outlasts it.

