# Spec Delta

## ADDED Requirements

### Requirement: Servers are instrumented when the app has telemetry

When a tracer provider, a meter provider or a propagator is given to the Provider, through the fx graph or by hand, every request a server it builds serves SHALL get a server span and the HTTP server metrics. An incoming W3C trace context SHALL be continued. An absent provider or propagator SHALL be replaced by a no-op, never by OpenTelemetry's globals. With none given, the handler SHALL NOT be wrapped.

#### Scenario: A tracer provider in the graph
- **WHEN** the app provides a recording tracer provider and a server serves a request carrying a `traceparent` with trace id T
- **THEN** the provider records one server span for the request, with trace id T and the incoming span as its parent

#### Scenario: A meter provider in the graph
- **WHEN** the app provides a recording meter provider and a server serves a request
- **THEN** the provider records `http.server.request.duration` for the request

#### Scenario: Only a propagator
- **WHEN** the app provides only a propagator and a server serves a request carrying a `traceparent` with trace id T
- **THEN** the handler's request context carries a span context with trace id T, and nothing is recorded

#### Scenario: Nothing given
- **WHEN** the Provider is given no tracer provider, meter provider or propagator, and OpenTelemetry's globals hold recording providers
- **THEN** the handler's request context carries no otelhttp labeler, and the globals record nothing

#### Scenario: The globals stay out of a partial set
- **WHEN** the Provider is given only a tracer provider, and OpenTelemetry's global meter provider records
- **THEN** a request is traced, and the global meter provider records nothing

### Requirement: The server span covers the whole chain

The instrumentation SHALL sit outside every server middleware, so the server span is active in the context every middleware and the handler receive, and the measured duration covers them.

#### Scenario: The outermost middleware runs inside the span
- **WHEN** a server has a middleware with order -1000 and the app provides a recording tracer provider
- **THEN** that middleware's request context carries the server span

### Requirement: A public server starts its own traces

When a server's config sets `public_endpoint`, its server span SHALL start a new trace that links to the incoming span context instead of continuing it, the incoming span context SHALL NOT reach the handler's request context unless the server span replaced it, and the incoming baggage SHALL NOT reach it at all. Unset, the incoming trace context and baggage SHALL be continued. It's configured per server and only matters when the server is instrumented.

#### Scenario: A public server
- **WHEN** a server with `public_endpoint` set and a recording tracer provider serves a request carrying a sampled `traceparent` with trace id T and a `baggage` header
- **THEN** the recorded server span has a trace id other than T, is a root span with a link to the incoming span, and the handler's request context carries no baggage

#### Scenario: A server that isn't public
- **WHEN** a server without `public_endpoint` and with a recording tracer provider serves a request carrying a `traceparent` with trace id T and a `baggage` header
- **THEN** the recorded server span has trace id T, and the handler's request context carries the baggage

#### Scenario: Per server
- **WHEN** an app has a public server with `public_endpoint` set and an internal server without it, and each serves a request carrying a `traceparent` with trace id T
- **THEN** only the internal server's span has trace id T

#### Scenario: A public server with tracing off
- **WHEN** a server with `public_endpoint` set is given a no-op tracer provider and a propagator, and serves a request carrying a `traceparent` with trace id T and a `baggage` header
- **THEN** the handler's request context carries no span context with trace id T and no baggage

#### Scenario: A public server with only a propagator
- **WHEN** a server with `public_endpoint` set is given only a propagator and serves a request carrying a `traceparent` with trace id T and a `baggage` header
- **THEN** the handler's request context carries no span context with trace id T and no baggage
