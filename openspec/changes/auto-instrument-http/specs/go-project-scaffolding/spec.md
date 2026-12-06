# Spec Delta

## ADDED Requirements

### Requirement: Server telemetry comes from the modules

A scaffolded HTTP service SHALL trace and measure its API servers' requests through the modules' own instrumentation, listing the telemetry modules for traces and metrics, and SHALL carry no tracing middleware of its own. Its public server SHALL start its own traces by default, and its internal server SHALL continue its callers'.

#### Scenario: A traced request
- **WHEN** a scaffolded service runs `serve` with a collector endpoint configured and its public API is requested
- **THEN** the collector receives a server span named after the request's method and matched route, and the HTTP server metrics for it

#### Scenario: No tracing code in the scaffold
- **WHEN** a service is scaffolded
- **THEN** none of its server packages wraps the router in otelhttp, and its go.mod doesn't require otelhttp directly

#### Scenario: The public server starts its own traces
- **WHEN** a scaffolded service runs `serve` with no config and a collector endpoint, and its public API is requested with a `traceparent` with trace id T
- **THEN** the exported server span has a trace id other than T and links to the incoming span
