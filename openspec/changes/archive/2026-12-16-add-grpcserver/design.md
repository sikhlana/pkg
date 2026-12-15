# Design

## Context

httpserver builds named servers from a `Spec{Config, Handler}` a constructor returns, runs one only where a command
lists `ProvideRunner(name)`, and gives every server TLS through tlsconfig, client IP resolution, an ordered middleware
group per name, telemetry and draining. Per-build settings (`WithName`, `WithTLSReloadInterval`, `WithDrainDelay`) are
`Option`s. Under fx only `WithName` reaches a server through `ProvideServer`; the rest come through a decoration of the
`Provider`, which applies to every server within its reach.

`server.go` builds the `http.Server` without setting `Protocols`. A TLS server therefore negotiates HTTP/2 or HTTP/1.1
through ALPN, and a plaintext one speaks HTTP/1.1 only, as the httpserver spec promises. Go's HTTP/2 server applies
`ReadTimeout` and `WriteTimeout` to each stream (`net/http/internal/http2/server.go` in Go 1.27), and httpserver
defaults them to 5s and 10s. When a stream's write deadline fires, the server resets the stream with RST_STREAM
INTERNAL_ERROR, before any gRPC status is written. Requests' contexts outlive the serve context by design. When
`shutdown_timeout` passes with requests still in flight, Serve returns `ErrShutdownTimeout`, which kernelrun reports as
a crash. Nothing tells a request that its server is shutting down.

httprouter is the precedent for a layer over httpserver. Its `ProvideServer(name, config, handlers...)` builds each
named router through its `Provider` and provides it through `httpserver.ProvideServer`. A handler implements
`Register(g *echo.Group)`. The router names httpserver's request span after the matched route instead of starting a
span of its own, using semconv v1.43.0.

connect-go comes in two major lines. v1 (`connectrpc.com/connect`) wraps messages in generics and has interceptors that
see a unary request only once it's decoded. It also sends a plain error's text to the client and forwards errors from
downstream calls. v2 (`connectrpc.com/connect/v2`, v2.2.0) has a transport-agnostic core:
- services register onto a `*connect.Server`, and `connecthttp.Mount` installs one route per procedure on an
  `http.ServeMux`;
- a `ServerInterceptor` wraps the whole call, before any decoding;
- only a locally built `*connect.Error` reaches the wire. Any other error becomes a bare code with no message, and an
  error from a downstream call is scrubbed to `Internal`.

grpcreflect v2 registers onto the same `*connect.Server`. See proposal.md for why.

## Goals / Non-Goals

**Goals:**

- gRPC services on the same server stack as REST: one runner, TLS, middleware and telemetry model.
- Plain gRPC clients over plaintext without TLS, and over HTTP/2 with it.
- Streams that last as long as their call allows, and end cleanly when the server shuts down.
- No internal error text on the wire, and every failure a client can't see logged on the server.

**Non-Goals:**

- The gRPC health service: Kubernetes probes already use httphealth. A follow-up, adapting httphealth's checker, once a
  gRPC-aware load balancer needs it.
- A gRPC client module: Connect clients over httpclient's named clients are a separate change.
- An httpauth interceptor, a rate-limit interceptor and a protovalidate interceptor: each is a follow-up that plugs into
  the interceptor group.
- Sharing a port with an httprouter server.
- Mapping faults categories to Connect codes.

## Decisions

### 1. connect-go v2

grpcserver serves services through `connectrpc.com/connect/v2` and its `connecthttp` package. Its handlers are
ordinary net/http handlers, so httpserver's TLS, h2c, middleware, client IP resolution, telemetry and draining apply
unchanged. Clients still speak gRPC; gRPC-Web and the Connect protocol come free, and Connect's protocol works over
HTTP/1.1 without h2c. Code is generated with v2's `protoc-gen-connect-go` beside `protoc-gen-go`.

v2 over v1, though v1 stays supported:
- interceptors surround the whole call, so they see every call, including oversized and malformed ones, and an auth
  interceptor can refuse a call before its body is decoded;
- v2 makes error leaks hard by construction (Decision 7);
- recovery is an ordinary interceptor;
- grpcreflect's current major only works with it.

This module has no v1 users to carry.

Alternatives considered:

