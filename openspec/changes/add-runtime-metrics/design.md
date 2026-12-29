# Design

## Context

See proposal.md for why. Facts that shape the approach, checked against `origin/main` at 0af9ab0 and
`contrib/instrumentation/runtime` v0.73.0:

- **The instrumentation comes in two halves.** `Start` registers observable instruments on a meter provider. `NewProducer`
  returns an `sdkmetric.Producer` for the histograms Go has already bucketed (`go.schedule.duration`, and the opt-in
  `go.memory.gc.pause.duration`), and a producer can only be given to a reader when the reader is built.
- **`metric.New` builds that reader.** The app's provider has a `ManualReader`, which the periodic export reads through a
  bridge from start to stop (docs/telemetry.md, "Metrics export through a bridge started on start").
- **`metric.Module` only provides `New`.** fx builds the provider when something takes it, so today an app where nothing
  does builds no exporter and reads no metric variable.
- **v0.72.0, which matches the repo's OpenTelemetry 1.47, has no opt-in metrics.** v0.73.0 has them and needs 1.48.
  Seven modules here already require 1.48.
- **Neither half starts a goroutine.** Both read `runtime/metrics` when collected from, about 0.1 ms each time.

The approach was tried on a throwaway copy of the module on 2026-12-29. Its existing tests pass under `-race`, except
`TestExportsOverGRPC`, which expects the collector to receive one metric and nothing else.

## Goals / Non-Goals

**Goals:**

- An app that exports metrics exports the runtime's too, with no line of its own.
- An operator can turn on garbage collection detail for one deployment without a new build.

**Non-Goals:**

- Setting GOGC or GOMEMLIMIT, from the container's limit or otherwise. These metrics report them.
- Profiles and execution traces, `runtime/trace`'s flight recorder included.
- Vendor metric names, such as dd-trace-go's `runtime.go.metrics.*`.
- A switch that turns the metrics off while others export.

## Decisions

### 1. New registers OpenTelemetry's instrumentation (→ docs/telemetry.md)

When `New` builds a provider, it gives the `ManualReader` the producer and calls `Start` with the provider. The bridge
already carries whatever that reader collects, so the histograms go out in the same export, under the same resource, and
nothing about start or stop changes. An error from `Start` is returned, wrapped, and fails building the app.

New dependency: `go.opentelemetry.io/contrib/instrumentation/runtime`. It beats hand-rolled code because the names,
units and attributes are OpenTelemetry's conventions, which it follows as they change. It brings in one module the repo
doesn't already build, `go.opentelemetry.io/otel/metric/x`, so it isn't heavy enough for a subpackage.

- **Rejected: a subpackage the app lists**, such as `telemetry/metric/runtimemetric`. `New` would need an exported way to
  accept producers, only for this, and every service would need one more line, which is the per-app wiring the injection
  rule removed for servers and clients.
- **Rejected: a Config field or a flag.** The constitution's rule for instrumentation is that listing `telemetry` is the
  request, and no flag turns it on.
- **Rejected: `Start` without the producer.** It would drop `go.schedule.duration`, the one default metric that shows
  requests waiting for a CPU.

### 2. The module builds the provider itself (→ docs/telemetry.md)

`metric.Module` gains `fx.Invoke(func(otelmetric.MeterProvider) {})`, as `telemetry.Module`, `broadcast.Module` and
`lock.Module` do for what they provide. Building lazily was right while a provider nobody took had nothing to export. It
now does, and without the invoke a worker with no instrumented module would export nothing, silently. The trial confirmed
both: no export without the invoke, all the metrics with it.

The provider being built in every app that lists the module costs three things:

- **Bad settings fail more apps.** One that takes no provider now fails startup on a bad metric variable or an unreadable
  TLS file it used to ignore. That includes an `OTEL_METRICS_EXPORTER` other than `otlp` with no endpoint set, since
  `Config.Enabled` checks the exporter first. Saif confirmed that order in review: whoever asks for `console` sets no
  OTLP endpoint, and should hear at once that it isn't supported. The README and one spec sentence said it needed export
  to be on, so this change corrects both. With no such setting and export off, the invoke builds a no-op provider.
- **Short commands export too.** A program whose commands share one set of modules exports on stop from each of them,
  recording or not. A collector that never answers holds the exit until the exporter's timeout, 10 seconds by default,
  or the app's stop timeout. The resource has a random `service.instance.id` per process, so every run adds its own
  series. `OTEL_METRICS_EXPORTER=none` on such a command turns it off, and the README says so.
- **A supplied provider's constructor always runs.** One given to `AsMeterProvider` used to run only when something took
  the provider. Its errors and lifecycle hooks now always count.

- **Rejected: a README line telling workers to take the provider.** The failure is silent, so nobody would know to look.

### 3. Garbage collection detail stays behind OpenTelemetry's variable

`go.memory.gc.cycles`, `go.cpu.time` and `go.memory.gc.pause.duration` are exported when
`OTEL_GO_X_RUNTIME_METRICS_OPTIN` names them. The instrumentation reads the variable, so the module passes nothing on,
following "Config over the environment, and the environment passes no option". The README names the variable and says
when to use it, since pinning a latency spike on garbage collection needs these three.

