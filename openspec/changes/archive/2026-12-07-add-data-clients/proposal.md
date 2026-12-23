# Proposal

## Why

Services built on this repo talk to Postgres, MySQL and Redis, and each one wires its own pool: endpoint, credentials, TLS, pool limits, health and telemetry. An earlier private library had providers for these, but without OpenTelemetry, with DSN/URL fields that inlined passwords, and with defaults that differed per client. Now that telemetry provides injected tracer and meter providers (`add-metric`, `auto-instrument-http`), the clients can follow the same rules as the HTTP modules: one config shape, rotating credentials, and instrumentation whenever the app has telemetry.

## What Changes

- Three new modules, one per data store, with the same shape:
  - `postgres/postgresclient`: a `*pgxpool.Pool` (what sqlc's pgx mode takes), instrumented with otelpgx;
  - `mysql/mysqlclient`: a `*sql.DB` from go-sql-driver/mysql, instrumented with XSAM/otelsql;
  - `redis/redisclient`: a `redis.UniversalClient` from go-redis v9 (single, cluster or Sentinel, chosen by the config as go-redis chooses), instrumented with redisotel.
- Each module has:
  - a `Provider` that builds a client from a Config, for clients built by hand such as one pool per tenant. It doesn't ping or register hooks, and the caller closes what it builds;
  - `ProvideClient(name, ...)` and `NameTag(name)` for named clients, built lazily where injected, pinged on start, so an unreachable store fails startup, and closed on stop;
  - Config with separate fields only, no DSN or URL. The password is an optional `configvalue.String`, re-read for every new connection, so a rotated secret file is picked up. TLS goes through `tlsconfig.ClientConfig`. Postgres ignores `PG*` environment variables and never falls back to plaintext. MySQL always scans times as UTC `time.Time`. Redis adds a `cluster` flag for single-endpoint clusters, and Sentinel credentials;
  - shared keys and defaults wherever the library has the knob (`max_conns` 10, `min_idle_conns` 0, `max_idle_conns` 10, `conn_max_lifetime` 30m, `conn_max_idle_time` 5m, `connect_timeout` 10s), with no read or write timeouts by default;
  - telemetry by injection: spans and per-operation metrics when a tracer or meter provider is present, and pool metrics for named clients. SQL text goes on spans but parameters never do. Redis spans carry the command name only, never its arguments;
  - integration tests against a real server through testcontainers-go, skipped under `-short`.
- `docs/data-clients.md` records why the three are shaped this way.
- The constitution's instrumentation rule takes only the providers a module's instrumentation uses. Database clients propagate no context, so they take no propagator.
- Out of scope: `amqp/amqpclient` (a later change, with a runner), DSN or URL config, pool caching and eviction for many tenants, and migrations.

## Capabilities

### New Capabilities

- `postgresclient`: building, configuring, instrumenting and running the lifecycle of Postgres pools.
- `mysqlclient`: the same for MySQL connection pools through `database/sql`.
- `redisclient`: the same for Redis clients, single, cluster or Sentinel.

### Modified Capabilities

None. The constitution's wording changes, but no spec's requirements do.

## Impact

- New modules, each starting at 0.1.0, registered in `go.work` and given a row in the root README:
  - `postgres/postgresclient`: exposure shapes Provider and named instances; it has a Module, a Config and no runner.
  - `mysql/mysqlclient`: the same.
  - `redis/redisclient`: the same.
- New dependencies, in those modules only:
  - pgx v5 and otelpgx;
  - go-sql-driver/mysql and XSAM/otelsql;
  - go-redis v9 and redisotel;
  - testcontainers-go and its Postgres, MySQL and Redis modules, for the integration tests.
- They use the published `config/configvalidator`, `config/configvalue` and `tls/tlsconfig`, and OpenTelemetry's API packages.
- `openspec/config.yaml`: one bullet's wording.
- `docs/data-clients.md`: new.
- No existing module's code changes.