- connect-go v1. Rejected: the interceptor and error gaps above would each need a workaround in this module.
- grpc-go's `ServeHTTP` behind httpserver. Rejected: experimental, slower, and grpc-go's server options for keepalive,
  concurrent streams and graceful stop don't apply through it.
- grpc-go's `Server.Serve` on its own listener. Rejected: it gives up everything httpserver provides.

### 2. A layer over httpserver, on its own named server

`grpcserver.ProvideServer(name, config, services...)` mirrors httprouter's. It builds the server's handler through the
module's `Provider`, with `WithName` and the name's interceptor group, and provides it through
`httpserver.ProvideServer` under the name. So `httpserver.ProvideRunner(name)` runs it,
`httpserver.ProvideMiddleware(name, ...)` wraps it, and httphealth follows its readiness. Service constructors are built
for that server alone; one listed for two servers is built for each. A constructor returning a nil `Service` leaves it
out. A name follows the instance-name rules and an invalid one fails startup with `ErrInvalidName`.

Alternatives considered:

- Dispatch by content type on an httprouter server's port. Rejected: Echo's `context_timeout` (2.5s) would end
  streams, `body_limit` would cap messages and CSRF would run on RPCs.

### 3. Unencrypted HTTP/2 is per-server wiring in httpserver

httpserver gains `WithUnencryptedHTTP2()`, an `Option`, and `Spec.UnencryptedHTTP2`, a bool `ProvideServer` turns into
it. A server built with it and with TLS disabled sets `http.Server.Protocols` to HTTP/1.1 and unencrypted HTTP/2, so it
accepts HTTP/2 with prior knowledge, which is how gRPC clients connect without TLS. With TLS enabled it changes nothing:
ALPN already offers both. grpcserver sets the field on every server it provides.

Alternatives considered:

- A Config field. Rejected: whether a server needs HTTP/2 without TLS is the code's call, not the operator's.
- A general `Spec.Options []Option`. Rejected: it would open a second route for settings deliberately set only through
  a decoration, such as the drain delay.
- `golang.org/x/net/http2/h2c`. Rejected: net/http has served unencrypted HTTP/2 natively since Go 1.24.

### 4. Requests can see their server shut down

httpserver gains `ShuttingDown(ctx) <-chan struct{}`, which returns a channel. For a request its server served, the
channel closes when that server shuts down: once its context has ended and the drain delay has passed, as it stops
accepting connections. For a context no server gave, it returns nil, which never closes. Serve closes the channel before
it calls `http.Server.Shutdown`. It's named apart from `Server.Ready`'s `ErrDraining`, which starts when the context
ends and covers the drain delay; the godoc and README say how the two differ. `Server.Handler`'s godoc and the
"exposes the handler it serves" requirement add the signal to what serving adds per connection.

When the signal fires during a streaming call (client, server or bidi), grpcserver ends the call with `Unavailable` and a
fixed message, so clients reconnect elsewhere:
1. It cancels the handler's context.
2. It sets the request's read deadline to now through `http.ResponseController`. v2's `ServerStream.Receive` takes no
   context and reads the request body, and cancelling a context doesn't unblock a body read in Go's HTTP/2 server. The
   read deadline closes the body with `os.ErrDeadlineExceeded`, so a handler waiting in `Receive` returns. Over HTTP/1.1
   the connection's read fails the same way.

3. It sets the write deadline to now plus the grace period (Decision 6), so a server-streaming handler blocked in `Send`
   because the client stopped reading is reset within a second rather than outlasting `shutdown_timeout`.

The call-bounding wrapper (Decision 6) holds the response writer, so it puts an unexported stop function in the
request's context for the drain interceptor to call. `http.ResponseController` mustn't be used once the handler has
returned. On HTTP/2 a late call dereferences the writer's pooled state, which is nil by then, and panics outside any
handler. On HTTP/1.1 it would cut the next request on the kept-alive connection. So the wrapper guards the stop
function with a mutex and a done flag, which it sets under the mutex as soon as the next handler returns. A late call
then does nothing, and a call already running finishes before the wrapper returns. The drain interceptor also stops its
watcher before it returns. Unary calls are left to finish. A shutdown with long-lived streams
then ends cleanly within `shutdown_timeout` instead of cutting them and reporting a crash.

