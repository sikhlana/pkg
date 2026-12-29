# Proposal

## Why

An app that lists `telemetry` exports metrics for its servers, clients and pools, and nothing about the Go runtime
underneath them. A latency spike caused by garbage collection, or by goroutines waiting for a CPU, then looks the same
as a slow dependency. OpenTelemetry maintains an instrumentation for exactly this, and every service wants it.

## What Changes

- With metric export on, `telemetry/metric` also exports OpenTelemetry's Go runtime metrics: memory used, allocated
  bytes and objects, the collector's heap goal, goroutine count, GOMAXPROCS, GOGC, how long goroutines wait to run, and
  GOMEMLIMIT when one is set. No flag turns it on.
- Three more, which show garbage collection itself (cycles, pause durations and CPU time), are exported when the operator
  names them in `OTEL_GO_X_RUNTIME_METRICS_OPTIN`, the variable OpenTelemetry's instrumentation reads.
- Listing `metric.Module` now builds the meter provider even when nothing in the app takes it, so a worker with no
  instrumented module still exports them. A bad metric variable or TLS file therefore fails such an app's startup, where
  before nothing read it.
- A meter provider the app supplies gets none of these metrics. It's provided unchanged, as today, but a constructor
  given for it now always runs.
- `telemetry` moves to OpenTelemetry 1.48, which the instrumentation's version with the opt-in metrics needs. **BREAKING**
  for one setting, by OpenTelemetry's own change: an endpoint variable's scheme now always decides between plaintext and
  TLS, where `OTEL_EXPORTER_OTLP_INSECURE` used to override it both ways.
- On stop, the span flush and the final metric export each take at most three quarters of the time left, so a dead
  collector no longer makes stopping fail. OpenTelemetry 1.48 keeps retrying one over HTTP too, and every app now has
  metrics to export on stop, so without this most apps would fail to stop while their collector is down.
- The README and the spec say that, when the module builds a provider, an unsupported `OTEL_TRACES_EXPORTER` or
  `OTEL_METRICS_EXPORTER` fails startup whether or not an endpoint is set. That's what the code does and
  `docs/telemetry.md` gives the reason for; both said "with export on".

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `telemetry`: Go runtime metrics are exported with the app's metrics, more of them can be opted in to through the
  environment, and the metric module checks its settings whether or not anything takes its provider. One requirement's
  wording is corrected to what the module already does.

## Impact

- `telemetry`: exported API gains `telemetry.FlushContext`; `metric.New` and `metric.Module` do more. New direct
  dependency `go.opentelemetry.io/contrib/instrumentation/runtime`, and OpenTelemetry's modules go from 1.47 to 1.48.
  Minor bump.
- An app that already calls the instrumentation's `Start` on the injected provider, or with no provider under
  `telemetry.InstallGlobals`, has to remove that call when it upgrades. With both, the values add up: GOMAXPROCS,
  goroutines and memory all read double, without an error.
- With the collector down, an app that exports traces over HTTP now takes up to three quarters of the stop timeout to
  stop, 11.25 seconds by default, where it took none: OpenTelemetry 1.48 retries a refused connection there.
- Over HTTP, an export is given up after 10 seconds of failed attempts by default, where it was retried for 30, so an
  outage longer than that loses spans and metrics it used not to. This is OpenTelemetry 1.48's change, and
  `OTEL_EXPORTER_OTLP_TIMEOUT` raises it.
- `OTEL_GO_X_CARDINALITY_LIMIT` no longer raises the limit of 2,000 series per metric: OpenTelemetry 1.48 removed it.
- Every app that exports metrics sends about nine more on upgrading, one of them a histogram of 162 buckets. Operators
  who pay per series should know before they upgrade.
- An app whose commands share one set of modules now exports from every command, including short ones that record
  nothing.
- No other module changes. Apps from the `http-service` scaffold list `metric.Module` already, so they get the metrics
  with the next `telemetry` release and no template changes.
