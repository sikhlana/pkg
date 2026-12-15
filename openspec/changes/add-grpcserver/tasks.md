# Tasks

Two tiers, one pull request each (design Migration Plan): `http/httpserver`, then `grpc/grpcserver` once httpserver
0.10.0 is published. grpcserver is new and starts at 0.1.0.

## 1. http/httpserver: unencrypted HTTP/2 and the shutdown signal (tier 1)

- [x] 1.1 `options.go`, `server.go`: `WithUnencryptedHTTP2()` and `Spec.UnencryptedHTTP2`, which `ProvideServer` turns
  into the option for that server alone. A server built with it and TLS disabled sets `http.Server.Protocols` to
  HTTP/1.1 plus unencrypted HTTP/2; with TLS enabled, or without the option, `Protocols` stays unset (design
  Decision 3). Test, through a client whose transport speaks HTTP/2 with prior knowledge:
  - "Unencrypted HTTP/2 is per-server wiring": prior-knowledge HTTP/2 over plaintext, HTTP/1.1 still served, one named
    server only, and `unencrypted_http2` in a config file failing as an unknown key;
  - "No cleartext HTTP/2 by default", by extending `TestPlaintextServesHTTP1Only` with the prior-knowledge preface;
  - TLS servers negotiating as before.

  Done when the tests run and pass, and the existing TLS and plaintext tests still pass.
- [x] 1.2 `server.go`: `ShuttingDown(ctx) <-chan struct{}` (Decision 4). The serve context's base carries a channel that
  Serve closes once its context has ended and the drain delay has passed, before `http.Server.Shutdown`. A context no
  server gave returns nil. Its godoc states how it differs from `Ready`'s `ErrDraining`, and `Server.Handler`'s godoc
  adds the signal to what serving adds per connection. Test:
  - "Requests can see their server shut down": a request open at shutdown seeing the signal after the drain delay and
    still responding, the signal not fired before then, and nil outside a server;
  - "No shutdown signal outside serving", under the modified "A server exposes the handler it serves".

  Done when the tests run and pass.
- [x] 1.3 `http/httpserver/README.md`:
  - rows for `WithUnencryptedHTTP2`, `Spec.UnencryptedHTTP2` and `ShuttingDown`, the last saying how it differs from
    `Ready`'s `ErrDraining`;
  - a usage note that unencrypted HTTP/2 is per-server wiring for clients that speak HTTP/2 without TLS, such as gRPC;
  - a note that long-lived handlers watch `ShuttingDown` to end themselves within `shutdown_timeout`;
  - line 22's claim that plaintext servers speak HTTP/1.1 only and don't serve h2c, corrected to "unless built with
    unencrypted HTTP/2".

  Done when the tables have even columns.
- [x] 1.4 Bump `http/httpserver/VERSION` from 0.9.0 to 0.10.0 (minor: new exports). Done when the file reads 0.10.0.
- [x] 1.5 Verification on `http/httpserver`: `make -C http/httpserver fix`, `make -C http/httpserver lint`,
  `make -C http/httpserver test` (race) and `make -C http/httpserver vulncheck`. Done when all four pass.
- [x] 1.6 `make sweep` across every module. If it fails, fix and repeat 1.5 and 1.6 until it passes.

## 2. grpc/grpcserver: the module, its test protos and CI (tier 2, waits for httpserver 0.10.0 to be published)

- [ ] 2.1 Create `grpc/grpcserver/` with a `go.mod` for `go.saifmahmud.name/pkg/grpc/grpcserver`:
  - go directive from `.go-version`;
  - requires `http/httpserver` v0.10.0, `connectrpc.com/connect/v2` and `connectrpc.com/grpcreflect/v2` at their latest
    releases, fx, OpenTelemetry's trace API and otelhttp at httpserver's versions, and testify;
  - `google.golang.org/grpc` for tests, at telemetry's version;
  - a `VERSION` of 0.1.0 and a `Makefile` including `make/module.mk`.

  Run `make gowork`. Done when `go build ./...` passes in the module and `go.work` lists it.
- [ ] 2.2 `mise.toml`: pin `go:connectrpc.com/connect/v2/cmd/protoc-gen-connect-go` at the connect release 2.1 requires.
  Add it to the tool lists of the CI jobs that run `make check-generated`, in `.github/workflows/ci.yaml` and
  `.github/workflows/release.yaml`, and name it in `make/check-generated.sh`'s header and in its error message about
  missing tools. Done when `make tools-to-scan`
  lists it and `make lint-ci` passes.
