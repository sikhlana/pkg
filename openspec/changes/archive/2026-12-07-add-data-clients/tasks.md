# Tasks

## 1. Shared groundwork

- [x] 1.1 In `openspec/config.yaml`, reword the instrumentation bullet so a module takes the providers its instrumentation uses (a database client takes no propagator). Verify the bullet still names all three types and reads as one rule.
- [x] 1.2 Write `docs/data-clients.md`: why the clients share keys and defaults (Decision 2), why there's no DSN or URL, how credentials are re-read per connection (Decision 3), the goroutines started at build (Decision 5), what goes on spans and why pool metrics are for named clients only (Decision 6), and the README's unsampled health-check ping. Verify it links to the constitution and the module READMEs rather than restating them.
- [x] 1.3 Before writing code, check the pinned versions of pgx, go-sql-driver, go-redis, otelpgx, otelsql and redisotel for: the option names that set SQL text on, parameters off, and the Redis statement off; each library's pool-metrics registration, whether it returns a handle to unregister, and whether per-operation metrics can be turned on without pool metrics; pgx's `MinIdleConns` (5.7 or later) and every field `ParseConfig` fills from the environment; go-redis's -1 timeout and `ContextTimeoutEnabled`; whether go-redis can supply Sentinel credentials per connection; every environment value that can still make pgx's `ParseConfig("sslmode=disable")` fail or read a file; and how each driver sets the TLS server name. Record what you find in design.md under "Decided during implementation", using Risks' fallback where there's no handle. Verify each claim against the module cache source.

## 2. postgres/postgresclient

