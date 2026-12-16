# grpcserver Specification

## Purpose

Lets an fx app serve gRPC services, built from its graph, on named servers of the shared HTTP server stack, answering
plain gRPC clients over plaintext or TLS, with bounded calls, streams that end cleanly when the server shuts down, and no internal error
text on the wire.

## Requirements

### Requirement: Services from the graph are served on a named server

A named server SHALL serve every service its constructors return, each registering its procedures, and SHALL be run,
given middleware and injected through httpserver under the same name. A service constructor listed for two servers
SHALL be built for each. One that returns no service SHALL be left out.

#### Scenario: Two services on one server

- **GIVEN** server `grpc` provided with the constructors of `SitesService` and `UsersService`, and opted in to running
- **WHEN** a client calls a procedure of each
- **THEN** both are answered by their own implementation

#### Scenario: A nil service

- **GIVEN** a service constructor that returns no service
- **WHEN** the server is built
- **THEN** it builds and serves the other services

### Requirement: A service that fails to register fails startup

A service whose registration panics SHALL fail startup with an error matching an exported sentinel, naming the server
and carrying the panic. Two services registering the same procedure on one server SHALL fail so, naming the procedure.

#### Scenario: The same service twice

- **WHEN** server `grpc` is provided with two constructors registering `SitesService`
- **THEN** startup fails with the service-registration sentinel, naming `grpc` and a procedure of
  `acme.v1.SitesService`

#### Scenario: A panic while registering

- **WHEN** a service's registration panics because a dependency it registers with is nil
- **THEN** startup fails with the service-registration sentinel, naming the server and carrying the panic

### Requirement: Unknown procedures are unimplemented

A call to a procedure the server doesn't serve SHALL fail with `Unimplemented`, whether its service is unknown or only
its method is.

#### Scenario: An unknown method of a served service

- **GIVEN** a server serving `SitesService`
- **WHEN** a gRPC client calls `/acme.v1.SitesService/Missing`
- **THEN** the call fails with `Unimplemented`

#### Scenario: An unknown service

- **WHEN** a gRPC client calls `/acme.v1.MissingService/Get`
- **THEN** the call fails with `Unimplemented`

### Requirement: Plain gRPC clients connect with or without TLS

A server SHALL answer the gRPC, gRPC-Web and Connect protocols. With TLS disabled, it SHALL accept gRPC over HTTP/2 with
prior knowledge, and the Connect protocol over HTTP/1.1. With TLS enabled, it SHALL serve gRPC over HTTP/2 negotiated
through ALPN.

#### Scenario: A gRPC client without TLS

- **GIVEN** a server with TLS disabled
- **WHEN** a grpc-go client with insecure credentials calls a unary procedure
- **THEN** it gets the response over HTTP/2

#### Scenario: A gRPC client with TLS

- **GIVEN** a server with TLS enabled
- **WHEN** a grpc-go client trusting its certificate calls a unary procedure
- **THEN** it gets the response over HTTP/2

#### Scenario: Connect over HTTP/1.1

- **GIVEN** a server with TLS disabled
- **WHEN** a Connect client using HTTP/1.1 calls a unary procedure
- **THEN** it gets the response

#### Scenario: A server stream

- **WHEN** a gRPC client calls a server-streaming procedure that sends three messages
- **THEN** it receives all three and the stream ends with status OK

### Requirement: A call is bounded by its deadline and max_call_duration

A call SHALL end at the earlier of the client's deadline and `max_call_duration` after it started, and the server's read
and write timeouts SHALL NOT end it sooner. A call ended by either deadline SHALL fail with `DeadlineExceeded`, and its
handler's context SHALL end. An unset `max_call_duration` SHALL mean 5 minutes; a negative one SHALL fail validation
under its key.

#### Scenario: A stream outlives the write timeout

- **GIVEN** a server whose `write_timeout` is 200ms and `max_call_duration` is unset
- **WHEN** a client calls a server-streaming procedure that sends a message every 100ms for 600ms
- **THEN** it receives every message and the stream ends with status OK

#### Scenario: The cap ends a call

- **GIVEN** a server with `max_call_duration: 300ms`
- **WHEN** a client with no deadline calls a procedure that waits for its context to end
- **THEN** the client gets `DeadlineExceeded` after about 300ms, and the handler's context has ended

#### Scenario: The client's deadline comes first

- **GIVEN** a server with `max_call_duration` unset
- **WHEN** a client with a 200ms deadline calls a procedure that waits for its context to end
- **THEN** the client gets `DeadlineExceeded` after about 200ms, and the handler's context has ended

### Requirement: Streams end with Unavailable when the server shuts down

