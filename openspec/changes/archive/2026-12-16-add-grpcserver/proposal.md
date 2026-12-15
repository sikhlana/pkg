# Proposal

## Why

Services built on this library can serve REST through httpserver and httprouter, but not gRPC, though their contracts
across service boundaries are protobuf. A gRPC server should get what httpserver already gives every server, with no
second stack beside it: named servers run only where a command opts in, TLS that rotates through tlsconfig, client IP
resolution, ordered middleware, telemetry, readiness and draining. Today a plaintext httpserver server can't speak
HTTP/2 at all, which gRPC needs. Nothing tells a long-lived request that its server is shutting down, so a stream would
be cut at the shutdown timeout and the shutdown reported as a crash.

## What Changes

- New module `grpc/grpcserver`: serves Connect services on a named httpserver server of its own, using connect-go v2. A
  service's constructor takes its dependencies from the fx graph and returns a `Service` that registers its generated
  handlers, the shape httprouter's handlers have. The server answers the gRPC, gRPC-Web and Connect protocols, so plain
  gRPC clients work unchanged.
- Without TLS the server speaks unencrypted HTTP/2 (h2c, with prior knowledge) beside HTTP/1.1. With TLS it negotiates
  HTTP/2 through ALPN, as httpserver already does.
- A call is bounded by the client's deadline and by an operator cap, `max_call_duration`, never by the server's HTTP
  read and write timeouts, which would otherwise cut a stream after seconds. A message over `max_message_bytes` is
  refused.
- When the server shuts down, open streams end with `Unavailable`, so clients reconnect elsewhere and the shutdown
  finishes cleanly. Unary calls finish as usual.
- Only an error a handler builds as a Connect error reaches the client with a message. Every other failure goes out as a
  bare code, and a panic goes out as `Internal`. Each is logged on the server unless it's a context error after the
  call's own context ended, which is the caller's choice or the server's own limit.
- Interceptors come from an ordered fx group per server, or are passed by hand, run lowest order outermost, as the
  library's middleware groups do.
- The operator can turn on gRPC server reflection, so grpcurl and Postman can call the API without its protos.
- httpserver's request span is renamed after the procedure called and carries the RPC's attributes and code; no second
  span is started.
- httpserver gains two things:
  - an opt-in, per-server switch for unencrypted HTTP/2, set by the code that provides the server, never by operator
    config, so plaintext servers that don't ask for it stay HTTP/1.1-only;
  - a per-request signal that fires when the server shuts down, after its drain delay.

## Capabilities

### New Capabilities

- `grpcserver`: Connect services from the fx graph served on named httpserver servers, over h2c without TLS, with
  bounded calls, streams that end on shutdown, interceptors, logged and hidden internal errors, optional reflection and
  httpserver's telemetry.

### Modified Capabilities

- `httpserver`: a server built with unencrypted HTTP/2 enabled also accepts HTTP/2 with prior knowledge over plaintext,
  and a request can see its server shut down.

## Impact

- `http/httpserver`: exported API grows. New: `WithUnencryptedHTTP2`, a `Spec` field that `ProvideServer` turns into it,
  and `ShuttingDown`. Internals change: `http.Server.Protocols` is set for servers that ask for it, and Serve signals the
  shutdown before calling `http.Server.Shutdown`. Minor bump. README and spec updated.
- `grpc/grpcserver`: new module at 0.1.0, under a new group directory `grpc/`.
  - It's a layer over httpserver, as httprouter is: `ProvideServer` provides an httpserver server under the name, and
    `httpserver.ProvideRunner` runs it. It has no runner of its own.
  - Exposure: a `Module` providing a `Provider` that builds a server's handler from its `Config`, services and options,
    the shape httprouter uses. It has a `Config`: httpserver's settings, squashed, plus `max_message_bytes`,
    `max_call_duration` and `reflection`.
  - Dependencies: `connectrpc.com/connect/v2`, `connectrpc.com/grpcreflect/v2`, httpserver and OpenTelemetry's trace
    API. In tests only, `google.golang.org/grpc`, for a plain gRPC client.
  - It adds a root README row and a `go.work` registration.
- Tooling and CI:
  - `protoc-gen-connect-go` (v2) is pinned in `mise.toml`, and installed by the CI jobs that run `make check-generated`;
  - `make/check-generated.sh` names it in its header;
  - the tests' small `.proto` generates code that check is held to.
- No other module changes. httprouter is untouched: gRPC never shares a port with an httprouter server.
- Release order: httpserver first, then grpcserver once that httpserver release is published, one pull request each.
