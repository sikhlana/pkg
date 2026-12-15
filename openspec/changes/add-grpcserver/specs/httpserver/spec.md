# Spec Delta

## MODIFIED Requirements

### Requirement: TLS through tlsconfig, with HTTP/2

With TLS enabled, a server SHALL serve TLS using the `tls.Config` tlsconfig builds from its TLS section, so key pairs and client CAs rotate and client certificates are checked as tlsconfig defines. It SHALL offer HTTP/2 and HTTP/1.1 through ALPN. With TLS disabled, it SHALL serve plaintext HTTP/1.1 and SHALL NOT offer cleartext HTTP/2, unless it was built with unencrypted HTTP/2 enabled.

#### Scenario: HTTP/2 over TLS
- **WHEN** a client offering `h2` and `http/1.1` connects to a server with TLS enabled
- **THEN** the connection negotiates HTTP/2

#### Scenario: HTTP/1.1 over TLS
- **WHEN** a client offering only `http/1.1` connects to a server with TLS enabled
- **THEN** the request is served over HTTP/1.1

#### Scenario: A rotated key pair
- **WHEN** a running server's key pair files are replaced with a new valid pair and the reload interval passes
- **THEN** a new connection is served with the new certificate

#### Scenario: Plaintext
- **WHEN** a client connects to a server with TLS disabled
- **THEN** the request is served over plaintext HTTP/1.1

#### Scenario: No cleartext HTTP/2 by default
- **WHEN** a client sends the HTTP/2 connection preface to a server with TLS disabled and unencrypted HTTP/2 not enabled
- **THEN** the connection isn't served as HTTP/2

### Requirement: A server exposes the handler it serves

A server SHALL return, on request, the handler serving uses: the handler its Provider was given, inside its telemetry when it's instrumented. It SHALL NOT include what serving adds per connection: the client IP resolver and the shutdown signal in each request's context, TLS and the timeouts. With no telemetry, it SHALL return exactly the handler the Provider was given.

#### Scenario: An instrumented server
- **WHEN** a server is built with a recording tracer provider and a request is sent straight to the handler it returns
- **THEN** the provider records a server span for the request

#### Scenario: A server with no telemetry
- **WHEN** a server is built with no tracer provider, meter provider or propagator
- **THEN** the handler it returns is the handler its Provider was given

#### Scenario: No resolver outside serving
- **WHEN** a server whose config trusts `10.0.0.0/8` is built with a recording tracer provider, and a request from `10.1.2.3:1234` with `X-Forwarded-For: 203.0.113.7` is sent straight to the handler it returns, without a resolver in its context
- **THEN** the recorded span's `client.address` is `10.1.2.3`, the remote address

#### Scenario: No shutdown signal outside serving
- **WHEN** a request is sent straight to the handler a server returns, and checks the shutdown signal
- **THEN** it never fires

## ADDED Requirements

### Requirement: Unencrypted HTTP/2 is per-server wiring

A server SHALL be buildable with unencrypted HTTP/2 enabled, set by the code that builds or provides it and never by its config. Built so with TLS disabled, it SHALL accept HTTP/2 with prior knowledge beside HTTP/1.1. With TLS enabled the setting SHALL change nothing. Under fx, the constructor of a named server SHALL be able to enable it for that server alone.

#### Scenario: Prior-knowledge HTTP/2 over plaintext

- **GIVEN** a server built with unencrypted HTTP/2 enabled and TLS disabled
- **WHEN** a client connects speaking HTTP/2 with prior knowledge
- **THEN** the request is served over HTTP/2

#### Scenario: HTTP/1.1 still served

- **GIVEN** a server built with unencrypted HTTP/2 enabled and TLS disabled
- **WHEN** a client sends an HTTP/1.1 request
- **THEN** it's served over HTTP/1.1

#### Scenario: One named server only

- **GIVEN** named servers `grpc`, whose constructor enables unencrypted HTTP/2, and `api`, whose doesn't, both without TLS
- **WHEN** a client speaks HTTP/2 with prior knowledge to each
- **THEN** `grpc` serves it over HTTP/2 and `api` doesn't

#### Scenario: Not an operator setting

- **WHEN** the config file sets `unencrypted_http2` in a server's section
- **THEN** loading the config fails naming the key as unknown

### Requirement: Requests can see their server shut down

A request a server serves SHALL be able to get, from its context, a signal that fires once when that server shuts down:
after its serve context has ended and its drain delay has passed, as it stops accepting connections. The signal SHALL
NOT fire before then, during the drain delay included, and SHALL never fire for a context no server gave.

#### Scenario: A request open at shutdown

- **GIVEN** a server with a 200ms drain delay serving a request that waits on the shutdown signal
- **WHEN** the server's context ends
- **THEN** the signal fires about 200ms later, and the request can still finish and respond

#### Scenario: Not before shutdown

- **GIVEN** a running server whose context hasn't ended
- **WHEN** a request checks the shutdown signal
- **THEN** it hasn't fired

#### Scenario: Outside a server

- **WHEN** code checks the shutdown signal on a context no server gave
- **THEN** it never fires