Alternatives considered:

- Document the cut and the crash. Rejected: a watch-style stream would turn every rolling deploy into a crash report.
- Cancel every request's context at drain start. Rejected: unary calls and REST handlers should finish within the
  drain, which is what `shutdown_timeout` is for.

### 5. Services register onto the server's connect.Server

```go
type Service interface {
	Register(s *connect.Server)
}

type RegisterFunc func(s *connect.Server)
```

The shape is httprouter's `Handler`. A service's implementation calls its generated register function:

```go
func (s *sites) Register(srv *connect.Server) {
	acmev1connect.RegisterSitesServiceHandler(srv, s)
}
```

The Provider builds one `*connect.Server` with the interceptors (Decision 8), calls each service's `Register`, sets an
unknown-method handler that fails with `Unimplemented` through the same interceptors, and mounts it with
`connecthttp.Mount` on an `http.ServeMux`. A panic while a service registers, whether connect's duplicate-procedure
panic or the service's own, such as a nil dependency, is recovered into `ErrServiceRegistration`. The error names the
server and carries the panic value, which for a duplicate names the procedure, as httprouter's `ErrRouteRegistration`
does for a handler. A procedure in a service the server
doesn't serve gets net/http's plain 404, which gRPC and Connect clients read as `Unimplemented`. A method a served
service doesn't have gets `Unimplemented` from the unknown-method handler.

### 6. A call is bounded by its deadline and an operator cap

Each request runs under `max_call_duration`, 5 minutes by default, through a wrapper around the mux:

1. The request's context gets `context.WithTimeout(max_call_duration)`, so connect, which derives the call's context from
   it and the client's `grpc-timeout`, ends the call at whichever comes first.
2. `http.ResponseController` sets the request's read and write deadlines one second later, an unexported grace period.
   That replaces the 5s and 10s per-stream deadlines httpserver's `read_timeout` and `write_timeout` would set, so a
   stream isn't cut after 10 seconds. The grace period gives a call that ends at its deadline time to write its
   `DeadlineExceeded` status before the HTTP deadline resets the stream. The HTTP deadline is then only a backstop for
   handlers that ignore their context.
3. A response writer whose deadlines can't be set (a middleware's writer without `Unwrap`) is logged at warn once per
   server, and the call carries on under httpserver's timeouts.

So `read_timeout` and `write_timeout` don't bound gRPC calls; `read_header_timeout` and `idle_timeout` still apply.
Lifting the read deadline lifts it for unary calls too: a slow client can hold one stream for up to `max_call_duration`.
HTTP/2 multiplexing bounds the connections that costs; operators of public servers lower `max_call_duration`.
`max_call_duration` carries `validate:"gte=0"`, and zero means the default.

Alternatives considered:

- The same instant for the context and the HTTP deadline. Rejected: the stream reset races the status, and the client
  sees `Internal` instead of `DeadlineExceeded`.
- Client deadlines alone. Rejected: a client that sends none would hold a stream open forever.

### 7. Errors are logged; v2 keeps them off the wire

v2 already sends only a locally built `*connect.Error` with its message and details. Every other error goes out as a
bare code with no message: `Unknown`, or `Canceled` and `DeadlineExceeded` for context errors. A downstream call's
error is scrubbed to `Internal`. grpcserver adds the server side:

- An error-logging interceptor logs at error every failure the client receives without a message of the handler's: an
  error that isn't a `*connect.Error`, and a remote one. It names the procedure and uses typed attributes. Not logged:
  - a locally built `*connect.Error`, the handler's deliberate answer;
  - a context error once the call's own context has ended, which covers a client's cancel, a client's deadline, the cap
    and a drained stream. These are the caller's choice or the server's limit, not faults.

  A context error while the call's context is still live, such as a database query's own timeout, is logged. "Context
  error" here means what connecthttp's own check matches: `context.Canceled`, `context.DeadlineExceeded` and
  `os.ErrDeadlineExceeded`, which dial and i/o timeouts carry.