When a server shuts down, every streaming call still open on it, client, server or bidi, SHALL end with `Unavailable`,
carrying a fixed message, its handler's context SHALL end, and a handler waiting to receive a message SHALL stop
waiting. Unary calls SHALL be left to finish within the server's shutdown timeout.

#### Scenario: A stream open at shutdown

- **GIVEN** a running server with an open server-streaming call that sends forever
- **WHEN** the server's context ends and its drain delay passes
- **THEN** the client's stream ends with `Unavailable`, and the server finishes shutting down without a shutdown timeout

#### Scenario: A bidi handler waiting to receive

- **GIVEN** a running server with an open bidi call whose handler waits for a message the client never sends
- **WHEN** the server's context ends and its drain delay passes
- **THEN** the client's stream ends with `Unavailable`, the handler returns, and the server finishes shutting down without a
  shutdown timeout

#### Scenario: A unary call in flight

- **GIVEN** a running server with a unary call that takes 200ms
- **WHEN** the server shuts down 50ms into it
- **THEN** the call completes with its response

### Requirement: Messages over max_message_size are refused

A server SHALL refuse an incoming message larger than `max_message_size` with `ResourceExhausted`; the message SHALL
never reach the handler. `max_message_size` SHALL take a size, as text with an SI or IEC unit, such as `8MiB` or `8MB`,
or as a number of bytes, as configsize decodes it. An unset value SHALL mean 4 MiB; a negative number SHALL fail
validation under its key.

#### Scenario: A message too large

- **GIVEN** a server with `max_message_size: 1024`
- **WHEN** a client sends a 2048-byte message to a unary procedure
- **THEN** the call fails with `ResourceExhausted` and the handler isn't called

#### Scenario: A message limit with a unit

- **GIVEN** a server loaded from a config setting `max_message_size: 1KiB`
- **WHEN** a client sends a 2048-byte message to a unary procedure
- **THEN** the call fails with `ResourceExhausted` and the handler isn't called

### Requirement: Internal errors stay off the wire

Only an error a handler builds as a Connect error SHALL reach the client with its message and details. Any other error
SHALL reach it as a bare code with none of the error's text: a context error as `Canceled` or `DeadlineExceeded`, an
error from a downstream call as `Internal`, and the rest as `Unknown`. A panic SHALL reach it as `Internal` with a fixed
message, and the server SHALL keep serving.

#### Scenario: A plain error

- **WHEN** a handler returns `errors.New("pq: connection refused to 10.0.0.5")`
- **THEN** the client gets `Unknown` with no message

#### Scenario: A context error with detail

- **WHEN** a handler returns an error wrapping `context.DeadlineExceeded` whose text names `10.0.0.5`
- **THEN** the client gets `DeadlineExceeded` with no message that names the address

#### Scenario: A downstream call's error

- **WHEN** a handler returns the `NotFound` error a downstream Connect call gave it
- **THEN** the client gets `Internal` with no message

#### Scenario: A coded error

- **WHEN** a handler returns a Connect error with code `NotFound` and message "site not found"
- **THEN** the client gets `NotFound` with "site not found"

#### Scenario: A panic

- **WHEN** a handler panics
- **THEN** the client gets `Internal`, and the server keeps serving other calls

### Requirement: Failures the client can't see are logged

Every failure that reaches the client without a message of the handler's SHALL be logged at error on the server, naming
the procedure: a plain error, a downstream call's error, a context error while the call's own context is live, and a
panic, with its stack. A Connect error the handler built, and a context error once the call's own context has ended,
SHALL NOT be logged at error.

#### Scenario: A plain error is logged

- **WHEN** a handler returns `errors.New("pq: connection refused to 10.0.0.5")`
- **THEN** the server logs the error at error with the procedure

#### Scenario: A panic is logged

- **WHEN** a handler panics
- **THEN** the server logs the panic at error with its stack and the procedure

#### Scenario: A coded error isn't logged

- **WHEN** a handler returns a Connect error with code `NotFound`
- **THEN** nothing is logged at error

#### Scenario: A cancelled call

- **WHEN** a client cancels a call and its handler returns its context's error
- **THEN** nothing is logged at error

#### Scenario: A drained stream

- **WHEN** a stream ends with `Unavailable` because the server shut down
- **THEN** nothing is logged at error

#### Scenario: A query's own timeout

- **WHEN** a handler returns `context.DeadlineExceeded` from a database query whose own timeout passed, while the call's
  context is still live
- **THEN** the server logs it at error

### Requirement: Interceptors run in order

A server SHALL run every interceptor provided for its name, and every interceptor given to its Provider by hand, lowest
order outermost, with an interceptor's own order replaced when one is given at registration. Equal orders SHALL NOT fail
startup; interceptors given in one slice SHALL keep their given order among equal orders. A constructor returning no
interceptor SHALL leave it out.

#### Scenario: Order decides

