# Proposal

## Why

The next modules are data clients (redis, postgres, mysql), and their OpenTelemetry instrumentations record metrics as well as spans. The constitution says modules take a `metric.MeterProvider` by injection, but telemetry has no metric signal to inject. Without one, those instrumentations fall back to OpenTelemetry's global meter provider, which the injection rule and `.golangci.yml` ban. The metric signal has to land first, as its own release tier.

## What Changes

- New package `telemetry/metric`, mirroring `telemetry/trace`. It provides the app's `metric.MeterProvider`:
  - an SDK provider exporting over OTLP HTTP when an endpoint is configured for metrics;
  - a no-op provider otherwise;
  - the app's own provider unchanged when the app supplies one.

  It has no Config of its own. The shared telemetry Config (endpoint, headers, TLS) applies to it, and the export interval and timeout come from `OTEL_METRIC_EXPORT_INTERVAL` and `OTEL_METRIC_EXPORT_TIMEOUT`, which the SDK reads. Trace treats its batching settings the same way.
- New package `telemetry/metric/otlpgrpc`, which exports metrics over OTLP gRPC instead, so only apps that import it build gRPC.
- Shared OTLP plumbing moves from `telemetry/trace` to the `telemetry` core, so the two signals share it instead of copying it:
  - the protocol constants;
  - the check that the environment's protocol matches the wired exporter, and its sentinel;
  - joining a signal's path onto a configured endpoint.

  `telemetry/trace` keeps its exported names, which now point at the core's, so its API doesn't change.
- `telemetry.InstallGlobals` also sets OpenTelemetry's global meter provider when the app has one.
- The warning that settings are unused, logged when the app supplies its own provider, now counts only the signal's own settings. The shared config endpoint feeds both signals, so supplying one signal's provider no longer makes the other signal's endpoint look unused. This changes trace's warning too.
- Out of scope:
  - Go runtime metrics, a follow-up option.
  - A Prometheus scrape endpoint, parked: export is OTLP push only.
  - Instrumenting the existing HTTP modules with metrics.

## Capabilities

### New Capabilities

None. `telemetry/metric` is a package inside the `telemetry` module, which shares the module's spec.

### Modified Capabilities

- `telemetry`:
  - New requirements for the metric signal: when metrics export, over which protocol, the export interval and timeout, the shared resource, no background work before start, build failures, an unreachable collector never failing the app, and a supplied meter provider.
  - Modified requirements:
    - the export settings name metrics' per-signal variables;
    - the before-start rule for spans keeps its wording but applies only to spans;
    - the supplied-tracer-provider warning counts only trace's own settings;
    - the globals requirement covers the meter provider.

## Impact

- `telemetry` module (one module, one VERSION):
  - core package: exported API grows (the protocol constants, the protocol check and its sentinel, the endpoint path method), and `InstallGlobals` also sets the meter provider;
  - `telemetry/trace`: internals only, plus a behaviour change. Its protocol constants and `ErrUnsupportedProtocol` keep their names and now point at the core's. Its unused-settings warning no longer counts the shared config endpoint;
  - `telemetry/trace/otlpgrpc`: internals only;
  - `telemetry/metric` and `telemetry/metric/otlpgrpc`: new packages.
- Exposure shape of `telemetry/metric`: a singleton, as for trace: `Module` provides `New`'s `metric.MeterProvider`. It has no Config and no runner: its periodic export is background flushing inside the SDK, as trace's batch processor is.
- New dependencies in `telemetry/go.mod`:
  - `go.opentelemetry.io/otel/metric` (already indirect), `go.opentelemetry.io/otel/sdk/metric` and `go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp`;
  - `go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc`, imported only by `telemetry/metric/otlpgrpc`.
- No other module changes. The data client modules, and passing a meter provider to the HTTP modules' instrumentation, come in later changes.