- [ ] 2.3 `testdata/`: a `buf.yaml`, a `buf.gen.yaml` running `protoc-gen-go` and `protoc-gen-connect-go` with
  `package_suffix` empty, and a small proto with a unary, a server-streaming and a bidi RPC whose `go_package` is
  `go.saifmahmud.name/pkg/grpc/grpcserver;grpcserver_test` (Decision 12). Add a `//go:generate` directive in a
  `_test.go` file that generates it and moves the output into `_test.go` files, as `llm/llmclient/structured_test.go`
  does, and commit the result. Done when `make check-generated` passes.

## 3. grpc/grpcserver: serving (tier 2)

- [ ] 3.1 `grpcserver.go`, `config.go`, `errors.go`: the package doc and `Config` (Decision 11):
  - `httpserver.Config` embedded, squashed;
  - `max_message_bytes` and `max_call_duration` with `validate:"gte=0"`, and `reflection`;
  - `DefaultMaxMessageBytes` (4 MiB) and `DefaultMaxCallDuration` (5m) with unexported resolvers;
  - `Config.Validate` returning httpserver's problems.

  Add `ErrInvalidName`, `ErrUnknownServer` and `ErrServiceRegistration`. Test the config half of "Names and config are
  checked" through configvalidator: negatives failing under their keys, and httpserver's problems reported as
  httpserver reports them. Done when the tests run and pass.
- [ ] 3.2 `service.go`, `interceptor.go`: `Service`, `RegisterFunc` (Decision 5), `Interceptor`, `InterceptorFunc`,
  `OrderedInterceptor` and `Ordered`, with the ordering and nil rules of Decision 8. Test the ordering half of
  "Interceptors run in order" without fx: order, equal orders keeping their given order, `Ordered` replacing and
  unwrapping, and nil interceptors left out. Done when the tests run and pass.
