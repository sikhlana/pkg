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
