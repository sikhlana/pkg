## RENAMED Requirements

- FROM: `### Requirement: A call is bounded by its deadline and max_call_duration`
- TO: `### Requirement: A call is bounded by its deadline and the maximum call duration`

- FROM: `### Requirement: Messages over max_message_size are refused`
- TO: `### Requirement: Messages over the maximum message size are refused`

## MODIFIED Requirements

### Requirement: A call is bounded by its deadline and the maximum call duration

A call SHALL end at the earlier of the client's deadline and the server's maximum call duration after it started, and
the server's read and write timeouts SHALL NOT end it sooner. A call ended by either deadline SHALL fail with
`DeadlineExceeded`, and its handler's context SHALL end. The maximum call duration SHALL be a developer setting; zero
SHALL mean 5 minutes, and a negative one SHALL fail the server's build, naming `Settings.MaxCallDuration`.

#### Scenario: A stream outlives the write timeout

- **GIVEN** a server whose settings set a 200ms write timeout and no maximum call duration
- **WHEN** a client calls a server-streaming procedure that sends a message every 100ms for 600ms
- **THEN** it receives every message and the stream ends with status OK

#### Scenario: The cap ends a call

- **GIVEN** a server whose settings set a maximum call duration of 300ms
- **WHEN** a client with no deadline calls a procedure that waits for its context to end
- **THEN** the client gets `DeadlineExceeded` after about 300ms, and the handler's context has ended

#### Scenario: The client's deadline comes first

- **GIVEN** a server whose settings set no maximum call duration
- **WHEN** a client with a 200ms deadline calls a procedure that waits for its context to end
- **THEN** the client gets `DeadlineExceeded` after about 200ms, and the handler's context has ended

### Requirement: Messages over the maximum message size are refused

A server SHALL refuse an incoming message larger than its maximum message size with `ResourceExhausted`; the message
SHALL never reach the handler. The maximum message size SHALL be a byte size in the server's developer settings; zero
SHALL mean 4 MiB, and a negative one SHALL fail the server's build, naming `Settings.MaxMessageSize`.

#### Scenario: A message too large

- **GIVEN** a server whose settings set a maximum message size of 1024 bytes
- **WHEN** a client sends a 2048-byte message to a unary procedure
- **THEN** the call fails with `ResourceExhausted` and the handler isn't called

#### Scenario: A message limit with a unit

- **WHEN** the config file sets `max_message_size: 1KiB` in a gRPC server's section
- **THEN** loading the config fails naming the key as unknown, since the limit is the developer's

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

- **WHEN** a client sends a unary message over the server's maximum message size
- **THEN** the span is named after the procedure and carries `RESOURCE_EXHAUSTED`

#### Scenario: A capped call

- **WHEN** a call ends at the server's maximum call duration and its handler returns its context's error
- **THEN** the span carries `DEADLINE_EXCEEDED`, as the client got

#### Scenario: A downstream call's error

- **WHEN** a handler returns the `NotFound` error a downstream Connect call gave it
- **THEN** the span carries `INTERNAL`, as the client got, and its status is an error

#### Scenario: A cancelled call

- **WHEN** a client cancels a call
- **THEN** the span carries `CANCELLED`

### Requirement: Names and config are checked

A server or interceptor name SHALL be non-empty and hold only lowercase letters, digits, `-` and `_`; any other SHALL
fail startup with an error matching the invalid-name sentinel. A server's config SHALL be validated as httpserver's is,
each problem reported under its key, and its settings SHALL be checked when the server is built, as httpserver's are,
a negative maximum message size or call duration failing the build, naming its settings field.

#### Scenario: An invalid name

- **WHEN** a server is provided under the name `grpc server`
- **THEN** startup fails with the invalid-name sentinel, naming it

#### Scenario: A name with a capital or a dot

- **WHEN** a server is provided under the name `GRPC`, or an interceptor for `grpc.v1`, which no server has
- **THEN** startup fails with the invalid-name sentinel, naming it, not the unknown-server sentinel

#### Scenario: A negative message limit

- **GIVEN** a server whose settings set a maximum message size of -1
- **WHEN** a command builds the server
- **THEN** startup fails, naming `Settings.MaxMessageSize`

## ADDED Requirements

### Requirement: A server is built from its spec

A server SHALL be built from the spec its constructor returns: the operator's config, holding httpserver's keys and
`reflection`, and the developer's settings, holding httpserver's settings and the server's maximum message size and call
duration. Operator config SHALL hold no setting. A constructor that doesn't return the server's spec SHALL fail startup
with an error matching the invalid-build sentinel, naming the server.

#### Scenario: httpserver's settings reach the server

- **GIVEN** a running server `grpc` whose settings set a drain delay of 2s
- **WHEN** its context ends, and a client calls a unary procedure 1s later
- **THEN** the call is answered

#### Scenario: Not operator config

- **WHEN** the config file sets `max_call_duration` or `write_timeout` in a gRPC server's section
- **THEN** loading the config fails naming the key as unknown

#### Scenario: A constructor returning the config

- **WHEN** server `grpc` is provided with a constructor returning its config rather than its spec
- **THEN** startup fails with an error matching the invalid-build sentinel, naming `grpc`
