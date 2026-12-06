# Spec Delta

## ADDED Requirements

### Requirement: Clients are instrumented when the app has telemetry

When a tracer provider, a meter provider or a propagator is given to the Provider, through the fx graph or by hand, every request a client it builds sends SHALL get a client span and the HTTP client metrics, and the trace context SHALL be injected into the outgoing request. An absent provider or propagator SHALL be replaced by a no-op, never by OpenTelemetry's globals. With none given, the transport SHALL NOT be wrapped.

#### Scenario: A tracer provider in the graph
- **WHEN** the app provides a recording tracer provider and the W3C propagator, and a client sends a request from a context carrying span S
- **THEN** the provider records a client span whose parent is S, and the server receives a `traceparent` naming that client span

#### Scenario: A meter provider in the graph
- **WHEN** the app provides a recording meter provider and a client sends a request
- **THEN** the provider records `http.client.request.duration` for the request

#### Scenario: Nothing given
- **WHEN** the Provider is given no tracer provider, meter provider or propagator, and OpenTelemetry's globals hold recording providers
- **THEN** a request is sent without a `traceparent`, and the globals record nothing

### Requirement: Client instrumentation sits inside the middleware

The instrumentation SHALL wrap the transport itself, inside every middleware, so each attempt a middleware makes and each redirect hop SHALL get its own client span. `http.Client`'s `CloseIdleConnections` SHALL still reach the transport.

#### Scenario: A retrying middleware
- **WHEN** a middleware calls the next round tripper twice for one request and the app provides a recording tracer provider
- **THEN** the provider records two client spans

#### Scenario: A redirect
- **WHEN** a request is redirected once and the app provides a recording tracer provider
- **THEN** the provider records a client span for each hop

#### Scenario: Idle connections close through the instrumentation
- **WHEN** an instrumented client has an idle connection and its `CloseIdleConnections` is called
- **THEN** the idle connection is closed

### Requirement: An external client sends no baggage

When a client's config sets `external`, an instrumented client SHALL inject the trace context into each request without the baggage in the request's context, so the caller's baggage doesn't reach hosts outside the system. Unset, the client SHALL inject both. It's configured per client and only matters when the client is instrumented.

#### Scenario: An external client
- **WHEN** a client with `external` set, given a recording tracer provider and the W3C trace context and baggage propagator, sends a request from a context carrying a span and baggage
- **THEN** the server receives a `traceparent` and no `baggage` header

#### Scenario: An internal client
- **WHEN** a client without `external`, given a recording tracer provider and the W3C trace context and baggage propagator, sends a request from a context carrying a span and baggage
- **THEN** the server receives a `traceparent` and the `baggage` header

#### Scenario: Per client
- **WHEN** an app has an external client with `external` set and an internal client without it, and each sends a request from a context carrying baggage
- **THEN** only the internal client's request carries the `baggage` header
