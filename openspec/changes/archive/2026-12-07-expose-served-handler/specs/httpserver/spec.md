# Spec Delta

## ADDED Requirements

### Requirement: A server exposes the handler it serves

A server SHALL return, on request, the handler serving uses: the handler its Provider was given, inside its telemetry when it's instrumented. It SHALL NOT include what serving adds per connection: the client IP resolver in each request's context, TLS and the timeouts. With no telemetry, it SHALL return exactly the handler the Provider was given.

#### Scenario: An instrumented server
- **WHEN** a server is built with a recording tracer provider and a request is sent straight to the handler it returns
- **THEN** the provider records a server span for the request

#### Scenario: A server with no telemetry
- **WHEN** a server is built with no tracer provider, meter provider or propagator
- **THEN** the handler it returns is the handler its Provider was given

#### Scenario: No resolver outside serving
- **WHEN** a server whose config trusts `10.0.0.0/8` is built with a recording tracer provider, and a request from `10.1.2.3:1234` with `X-Forwarded-For: 203.0.113.7` is sent straight to the handler it returns, without a resolver in its context
- **THEN** the recorded span's `client.address` is `10.1.2.3`, the remote address