- One unexported helper derives the code the client receives, as connecthttp's `scrubHandlerError` does after the call
  returns, and the error-logging and telemetry interceptors share it:
  1. nil is OK;
  2. a local `*connect.Error` keeps its code;
  3. a remote one is the call context's code when that context is done, and `Internal` otherwise;
  4. a context error is `Canceled` or `DeadlineExceeded`, with `os.ErrDeadlineExceeded` counting as
     `DeadlineExceeded`, as connecthttp counts it;
  5. anything else is `Unknown`.
- A recovery interceptor turns a panic into `connect.NewError(connect.CodeInternal, "internal error")`, logs it with its
  stack and re-panics `http.ErrAbortHandler`, as net/http expects.

### 8. Interceptors from an ordered group per server

```go
type Interceptor interface {
	Intercept(next connect.ServerFunc) connect.ServerFunc
}

type InterceptorFunc func(next connect.ServerFunc) connect.ServerFunc // a connect.ServerInterceptor converts to it

type OrderedInterceptor interface {
	Interceptor
	Order() int
}
```

`ProvideInterceptor(name, constructor, anns ...fx.Annotation)` adds an `Interceptor` to group
`grpcserver:interceptor:<name>`, which `InterceptorGroup(name)` returns. `WithInterceptors(...)` passes interceptors to
a Provider by hand, and `ProvideServer` passes the group through it. Order follows the constitution's rule for ordered
groups:
- an optional `Order() int`, 0 when absent, lowest outermost;
- `Ordered(n, i)` replacing it and unwrapping its own result;
- equal orders keeping their given order within a slice and unspecified across the group;
- a nil interceptor, or a nil behind one, left out.

`docs/middleware.md` gives the reasons.

The built-in interceptors run outside every interceptor given, in this order, outermost first:
1. telemetry (Decision 9), so it records the code the client receives;
2. drain (Decision 4);
3. error logging (Decision 7);
4. recovery (Decision 7), so a panic is turned into `Internal` before anything outside sees it.

An interceptor name no grpcserver server provides fails startup with `ErrUnknownServer`, as httpserver checks
middleware names.

### 9. httpserver's span, named after the procedure

grpcserver takes no telemetry providers, as httprouter doesn't. The telemetry interceptor enriches the span httpserver
started, with semconv v1.43.0's attributes, as httpserver and httprouter use:

- **Span name:** the procedure without its leading slash, such as `acme.v1.SitesService/Get`.
- **Attributes:**
  - `rpc.system.name`: `grpc` for a call over gRPC or gRPC-Web, `connectrpc` for one over the Connect protocol, from
    `connect.CallInfoForServerContext`'s `Protocol`, which the transport sets;
  - `rpc.method`: the procedure's full name, `acme.v1.SitesService/Get`;
  - `rpc.response.status_code`: the code the client receives (Decision 7's helper), by its gRPC name whatever the
    protocol, since Connect's codes are gRPC's. An unexported table maps each code to gRPC's name (`OK`, `CANCELLED`,
    `NOT_FOUND`, ...), since connect's own `Code.String` is lowercase and spells `canceled`.
- **Unknown methods:** a call that reaches the unknown-method handler (its `Spec` has no schema) records `rpc.method` as
  `_OTHER`, names the span `_OTHER`, and keeps the name the client sent as `rpc.method_original` on the span alone, as
  semconv v1.43.0 requires. Otherwise a client posting made-up method names would create unbounded metric series.
- **Status:** an error on the span for the codes OpenTelemetry's gRPC conventions count as server faults: Unknown,
  DeadlineExceeded, Unimplemented, Internal, Unavailable and DataLoss.
- **Metrics:** `rpc.method` (`_OTHER` for an unknown method) goes on otelhttp's labeler too, so the HTTP server metrics
  split by procedure.

otelhttp renames its span from the request's `Pattern` after the handler returns, and `http.ServeMux` sets `Pattern`
on the request it routes. The call-bounding wrapper (Decision 6) hands the mux a copy of the request, so otelhttp's own
request keeps an empty `Pattern` and the procedure name stands; httprouter's `report.go` deals with the same issue. The
tests run on the real httpserver Provider to guard it.

Alternatives considered:

- `otelconnect`. Rejected: it starts a second span inside httpserver's, and it needs providers injected that httpserver
  already holds.

### 10. Reflection, when the operator turns it on

