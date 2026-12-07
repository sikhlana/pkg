# Tasks

## 1. Groundwork

- [x] 1.1 Before writing code, confirm against the pinned go-rabbitmq and amqp091 versions what design.md's Context states (the Resolver and logger signatures, dialling while building, Close's behaviour, the shared ServerName write, Properties and Vhost handling, and IsClosed's lock). Then check what's still open: how a custom `amqp.Config.Dial` interacts with amqp091's own TLS handling for an `amqp://` URL, every place a URL reaches a log line or error; and that amqp091 clears the dial's deadline on the TLS connection once it's open. Record findings in design.md under "Decided during implementation". Verify each claim against the module cache source.

## 2. amqp/amqpclient

- [x] 2.1 Create the module: `go.mod` (go-rabbitmq, the published configvalidator, configvalue, tlsconfig and urlmask, fx, testify, and testcontainers-go with its RabbitMQ module), `VERSION` 0.1.0, the package doc, `errors.go` (`ErrInvalidAddress`, `ErrInvalidName`, and the server-name-required error) and `module.go` (`Module` providing `NewProvider`). Register it in `go.work` and add its root README row, alphabetically. Verify `go build ./...` and `go mod tidy` leave no diff, and an fxtest test of `Module` provides the Provider.
- [x] 2.2 Add `config.go`: the fields and defaults in design.md's table, the `Default*` constants and resolvers, the address rule (an IPv6 host in brackets, a non-empty host, a port from 1 to 65535, reported under `addrs[i]`), the heartbeat floor, the server-name rule for several addresses with an IP among them when a CA is set, and every problem reported at once. Verify with tests for the defaults, each invalid key, each address case (`[::1]:5672`, `fd00::10:5672`, `:5672`, `host`, port 0 and 65536) and several problems together.
- [x] 2.3 Add `provider.go`: `Provider`, `ProviderParams` (an optional Logger), `NewProvider`, and the options `WithName` (records and `connection_name` on top of `amqp.NewConnectionProperties()`) and `WithReloadInterval` (the password reloader and tlsconfig). The Provider validates the Config it's handed, builds the Resolver (`amqp://` URLs from the fields and the current password), the `amqp.Config` (Vhost, heartbeat, properties, Recovery nil, and a Dial doing TCP plus TLS per design.md Decision 3 under the connect timeout), always passes the logger adapter, and sets the base reconnect interval. Errors name the address, never the URL. Verify with unit tests for URL building, two dials to different hosts verifying under their own names, a listener that completes TCP (and, separately, TLS) then goes silent failing the build within `connect_timeout`, and option mapping.
- [x] 2.4 Add `logger.go`: the adapter onto `*slog.Logger` per design.md Decision 6: fixed message, `text`, `client`, levels, string arguments that are URLs with user info masked through urlmask before formatting, and Fatalf never exiting. Verify with tests that a URL argument with a password is logged without it, and the record shape matches.
- [x] 2.5 Add `client.go`: `ProvideClient`, `NameTag` and the duplicate-name check, building through the app's Provider with `WithName`. `OnStop` closes in the background bounded by its context, treating `amqp.ErrClosed` as closed. Verify with fxtest tests: not injected (nothing built), an invalid name, a name provided twice, a build failure naming the client, and a stop that returns an error naming the client when its context ends first.
- [x] 2.6 Add integration tests (testcontainers, skipped under `-short`) for each case in design.md Decision 8. Verify they pass with Docker running and skip with `-short`.
- [x] 2.7 Write `README.md`: Configuration (every key and default; heartbeats can't be turned off), Exported Members, Usage (Standalone, and With fx including the readiness check bounded by its context per Decision 7), building connects and how long building and stopping can block, that users must not close a named connection, TLS across several brokers, password masking, and what's out of scope. Verify the tables have no backticks in cells and equal column counts.

## 3. Verification

- [x] 3.1 In `amqp/amqpclient`: `modernize -fix ./...`, `golangci-lint run --fix ./...`, a no-fix re-run if files changed, `go test ./...` with Docker running, then `govulncheck ./...`. Verify every step exits 0.
- [x] 3.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 3.1 and 3.2.

## 4. Review fixes, round 1

- [x] 4.1 Reject in validation every address amqp091 can't parse, by running `amqp.ParseURI` on the URL the resolver builds with a placeholder user, under `addrs[i]` with `ErrInvalidAddress`; mask the URL of every `*url.Error` inside an error the logger adapter formats. Verify with address cases (`[127.0.0.1]:5672`, `[broker.internal]:5672`, `rabbit :5672`, `rab|bit:5672`, `rabbit/x:5672`), a Provider test that no returned error or record holds the password, and a logger test with a joined, wrapped `*url.Error`.
- [x] 4.2 Say in the README, beside "Building connects", that a named connection built before a failed build or rolled-back start stays connected and reconnecting.
- [x] 4.3 Skip the server-name rule when insecure_skip_verify is on, with a test.
- [x] 4.4 Poll the management API in the integration tests with `require.EventuallyWithT`, so a failing request reports its error.
- [x] 4.5 Drop the logger adapter's comments that restate their line.
- [x] 4.6 Re-run 3.1 and 3.2.