- [ ] 3.3 `provider.go`, `bound.go`, `builtin.go`: `Provider`, `NewProvider`, `ProviderParams` (optional Logger),
  `Option`, `WithName` and `WithInterceptors` (Decisions 5 to 8).
  - **Building:** the Provider validates the Config and builds one `*connect.Server` with the built-in interceptors (drain,
    error logging, recovery) outside the given ones. It registers each non-nil service, recovering any panic while
    registering into `ErrServiceRegistration`, and sets an unknown-method handler that fails with `Unimplemented`.
  - **Codes:** the unexported helper that derives the code the client receives (Decision 7) is shared by error logging
    and telemetry. Error logging skips a context error once the call's context has ended.
  - **Shutdown:** the drain interceptor watches `httpserver.ShuttingDown` during streaming calls, cancelling the
    handler's context and calling the stop function, then returning `Unavailable`. It stops its watcher before it
    returns (Decision 4).
  - **Mounting:** it mounts the server with `connecthttp.Mount` and `connecthttp.WithReadMaxBytes`.
  - **Bounding calls:** the mux is wrapped in the per-call deadline, a context timeout at `max_call_duration` with
    `http.ResponseController` deadlines one second later, logging at warn once when they can't be set. The wrapper
    puts the stop function in the request's context. It sets the read deadline to now and the write deadline to now
    plus the grace period, guarded by a mutex and a done flag that the wrapper sets once the next handler returns.

  Test, through httpserver servers built with `WithUnencryptedHTTP2` on 127.0.0.1:0 and a grpc-go client through
  `ClientConn.Invoke` and `NewStream`:
  - "Plain gRPC clients connect with or without TLS" (h2c, TLS with test certificates, Connect over HTTP/1.1, a server
    stream);
  - "A call is bounded by its deadline and max_call_duration" (a stream outliving a 200ms `write_timeout`, the cap, the
    client's deadline first, each asserting the client's code and the handler's ended context);
  - "Streams end with Unavailable when the server shuts down" (a server stream open at shutdown, a bidi handler waiting
    in `Receive`, each with no shutdown timeout, and a unary call finishing), plus a test where shutdown fires just as
    a stream ends, repeated under the race detector, proving a late stop call does nothing;
  - "Messages over max_message_bytes are refused";
  - "Internal errors stay off the wire" (a plain error, a context error naming an address, a downstream call's error, a
    coded error, a panic followed by another successful call);
  - "Failures the client can't see are logged", checking captured log records (a plain error and a panic logged, a
    coded error, a cancelled call and a drained stream not logged, a query's own timeout logged);
  - "Unknown procedures are unimplemented";
  - "A service that fails to register fails startup" (a duplicate procedure, a panic in `Register`).

  Done when the tests run and pass, under the race detector.
- [ ] 3.4 `builtin.go`: the telemetry interceptor, outermost (Decision 9). It renames the active span after the
  procedure and sets:
  - `rpc.system.name` from the call info's `Protocol`;
  - `rpc.method`, or `_OTHER` with `rpc.method_original` for an unknown method;
  - `rpc.response.status_code`, from the shared code helper through the gRPC-name table.

  It marks server-fault codes as span errors and puts `rpc.method` on otelhttp's labeler. Test "The request span is
  named after the procedure" and "An unknown method's name stays out of telemetry" through the real httpserver
  Provider given a tracetest span recorder:
  - one span per call, with its name and attributes;
  - a client fault;
  - a panic and a plain error whose span code matches the client's;
  - a capped call recording `DEADLINE_EXCEEDED`, a downstream error recording `INTERNAL`, and a cancelled call
    recording `CANCELLED`;
  - a message too large still named;
  - a made-up method recorded as `_OTHER`;
  - otelhttp's `Pattern` rename not overwriting the name.

  Done when the tests run and pass.
- [ ] 3.5 `server.go`, `interceptor.go`, `module.go`:
  - `ProvideInterceptor(name, constructor, anns ...fx.Annotation)` and `InterceptorGroup(name)`;
  - `ProvideServer(name, config, services...)`, building through the Provider with `WithName` and the group through
    `WithInterceptors`, and providing it through `httpserver.ProvideServer` with `Spec.UnencryptedHTTP2` set;
  - `Module` providing the Provider, mirroring httprouter.

  Interceptor names no grpcserver server provides fail startup with `ErrUnknownServer`, and invalid names with
  `ErrInvalidName`. Test the real Module under `fxtest.New`:
  - "Services from the graph are served on a named server" (two services, a nil service, a constructor listed for two
    servers);
  - the fx half of "Interceptors run in order" (order, another server's interceptor, an unknown name);
  - the name half of "Names and config are checked";
  - the server running through `httpserver.ProvideRunner`.

  Done when the tests run and pass.
- [ ] 3.6 Reflection in `provider.go`: with `reflection: true`, call grpcreflect v2's `Register` on the server after the
  services (Decision 10). Test "Reflection lists the served services when the operator turns it on" with grpcreflect's
  client: the list with reflection on, and `Unimplemented` with it off. Done when the tests run and pass.
- [ ] 3.7 `grpc/grpcserver/README.md`: title, overview, Configuration, Exported Members for every export, and Usage,
  Standalone and With fx, covering:
  - a service implementing `Register` with its generated register function;
  - `ProvideServer` with `httpserver.ProvideRunner`;
  - h2c without TLS, and what a proxy in front must speak;
  - `max_call_duration` and the drain;
  - returning coded errors with public messages;
  - an interceptor with an order;
  - reflection.

  A test compiles the README's service shape (a type implementing `Register` with a generated register function)
  against the test package's own generated service, since the README's `acmev1connect` doesn't exist in tests. Done
  when the README follows the constitution's section order and its
  tables have even columns, with no backticks in cells.
- [ ] 3.8 Root `README.md`: a row for `grpc/grpcserver`, in alphabetical order. Done when it sits between `faults` and
  `http/httpauth` and the table has even columns.

## 4. Verification (tier 2)

- [ ] 4.1 Verification on `grpc/grpcserver`: `make -C grpc/grpcserver fix`, `make -C grpc/grpcserver lint`,
  `make -C grpc/grpcserver test` (race) and `make -C grpc/grpcserver vulncheck`, then `make check-generated` and
  `make lint-ci`. Done when all pass.
- [ ] 4.2 `make sweep` across every module. If it fails, fix and repeat 4.1 and 4.2 until it passes.

## Workflow follow-up

- Review the proposal with `/openspec-review-proposal` before committing it.
- Tier 1 merges and httpserver 0.10.0 publishes before tier 2's go.mod can require it.
- At archive, on tier 2's branch, record in design.md what actually happened, and roll Decisions 1, 2, 3, 4, 6, 7 and 9
  into `docs/grpc.md`, linked from the root README's docs list.
