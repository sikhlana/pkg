# Spec Delta

## ADDED Requirements

### Requirement: The app's instrumentation doesn't reach the health server

The health server SHALL NOT be instrumented with the app's tracer provider, meter provider or propagator, so probes on it are never traced or measured as server requests. Tracing the readiness checks stays with its own opt-in.

#### Scenario: Telemetry in the app
- **WHEN** the app provides a recording tracer provider and a recording meter provider, and a probe is requested from the health server
- **THEN** neither provider records a server span or server metric for the probe