- **Rejected: turning them on for everyone.** OpenTelemetry marks them opt-in, and the instrumentation offers no option
  for it, so the module would have to set an environment variable for the whole process.

### 4. A supplied provider gets nothing

`New` returns a supplied provider before any of this. It promises to return it unchanged, can't add a producer to a reader
it didn't build, and the usual supplied provider is a vendor's, which often reports the runtime itself.

An app that wants the metrics on its own provider adds both halves itself, and the README shows how:
`sdkmetric.WithProducer(runtime.NewProducer())` on the reader it builds, and
`runtime.Start(runtime.WithMeterProvider(mp))`. Where the app can't configure the reader, `Start` alone gives everything
but `go.schedule.duration` and the pause histogram.

### 5. The instrumentation's 15-second refresh stays

Values are read at most every 15 seconds, so with `OTEL_METRIC_EXPORT_INTERVAL` at 15000 or less some exports repeat the
last ones (at exactly 15000, whenever a tick comes slightly early), and the export on stop repeats them when the previous
one was under 15 seconds before. The first collection always reads, so a short command still reports its own values.

- **Rejected: lowering it.** The default export interval is 60 seconds, and an operator who shortens it that far gets
  repeated values, not wrong ones.

### 6. Testing

One test per scenario in the spec, against the collectors the existing tests use. Beyond those:

- The HTTP collector's `counters` helper reads sums only, so it learns to record histogram names too.
- The memory limit tests set the limit with `debug.SetMemoryLimit` and restore it. It's process-wide, so they don't run
  in parallel, as the module's `t.Setenv` tests already don't.
- Both `setup` helpers empty `OTEL_GO_X_RUNTIME_METRICS_OPTIN` and `OTEL_METRIC_EXPORT_MAX_BATCH_SIZE` with the other
  variables, so a developer's own setting can't reach a test. The second would split one export into several requests,
  and some tests count them.
- `TestBuildFailure` stops taking the meter provider, so it proves the module's own invoke builds the exporter.
- `TestExportsOverGRPC` asserts that its counter is among the metrics received, not that it's the only one.
- No test asserts a runtime metric's value except the limit's. The values are Go's, and vary.

## Risks / Trade-offs

- [`go.schedule.duration` has 162 buckets, which some backends bill as a series each] → The README says so. An operator
  can drop it by name in the collector.
- [Its temporality is always cumulative, even when the operator asks for delta, because a producer bypasses the reader's
  choice] → The README says so. The same goes for the pause histogram.
- [The histograms' sums are underestimates, since Go reports buckets and not values] → The README recommends percentiles
  over averages for them.
- [`OTEL_GO_X_` marks the opt-in variable as experimental, so a contrib release can rename it] → The opt-in test fails on
  the dependency update that does it.
- [Two apps in one process each report the whole process] → Accepted: the runtime is shared, and each app has its own
  resource. It happens in tests, not in services.
- [An app already registers the instrumentation on the injected provider] → Its values double, since the SDK adds up what
  the two callbacks observe, and nothing reports it. Checked: GOMAXPROCS 12 reads 24. The module can't detect it, so the
  proposal, the README and the migration plan tell such an app to remove its call.
- [OpenTelemetry 1.48 lets an endpoint variable's scheme beat `OTEL_EXPORTER_OTLP_INSECURE`, which used to override it
  both ways] → Checked by running the HTTP trace exporter on both versions:
  - `true` beside `https://` sent plaintext and now uses TLS. A plaintext collector then gets nothing, with only the
    export warnings to show for it.
  - `false` beside `http://` used TLS and now sends plaintext, headers such as `authorization` included, and no warning
    says so. With `OTEL_EXPORTER_OTLP_CERTIFICATE` set too, the HTTP exporters fail to build instead.

  The proposal names it as breaking, and the README's migration paragraph says what to change. Since the module accepts
  only endpoints with a scheme, the variable no longer does anything, and the README's Config table stops listing it.
- [OpenTelemetry 1.48 changes more than this needs] → The module's tests pass on it, and its resource attributes carry no
  schema URL that could conflict with the SDK's newer one. The SDK also starts reading
  `OTEL_METRIC_EXPORT_MAX_BATCH_SIZE`, which the README adds to the variables it lists.

## Migration Plan

One pull request, on a branch from `origin/main`: `telemetry` 0.9.0. No sibling requires `telemetry`, so nothing waits
for its release, and the scaffold fetches the latest version. Apps get the metrics on upgrading; one that must not stays
on 0.8.0 or drops `go.*` in its collector. Before upgrading, an app that calls the instrumentation's `Start` itself
removes the call. A deployment that sets `OTEL_EXPORTER_OTLP_INSECURE` against its endpoint variable's scheme changes
the scheme: `true` beside `https://` becomes `http://`, and `false` beside `http://` becomes `https://`. The README's
migration paragraph and the pull request's description, which becomes the release's commit message, name both steps. At
archive, decisions 1 and 2 go into `docs/telemetry.md`.
