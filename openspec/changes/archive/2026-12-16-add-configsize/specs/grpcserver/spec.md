# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: Messages over max_message_bytes are refused`
- TO: `### Requirement: Messages over max_message_size are refused`

## MODIFIED Requirements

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