With `reflection: true` the Provider calls `grpcreflect.Register` (v2) on the server's `*connect.Server`, after the
services. So reflection runs through the same interceptors, a future auth interceptor guards it too, and it lists the
registered services from the server's specs, so nobody lists them. Descriptors resolve from the global protobuf
registry, where generated code registers itself on import. Off by default, since reflection publishes the API's schema.

### 11. Config

```yaml
grpc:
  host: 0.0.0.0
  port: 8081
  # every httpserver key: tls, trusted_proxies, read_header_timeout, idle_timeout, shutdown_timeout, ...
  max_message_bytes: 4194304
  max_call_duration: 5m
  reflection: false
```

`Config` embeds `httpserver.Config`, squashed, as httprouter's does, and its `Validate` returns httpserver's problems.
`max_message_bytes` and `max_call_duration` carry `validate:"gte=0"`, as httprouter's `body_limit` and
`context_timeout` do, so a negative value fails under its key with no sentinel of its own. Zero means
`DefaultMaxMessageBytes` (4 MiB, gRPC's own default, passed to `connecthttp.WithReadMaxBytes`) or
`DefaultMaxCallDuration`, through unexported resolvers. An incoming message over the limit is refused with
`ResourceExhausted` and never reaches the handler.

### 12. Tests

A small proto in `testdata/` defines a service with a unary, a server-streaming and a bidi RPC; the bidi one proves a
handler waiting in `Receive` stops at shutdown. `buf.gen.yaml` runs
`protoc-gen-go` and v2's `protoc-gen-connect-go` with `package_suffix` empty, so the Connect code lands in the messages'
package. Its `go_package` is `go.saifmahmud.name/pkg/grpc/grpcserver;grpcserver_test`. A `//go:generate` directive in a
`_test.go` file generates it and moves the output into `_test.go` files, as `llm/llmclient` does, so `make
check-generated` finds and checks it. The CI jobs that run `check-generated` install `protoc-gen-connect-go` beside buf
and `protoc-gen-go`, pinned in `mise.toml`.

A plain gRPC client comes from `google.golang.org/grpc`, calling through `ClientConn.Invoke` and `NewStream` with the
proto messages, so no grpc-go stubs are generated. Servers bind 127.0.0.1:0, over h2c and over TLS with test
certificates. Timing tests use short durations (a 200ms `write_timeout`, a 600ms stream, a 300ms cap) so they stay fast
under `make sweep`.

### 13. Layout

```
grpc/grpcserver/
  grpcserver.go    package doc
  config.go        Config, DefaultMaxMessageBytes, DefaultMaxCallDuration
  service.go       Service, RegisterFunc
  provider.go      Provider, NewProvider, ProviderParams, Option, WithName, WithInterceptors
  server.go        ProvideServer
  interceptor.go   Interceptor, InterceptorFunc, OrderedInterceptor, Ordered, ProvideInterceptor, InterceptorGroup
  builtin.go       the telemetry, drain, error-logging and recovery interceptors
  bound.go         the per-call deadline wrapper
  module.go        Module
  errors.go        ErrInvalidName, ErrUnknownServer, ErrServiceRegistration
  testdata/        the test proto and buf.gen.yaml
```

Dependencies:
- `connectrpc.com/connect/v2`: the maintained net/http implementation of gRPC.
- `connectrpc.com/grpcreflect/v2`: its reflection service.
- `google.golang.org/protobuf`: a dependency of both already.

None is heavy, so all live in the root package. OpenTelemetry's trace API and otelhttp's labeler come through
httpserver's tree already.

## Risks / Trade-offs

- [A proxy in front that can't speak h2c to backends] → gRPC clients behind it need TLS to the server, or a proxy that
  speaks h2c (Envoy, most cloud load balancers). Connect's protocol over HTTP/1.1 works either way.
- [A unary call still running when `shutdown_timeout` passes] → It's cut and Serve reports a timeout, as for any
  httpserver handler. The shutdown signal covers streams only.
- [A bare `Unknown` makes failures opaque to clients] → Handlers return `connect.NewError` with a code and a public
  message for every failure a client should see; the rest are server faults, logged.
- [A slow client holds a stream for `max_call_duration`] → Bounded by HTTP/2 multiplexing; public servers lower the cap.
- [Reflection resolves from the global registry] → Generated code always registers there.
- [Two tiers] → httpserver ships first; grpcserver's go.mod waits for that release.

## Migration Plan

Two tiers, one pull request each: `http/httpserver` (minor: unencrypted HTTP/2 and `ShuttingDown`) first, then
`grpc/grpcserver` 0.1.0 once that httpserver release is published. The change archives on the second tier's branch.
Rationale to roll into `docs/grpc.md` at archive: Decisions 1, 2, 3, 4, 6, 7 and 9.

## Implementation notes

Choices the decisions above left open, made while implementing:

1. `connecthttp` imports `github.com/coder/websocket` (ISC) for its WebSocket transport, so it's an indirect
   requirement of grpcserver though the module never uses WebSockets. The release check accepts the licence. The tests
   also require OpenTelemetry's SDK, for the span and metric recorders the telemetry scenarios need.
2. A listener failure while httpserver serves never fires `ShuttingDown`: Serve closes every connection instead, which
   ends their requests' contexts. The godoc and README say so.
3. The drain interceptor waits for its watcher before returning, so `stop` always runs before the call-bounding
   wrapper marks the request finished. The stopper's done flag is therefore a guard for any future caller, and the test
   that shuts down as a stream ends proves the path is safe rather than isolating the guard.
4. In the client-deadline test, grpc-go resets the stream at its own deadline, so the handler's context can end as
   `Canceled` rather than `DeadlineExceeded`. The test asserts it ended, as the spec says.
5. `make/check-generated.sh` has no "missing tools" message, so the regenerate message names the new plugin instead.
6. Tests beyond the task list: the warn-once case when a middleware hides the connection's deadlines,
   `httpserver.ProvideMiddleware` wrapping a gRPC server, and the metrics carrying `rpc.method`, `_OTHER` included.

## Review fixes

The proposal review's 38 findings are folded into the decisions above: connect-go v2 rather than v1 (Decision 1), the
shutdown signal and ending streams on it (Decision 4), the HTTP deadline a second past the call's (Decision 6), errors
and their codes (Decision 7), the built-in interceptor order (Decision 8) and semconv v1.43.0's attributes (Decision 9).

Implementation review, tier 1, nits only:

1. `ShuttingDown`'s godoc and the README say a listener failure never fires it.
2. The README's two new httpserver sections moved out of the With fx walkthrough.
3. New and touched godoc links the symbols it names.
4. A test comment that named its one user now says what the type is.

Implementation review, tier 2, nits only:

1. An unknown method is decided from the set of procedures registered on the server, read from `server.Specs()`
   before mounting, not from a missing `Spec.Schema`, so a procedure a service registers by hand without a schema is
   recorded under its own name. Test `TestAMethodRegisteredWithoutASchemaIsNamed`.
2. `drain`'s godoc and the README say a stream whose handler returns at the moment its server shuts down may still be
   answered `Unavailable`, so streaming handlers stay idempotent. Kept as a trade-off: the window is tiny, the client
   retries, and preferring the handler's result would let errors caused by the drain itself escape as other codes.
3. The Provider's godoc and the README say the HTTP read and write deadlines fall a second past `max_call_duration`,
   whatever the client's deadline.
4. A comment claiming reflection must register after the services was corrected: grpcreflect reads the server's specs
   on every request.
5. `mise.toml`'s comment counts three generator pins.
6. New godoc links the symbols it names.
7. Tests moved beside the files they test (`service_test.go`, a new `module_test.go`).

## Outcome

Shipped in two pull requests: #147 (http/httpserver 0.10.0, with the proposal) and the tier 2 pull request carrying
this archive (grpc/grpcserver 0.1.0). Decisions 1, 2, 3, 4, 6, 7 and 9 are rolled into the new `docs/grpc.md`, linked
from the root README. Follow-ups, none started:
- the gRPC health service, adapting httphealth's checker, once a gRPC-aware load balancer needs it;
- a gRPC client module, Connect clients over httpclient's named clients;
- interceptors for httpauth, httpratelimit and protovalidate;
- mapping faults categories to Connect codes;
- manual checks with grpcurl against reflection, and behind a real proxy speaking h2c or TLS to the backend.