- [x] 2.1 Create the module: `go.mod` (pgx v5, otelpgx, the published configvalidator, configvalue and tlsconfig, OpenTelemetry's trace and metric API, fx, testify, and testcontainers-go with its Postgres module), `VERSION` 0.1.0 and the package doc. Register it in `go.work` and add its row to the root README Modules table, alphabetically. Verify `go build ./...` and `go mod tidy` leave no diff.
- [x] 2.2 Add `config.go`: the fields and pool section from design.md's table, the `Default*` constants and resolvers, validate tags, and a `Validate` that reports every problem at once. Verify with tests for the defaults, every invalid key, and several problems reported together.
- [x] 2.3 Add `provider.go`: `Provider`, `ProviderParams` (Logger, TracerProvider, MeterProvider, all optional), `NewProvider`, and the options (`WithName`, and `WithReloadInterval` feeding the password reloader and tlsconfig). It refuses to build with `ErrServiceEnvironment` while `PGSERVICE` or `PGSERVICEFILE` is set, parses a connection string pinning every key the environment can set with `pgxpool.ParseConfig`, and overwrites every field the Config owns, as design.md Decision 4 and "Decided during implementation" list, with `Fallbacks` nil. It sets TLS through tlsconfig with the server name defaulting to the host, re-reads an optional password in `BeforeConnect`, adds otelpgx's tracer when a provider is present (SQL text on, parameters off), and doesn't ping. Verify with unit tests for the option mapping and for no instrumentation (nothing recorded in globals set to recording providers; top-level, not parallel, globals restored).
- [x] 2.4 Add `client.go`: `ProvideClient`, `NameTag`, `ErrInvalidName` and the duplicate-name check, building through the app's Provider. Ping in `OnStart`, with an error naming the client, close in `OnStop`, and register pool metrics for the client's lifetime when a meter provider is present. Verify with fxtest tests: not injected (nothing built), an invalid name, a name provided twice, and a ping failure naming the client.
- [x] 2.5 Add integration tests (testcontainers, skipped under `-short`): a ping and a query; a rotated password file picked up by a new connection; no password against a trust-auth server; TLS with a private CA; no plaintext fallback with the wrong CA; the `PG*` environment ignored, including `PGSSLMODE=verify-full` with a missing `PGSSLROOTCERT`; a traced query whose span has the SQL text and not the parameter; pool metrics for a named client; and closed on stop. Verify they pass with Docker running and skip with `-short`.
- [x] 2.6 Write `README.md`: Configuration (every key and its default), Exported Members, Usage (Standalone, and With fx including `httphealth.ProvideCheck` with an unsampled-context ping), the goroutines started at build, and what goes on spans. Verify the tables have no backticks in cells and equal column counts.

## 3. mysql/mysqlclient

- [x] 3.1 Create the module as in 2.1, with go-sql-driver/mysql, otelsql and testcontainers-go's MySQL module. Verify `go build ./...` and `go mod tidy` leave no diff.
- [x] 3.2 Add `config.go` as in 2.2, with MySQL's keys: port 3306, read and write timeouts, and `max_idle_conns`. Verify with tests for the defaults, every invalid key, and several problems reported together.
- [x] 3.3 Add `provider.go` as in 2.3. It builds a `mysql.Config` (TLS on the config with the server name defaulting to the host, an optional password re-read through the `BeforeConnect` option, timeouts, `ParseTime` on and `Loc` UTC) and opens it with `mysql.NewConnector` and `otelsql.OpenDB` when instrumented, `sql.OpenDB` otherwise. It sets the pool limits on the `*sql.DB` and never uses the driver's global TLS registry. Verify with unit tests for the mapping and for no instrumentation.
- [x] 3.4 Add `client.go` as in 2.4. Verify with the same fxtest cases.
- [x] 3.5 Add integration tests as in 2.5, against MySQL, plus a DATETIME scanning into `time.Time` in UTC, and without the Postgres-only fallback and environment cases. Verify they pass with Docker and skip with `-short`.
- [x] 3.6 Write `README.md` as in 2.6. Verify the table format.

## 4. redis/redisclient

- [x] 4.1 Create the module as in 2.1, with go-redis v9, redisotel and testcontainers-go's Redis module. Verify `go build ./...` and `go mod tidy` leave no diff.
- [x] 4.2 Add `config.go` as in 2.2, with Redis's keys: addresses, user, database, cluster, master name, Sentinel user and password, timeouts. Add `ErrDatabaseInCluster` for a non-zero database on a cluster, by address count or the cluster flag, `ErrClusterWithMasterName`, and `ErrSentinelWithoutMasterName`. Verify with tests for the defaults, every invalid key, the cluster db error, and several problems together.
- [x] 4.3 Add `provider.go` as in 2.3. It builds `redis.UniversalOptions`: topology through `NewUniversalClient` with `IsClusterMode` from the cluster flag; TLS; `CredentialsProviderContext` re-reading an optional password; the Sentinel credentials; unset timeouts as -1 with `ContextTimeoutEnabled` on; the pool. It instruments with redisotel when a provider is present, with the statement off, and per-command metrics only as task 1.3 decides. Verify with unit tests for the mapping, the topology chosen for each config, and no instrumentation.
- [x] 4.4 Add `client.go` as in 2.4, attaching per-command metrics to named clients as task 1.3 decides, with pool metrics reported exactly once. Verify with the same fxtest cases plus a named client recording a command's duration.
- [x] 4.5 Add integration tests as in 2.5, against Redis: a ping and a command; a context deadline ending a blocking command; a cluster behind one endpoint: a single cluster-enabled node that owns every slot and, once started, announces `127.0.0.1` and its mapped port (`CONFIG SET cluster-announce-ip` and `cluster-announce-port`), so redirects reach it from the test process; a rotated password (`CONFIG SET requirepass` plus rewriting the file); TLS with a private CA; a traced `SET` whose span carries neither key nor value; pool metrics; closed on stop. Verify they pass with Docker and skip with `-short`.
- [x] 4.6 Write `README.md` as in 2.6. Verify the table format.

## 5. Verification

- [x] 5.1 In each of `postgres/postgresclient`, `mysql/mysqlclient` and `redis/redisclient`, run `modernize -fix ./...`, `golangci-lint run --fix ./...`, a no-fix `golangci-lint run ./...` if files changed, `go test ./...` (integration tests included, with Docker running), then `govulncheck ./...`. Verify every step exits 0 in all three.
- [x] 5.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 5.1 and 5.2 until both pass.

## 6. Review fixes, round 1

- [x] 6.1 TLS to an IP host with no server_name: copy the host into the TLS settings' server_name before tlsconfig builds the config, in postgresclient and mysqlclient, and in redisclient for a single node; README says a cluster's or Sentinel's nodes announced by IP need a shared server_name. Verify with integration tests dialling 127.0.0.1 against a certificate carrying that IP, failing before the fix.
- [x] 6.2 mysqlclient: driver.ErrSkip marks no span or measurement as failed (SpanOptions.DisableErrSkip, WithDisableSkipErrMeasurement), SQL text still on and arguments off. Verify with an integration test running ExecContext with an argument under recording providers, failing before the fix.
- [x] 6.3 redisclient: validate each address with net.SplitHostPort, a non-empty host and a port from 1 to 65535, under addrs[i] with ErrInvalidAddress, accepting IPv6 in brackets. Verify with tests for [fd00::10]:6379, [::1]:6379, :6379 and cache:6379, and that postgresclient and mysqlclient take an IPv6 host.
- [x] 6.4 redisclient: a user or sentinel_user with no password authenticates with an empty password (AuthEmptyPassword, SentinelAuthEmptyPassword). Verify with an integration test against an ACL nopass user lacking SET, failing before the fix.
- [x] 6.5 redisclient: ProvideClient takes the logger install optionally, and the README says go-redis's logger is installed only when Module is listed. Verify with a test providing the Provider without Module.
- [x] 6.6 Re-run 5.1 and 5.2.

## 7. Review fixes, round 2

- [x] 7.1 Close the pool or client on every error path in a named client's start, since fx runs no OnStop for a hook whose OnStart failed, in all three modules. Verify with a test per module: min_idle_conns 2 (where the library has it) against an unreachable address, start fails, and the client reports closed afterwards, failing before the fix.
- [x] 7.2 mysqlclient: default the session's time_zone to '+00:00' unless params.time_zone is set, so TIMESTAMPs scan as their instants; README documents the default and the override. Verify with an integration test against a server started with --default-time-zone=+05:00, failing before the fix.
- [x] 7.3 postgresclient: stop closes the pool in the background and returns an error naming the client when its context ends first; mysqlclient and redisclient checked, their Close doesn't wait. Verify with an integration test holding a connection through a short stop, whose failure fx records naming the client, failing before the fix, and one showing MySQL's stop returns while a query runs.
- [x] 7.4 redisclient: move the topology fields into a Topology struct squashed into Config, with no validate tags and its own Validate (addresses, database, combinations), and drop Config.Validate so the tags, tls and Topology report together. Verify with a test reporting a bad address, a negative timeout and a broken TLS key pair together, and with configloader loading a squashed Topology (scratch check).
- [x] 7.5 redisclient README: an ErrInvalidAddress row, named in the validation paragraph.
- [x] 7.6 Re-run 5.1 and 5.2.

## 8. Review fixes, round 3

- [x] 8.1 redisclient: set go-redis's PoolTimeout long enough that a command's context decides how long it waits for a free connection, since go-redis's own is 30s, or the read timeout and a second; README and design.md say so. Verify with a test asserting the built client's PoolTimeout, with and without a read timeout, failing before the fix, and an integration test where a saturated pool's wait ends at the context deadline.
- [x] 8.2 redisclient: InstallLogger's godoc and the README say the last uninstall puts go-redis's default logger back, replacing a logger the app set earlier or logging.Disable, since go-redis has no getter.
- [x] 8.3 mysqlclient: match the time_zone override with strings.EqualFold. Verify with a test for a TIME_ZONE key, failing before the fix.
- [x] 8.4 openspec/config.yaml: record beside telemetry's that postgresclient checks PGSERVICE and PGSERVICEFILE and refuses to build while either is set.
- [x] 8.5 Reword task 2.3 to the pinned connection string and the ErrServiceEnvironment check, and drop the local scratch path from design.md's round-2 fix 4.
- [x] 8.6 Re-run 5.1 and 5.2.

## 9. Review fixes, round 4

- [x] 9.1 postgresclient and mysqlclient: a failed query's span records the error's code (SQLSTATE, MySQL error number) and an error status with no description, never the message, through a tracer provider wrapper whose spans record a code-only error; MySQL's number goes on as db.response.status_code. Specs, READMEs, docs/data-clients.md and design.md updated. Verify with integration tests, an invalid uuid on Postgres and a duplicate unique value on MySQL, checking every attribute, event and status description, failing before the fix.
- [x] 9.2 redisclient: drop ProviderParams.MeterProvider and trace only when TracerProvider is set; named clients keep taking the graph's meter provider. Spec, README and design.md updated. Verify with the globals test without a meter-only case.
- [x] 9.3 postgresclient and redisclient: PoolConfig loses its validate tags for a Validate that checks the negatives and min_idle_conns above the resolved max_conns, with ErrMinIdleConnsAboveMaxConns, reported with the tags. Verify with tests, failing before the fix.
- [x] 9.4 Record "zero means the default" as a deliberate exception in design.md, and say in each README how to get no idle connections or no lifetime limit, or that you can't.
- [x] 9.5 Re-run 5.1 and 5.2.

## 10. Review fixes, round 5

- [x] 10.1 redisclient: report min_idle_conns above the resolved max_idle_conns under pool.min_idle_conns with ErrMinIdleConnsAboveMaxIdleConns. Verify with a test, failing before the fix.
- [x] 10.2 redisclient: read_timeout and write_timeout default to DefaultTopologyTimeout (30s) for a cluster or Sentinel, and stay none for a single node (Saif's choice). Spec defaults requirement and scenario, README, docs/data-clients.md and design.md updated. Verify with a test of each topology's resolved timeouts, set and unset, failing before the fix.
- [x] 10.3 redisclient: DialerRetries 1, so connect_timeout bounds opening a connection. Verify with a test asserting the built options, failing before the fix.
- [x] 10.4 redisclient Module godoc names the Provider's Logger and TracerProvider, the named clients' MeterProvider and the InstallLogger hook.
- [x] 10.5 docs/data-clients.md: the 10-idle default is MySQL's and Redis's only.
- [x] 10.6 Re-run 5.1 and 5.2.

## 11. Review fixes, round 6

- [x] 11.1 redisclient: a failed command's span records the error reply's prefix (db.response.status_code and the recorded exception) and an error status with no description, never the reply, through the same code-only tracer-provider wrapper. Spec, README, docs/data-clients.md and design.md updated. Verify with an integration test running an unknown command with a secret argument, failing before the fix.
- [x] 11.2 redisclient: a named client's metrics are instrumented when ProvideClient builds it, unregistered on stop or a failed start, so cluster nodes created before start are reported. Verify with an integration test using a cluster client in a constructor before start, failing before the fix.
- [x] 11.3 mysqlclient: the address-naming connector sits outside otelsql's, so callers' errors name the address while otelsql records the driver's error type. Verify with a test asserting error.type, failing before the fix.
- [x] 11.4 Root README, redisclient README and package doc: a single node is bounded by its context alone, a cluster or Sentinel also by DefaultTopologyTimeout unless a timeout is set.
- [x] 11.5 openspec/config.yaml instrumentation bullet allows the provider in the constructor of what a module instruments (named clients' metric.MeterProvider); design.md notes it.
- [x] 11.6 Re-run 5.1 and 5.2.

## 12. Review fixes, round 7

- [x] 12.1 redisclient: AuthEmptyPassword whenever user is set, and SentinelAuthEmptyPassword whenever sentinel_user is, so a set but empty password still authenticates as the user. Verify with an integration test against a nopass ACL user lacking SET with an empty literal password, failing before the fix.
- [x] 12.2 redisclient: a reply's first word counts as its code only when shaped like one (upper-case letters, digits, underscores, starting with a letter), otherwise the span records a plain redis error. Verify with an integration test of a Lua error_reply starting with data, failing before the fix.
- [x] 12.3 redisclient: the Provider's and package's godoc, the config comments, both READMEs and docs/data-clients.md say a command is bounded by its context's deadline, and that a cancelled context with no deadline doesn't interrupt a blocking read. design.md records it.
- [x] 12.4 design.md's redisotel bullet says InstrumentMetrics runs at build, pointing at round 6 fix 2.
- [x] 12.5 redisclient logger.go comments keep the reason and drop who granted the exception and the change name.
- [x] 12.6 mysqlclient: a direct type assertion on otelsql's driver, without the impossible branch.
- [x] 12.7 Re-run 5.1 and 5.2.