- **GIVEN** interceptors `auth` with order 10 and `logging` with order 0, both for server `grpc`
- **WHEN** a call is served
- **THEN** `logging` runs before `auth`, and the handler after both

#### Scenario: Another server's interceptor

- **GIVEN** an interceptor provided for server `admin`
- **WHEN** server `grpc` serves a call
- **THEN** that interceptor doesn't run

#### Scenario: Interceptors given by hand

- **GIVEN** a server built without fx, given interceptors `a` and `b` with equal orders, in that order
- **WHEN** a call is served
- **THEN** `a` runs before `b`

### Requirement: Interceptors for an unknown server fail startup

Providing an interceptor for a name no grpcserver server has SHALL fail startup with an error matching the
unknown-server sentinel, naming it, without building any server.

#### Scenario: An unknown name

- **WHEN** an interceptor is provided for `grcp` and no grpcserver server has that name
- **THEN** startup fails with the unknown-server sentinel, naming `grcp`

### Requirement: Reflection lists the served services when the operator turns it on

With `reflection: true`, a server SHALL answer the gRPC server reflection service, listing every service it serves and
describing them from their generated descriptors, through the server's interceptors. Without it, the reflection service
SHALL be unimplemented, like any other unknown service.

#### Scenario: Listing services

- **GIVEN** a server with `reflection: true` serving `SitesService`
- **WHEN** a reflection client lists services
- **THEN** the list holds `acme.v1.SitesService`

#### Scenario: Reflection off

- **GIVEN** a server with `reflection` unset
- **WHEN** a reflection client lists services
- **THEN** the call fails with `Unimplemented`

### Requirement: The request span is named after the procedure

When the server is instrumented, the span httpserver starts for every call to a served service SHALL be named after the
procedure, without its leading slash, and SHALL carry the RPC system for the protocol used, the procedure as the method
and the code the client receives. Its status SHALL be an error for the codes counted as server faults: Unknown,
DeadlineExceeded, Unimplemented, Internal, Unavailable and DataLoss. No second span SHALL be started for the call.

#### Scenario: A successful call

- **GIVEN** an instrumented server
- **WHEN** a gRPC client calls `/acme.v1.SitesService/Get` successfully
- **THEN** one server span is recorded, named `acme.v1.SitesService/Get`, with `rpc.system.name` `grpc`, `rpc.method`
  `acme.v1.SitesService/Get` and `rpc.response.status_code` `OK`

#### Scenario: A client fault

- **WHEN** a call fails with `NotFound`
- **THEN** its span carries `NOT_FOUND` and its status isn't an error

#### Scenario: A server fault matches the client

- **WHEN** a handler panics, or returns a plain error
- **THEN** the span's code is the one the client got, `INTERNAL` or `UNKNOWN`, and its status is an error

#### Scenario: A message too large is still named

- **WHEN** a client sends a unary message over `max_message_size`
- **THEN** the span is named after the procedure and carries `RESOURCE_EXHAUSTED`

#### Scenario: A capped call

- **WHEN** a call ends at `max_call_duration` and its handler returns its context's error
- **THEN** the span carries `DEADLINE_EXCEEDED`, as the client got

#### Scenario: A downstream call's error

- **WHEN** a handler returns the `NotFound` error a downstream Connect call gave it
- **THEN** the span carries `INTERNAL`, as the client got, and its status is an error

#### Scenario: A cancelled call

- **WHEN** a client cancels a call
- **THEN** the span carries `CANCELLED`

### Requirement: An unknown method's name stays out of telemetry

A call to a method a served service doesn't have SHALL record `_OTHER` as its method, in the span's name and on the
metrics, and SHALL keep the name the client sent on the span alone, as `rpc.method_original`, so clients can't create
unbounded metric series.

#### Scenario: A made-up method

- **GIVEN** an instrumented server serving `SitesService`
- **WHEN** a client calls `/acme.v1.SitesService/Whatever123`
- **THEN** the span is named `_OTHER` with `rpc.method` `_OTHER` and `rpc.method_original`
  `acme.v1.SitesService/Whatever123`, and the metrics carry `_OTHER`

### Requirement: Names and config are checked

A server or interceptor name SHALL be non-empty and hold only ASCII letters, digits, `-`, `_` and `.`; any other SHALL
fail startup with an error matching the invalid-name sentinel. A server's config SHALL be validated as httpserver's is,
plus its own keys, each problem reported under its key.

#### Scenario: An invalid name

- **WHEN** a server is provided under the name `grpc server`
- **THEN** startup fails with the invalid-name sentinel, naming it

#### Scenario: A negative message limit

- **GIVEN** a server config with `max_message_size: -1`
- **WHEN** the config is validated
- **THEN** it fails under `max_message_size`
