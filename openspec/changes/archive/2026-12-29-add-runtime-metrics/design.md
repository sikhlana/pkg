# Design

## Context

See proposal.md for why. Facts that shape the approach, checked against `origin/main` at 0af9ab0 and
`contrib/instrumentation/runtime` v0.73.0:

- **The instrumentation comes in two halves.** `Start` registers observable instruments on a meter provider.
  `NewProducer` returns an `sdkmetric.Producer` for the histograms Go has already bucketed (`go.schedule.duration`, and
  the opt-in `go.memory.gc.pause.duration`), and a producer can only be given to a reader when the reader is built.
- **`metric.New` builds that reader.** The app's provider has a `ManualReader`, which the periodic export reads through
  a bridge from start to stop (docs/telemetry.md, "Metrics export through a bridge started on start").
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

- **Rejected: a subpackage the app lists**, such as `telemetry/metric/runtimemetric`. `New` would need an exported way
  to accept producers, only for this, and every service would need one more line, which is the per-app wiring the
  injection rule removed for servers and clients.
- **Rejected: a Config field or a flag.** The constitution's rule for instrumentation is that listing `telemetry` is the
  request, and no flag turns it on.
- **Rejected: `Start` without the producer.** It would drop `go.schedule.duration`, the one default metric that shows
  requests waiting for a CPU.

### 2. The module builds the provider itself (→ docs/telemetry.md)

`metric.Module` gains `fx.Invoke(func(otelmetric.MeterProvider) {})`, as `telemetry.Module`, `broadcast.Module` and
`lock.Module` do for what they provide. Building lazily was right while a provider nobody took had nothing to export. It
now does, and without the invoke a worker with no instrumented module would export nothing, silently. The trial
confirmed both: no export without the invoke, all the metrics with it.

The provider being built in every app that lists the module costs three things:

- **Bad settings fail more apps.** One that takes no provider now fails startup on a bad metric variable or an
  unreadable TLS file it used to ignore. That includes an `OTEL_METRICS_EXPORTER` other than `otlp` with no endpoint
  set, since `Config.Enabled` checks the exporter first. Saif confirmed that order in review: whoever asks for `console`
  sets no OTLP endpoint, and should hear at once that it isn't supported. The README and one spec sentence said it
  needed export to be on, so this change corrects both. With no such setting and export off, the invoke builds a no-op
  provider.
- **Short commands export too.** A program whose commands share one set of modules exports on stop from each of them,
  recording or not. A collector that never answers holds the exit for the exporter's timeout, 10 seconds by default, or
  three quarters of the stop timeout, whichever is shorter (Decision 7). The resource has a random `service.instance.id`
  per process, so every run adds its own series. `OTEL_METRICS_EXPORTER=none` on such a command turns it off, and the
  README says so.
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

`New` returns a supplied provider before any of this. It promises to return it unchanged, can't add a producer to a
reader it didn't build, and the usual supplied provider is a vendor's, which often reports the runtime itself.

An app that wants the metrics on its own provider adds both halves itself, and the README shows how:
`sdkmetric.WithProducer(runtime.NewProducer())` on the reader it builds, and
`runtime.Start(runtime.WithMeterProvider(mp))`. Where the app can't configure the reader, `Start` alone gives everything
but `go.schedule.duration` and the pause histogram.

### 5. The instrumentation's 15-second refresh stays

Values are read at most every 15 seconds, so with `OTEL_METRIC_EXPORT_INTERVAL` at 15000 or less some exports repeat the
last ones (at exactly 15000, whenever a tick comes slightly early), and the export on stop repeats them when the
previous one was under 15 seconds before. The first collection always reads, so a short command still reports its own
values.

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

### 7. Each flush on stop takes at most three quarters of the time left (→ docs/telemetry.md)

Added after the implementation review, on Saif's decision. fx gives every stop hook the same deadline, 15 seconds after
stopping begins by default. A hook still running at the deadline makes stopping fail with `context deadline exceeded`,
and the hooks after it never run. A dead collector holds an exporter for 10 seconds per attempt by default, so two
attempts are enough:

- a span export already in flight, then the last batch, on any app whose collector goes down while it's working;
- more than 512 spans waiting, which are exported in batches;
- spans, then metrics, which every app now has to export.

On 0.8.0 this took gRPC. OpenTelemetry 1.48 also retries a refused connection over HTTP for traces, the default, so it
would reach most apps.

`telemetry.FlushContext(ctx)` returns a context that ends after three quarters of the time left until `ctx`'s deadline,
or `ctx`'s own end when it has none. `trace.New` and `metric.New` shut their providers down under it. It's in the core,
exported, because both signals need it, as they do the protocol check, and because an app's own provider needs the same
limit in its stop hook.

Each flush leaves a quarter for whatever comes after it, in either order and however many spans wait. A signal whose
collector works leaves nearly all of its share, so the next one gets about 11 seconds of the default 15: more than its
exporter's own timeout, and enough for the first retry, 2.5 to 7.5 seconds in. Measured at the default timeouts, 0.8.0
on its own OpenTelemetry 1.47:

| | 0.8.0 | 1.48 without a limit on spans | This |
|---|---|---|---|
| 120 spans over 7 s, HTTP, nothing listening | 0.0 s, no error | 15.0 s, deadline error | 11.3 s, no error |
| 1,100 spans at once, gRPC, nothing listening | 15.0 s, deadline error | 15.0 s, deadline error | 13.8 s, no error |
| Traces' collector dead, metrics' working | metrics delivered | metrics lost, deadline error | metrics delivered |
| One 503, then a working collector | 12 of 12 delivered | 12 of 12 delivered | 12 of 12 delivered |

This is the third version. The first gave metrics a quarter and left spans alone; it lost final metrics that 0.8.0
delivered on a retry, 7 runs in 12. The second flushed spans first, through a `MeterProvider` field on `trace.Params`,
and gave metrics three quarters of the rest; it left the first two cases above failing, and made a dependency cycle for
an app whose own meter provider takes the tracer provider.

- **Rejected: a fixed limit.** It wouldn't follow the operator's stop timeout, in either direction.
- **Rejected: running both flushes at once.** The two signals are separate packages with separate hooks, and would need
  a shared one in the core.
- **Rejected: holding the OTLP exporters at 1.47.** It avoids the HTTP retries only until the next update, and leaves
  gRPC failing.

Testing: `FlushContext` is tested on its own, with and without a deadline. For each signal, a collector or exporter that
never answers must not make stopping fail. End to end, an app with both gRPC exporters, more than one batch of spans and
nothing listening stops without an error, and an app whose traces' collector is dead still delivers its final metrics. A
collector that takes a third of the stop timeout to answer still receives them.

## Risks / Trade-offs

- [`go.schedule.duration` has 162 buckets, which some backends bill as a series each] → The README says so. An operator
  can drop it by name in the collector.
- [Its temporality is always cumulative, even when the operator asks for delta, because a producer bypasses the reader's
  choice] → The README says so. The same goes for the pause histogram.
- [The histograms' sums are underestimates, since Go reports buckets and not values] → The README recommends percentiles
  over averages for them.
- [`OTEL_GO_X_` marks the opt-in variable as experimental, so a contrib release can rename it] → The opt-in test fails
  on the dependency update that does it.
- [Two apps in one process each report the whole process] → Accepted: the runtime is shared, and each app has its own
  resource. It happens in tests, not in services.
- [A flush that needs more than three quarters of the time left is cut off, and what it held is lost] → 11.25 seconds by
  default for the first signal to stop. It's logged at Warn, and a longer stop timeout gives it more.
- [With both collectors dead, the hooks after both flushes get a sixteenth of the stop timeout, about a second by
  default] → They got nothing before, since fx skips them past the deadline.
- [OpenTelemetry 1.48's HTTP trace exporter retries a refused connection, so with the collector down an app that exports
  traces over HTTP takes up to three quarters of the stop timeout to stop, where it took none] → Measured: 0 seconds on
  1.47; on 1.48, 10 with one span waiting and 11.3 for a busy app. It ends without an error. The README tells commands
  that must exit quickly to lower `OTEL_EXPORTER_OTLP_TIMEOUT`.
- [An app already registers the instrumentation on the injected provider, or on the global one that
  `telemetry.InstallGlobals` sets to it] → Its values double, since the SDK adds up what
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
- [OpenTelemetry 1.48 limits an HTTP export and all its retries to `OTEL_EXPORTER_OTLP_TIMEOUT`, 10 seconds by default,
  where 1.47 limited each attempt and retried until the SDK's 30 seconds] → A running app loses spans and metrics in an
  outage it used to ride out. Measured with 13 seconds of 503s: the span arrived in 8 runs of 8 on 0.8.0, and in none
  here. gRPC had the limit already. The README says to raise the variable where outages last longer, and that lowering
  it for quick exits shortens retries too.
- [OpenTelemetry 1.48 removed `OTEL_GO_X_CARDINALITY_LIMIT`, so a deployment that raised it is back to 2,000 series per
  metric, with the rest folded into one] → Measured with 3,000 series and a limit of 5,000: all exported on 0.8.0, 2,000
  here, with nothing logged. The README says so. Offering a setting of the module's own is left until someone needs it;
  a supplied provider can use `sdkmetric.WithCardinalityLimit`.
- [What a flush is still sending when its limit passes goes on in the background until its own timeout] → As on 0.8.0,
  and the process normally exits then. Not acted on.
- [OpenTelemetry 1.48 changes more than this needs] → Its whole changelog was read against this module; what matters
  here is in this list. The module's tests pass on it, and its resource attributes carry no schema URL that could
  conflict with the SDK's newer one. The SDK also starts reading `OTEL_METRIC_EXPORT_MAX_BATCH_SIZE`, which the README
  adds to the variables it lists.

## Migration Plan

One pull request, on a branch from `origin/main`: `telemetry` 0.9.0. No sibling requires `telemetry`, so nothing waits
for its release, and the scaffold fetches the latest version. Apps get the metrics on upgrading; one that must not stays
on 0.8.0 or drops `go.*` in its collector. Before upgrading, an app that calls the instrumentation's `Start` itself
removes the call, whether it passes the injected provider or none under `telemetry.InstallGlobals`. An app that lists
`metric.Module` and takes no provider checks its metric settings, which nothing read before: an unsupported
`OTEL_METRICS_EXPORTER`, a malformed endpoint variable, `http/json` as the protocol or an unreadable TLS file now fails
its startup. `OTEL_EXPORTER_OTLP_METRICS_PROTOCOL=http/protobuf` answers the third, and `OTEL_METRICS_EXPORTER=none` all
of them. A deployment that sets `OTEL_EXPORTER_OTLP_INSECURE` against its endpoint variable's scheme changes the scheme:
`true` beside `https://` becomes `http://`, and `false` beside `http://` becomes `https://`. A deployment that needs
HTTP exports retried for longer than 10 seconds raises `OTEL_EXPORTER_OTLP_TIMEOUT`, and one that sets
`OTEL_GO_X_CARDINALITY_LIMIT` supplies its own provider. The README's migration paragraph and the pull request's
description, which becomes the release's commit message, name every step. At archive, decisions 1, 2 and 7 go into
`docs/telemetry.md`.

## Review fixes

Round 1 (2026-12-29):

1. The final metric export could use up the stop timeout, so stopping failed with a dead collector and both gRPC
   exporters. `finalExportContext` in `metric.go` limited it to a quarter of the time left, which round 2 replaces.
   Tests: `TestFinalExportDeadline` (a quarter with a stop deadline, the SDK's 30 seconds without one),
   `TestDeadCollectorWhileTracesExportToo` in `metric/otlpgrpc`, and `TestCollectorHangsOnStop`, which requires no error
   and a warning for the export cut off. All three failed without the limit. The gRPC test's `setup` also empties the
   trace and timeout variables it now depends on.
2. The README's migration steps named `Start` only on the injected provider. They cover a call with no provider under
   `telemetry.InstallGlobals` too.
3. The README's supplied-provider example left out the resource, so its metrics had no service name. It takes
   `telemetry.Module`'s and, run in an app named `notary`, exports `service.name` `notary`.
4. The migration steps didn't say that an app taking no meter provider now has its metric settings checked. They list
   what fails and the remedies.
5. The migration steps and "Starting and stopping" say that stopping with the collector down waits for the HTTP trace
   exporter, and to lower `OTEL_EXPORTER_OTLP_TIMEOUT` where that's too long.

Found while fixing 5: the span flush takes the exporter's timeout once per batch of 512 spans, not once. With nothing
listening, a 15-second stop timeout and the default exporter timeout, an app that exports only traces over gRPC and has
1,100 spans waiting stopped with the deadline error. It was documented in the README and left alone, until round 3
limited the span flush.

Round 2 (2026-12-29):

1. A quarter of the time left lost final metrics that 0.8.0 delivered, since it ends before the exporters' first retry.
   Decision 7 was rewritten: `trace.Params.MeterProvider` makes spans flush first, and the final export gets three
   quarters of what's then left. Tests: `TestSlowCollectorOnStop` fails with the quarter.
   `TestDeadCollectorWhileTracesExportToo`, which now asks for the tracer provider first, fails without the field and
   without the limit. `TestFinalExportDeadline` expects three quarters.
2. The README's supplied-provider example returned the shutdown's error, so a dead collector failed the app's stop. It
   logs the error at Warn instead. Run with nothing listening, it stops without an error and logs one.
3. The new field makes a cycle for a supplied meter provider or metric exporter whose constructor takes the tracer
   provider. "Your own provider" and the migration steps say so. Checked with both: fx reports the cycle when it builds
   the app.

Round 3 (2026-12-29):

1. The span flush had no limit of its own, so with OpenTelemetry 1.48's HTTP retries an ordinary app failed to stop
   while its collector was down. Decision 7 was rewritten: `telemetry.FlushContext`, in `flush.go`, gives each signal's
   flush three quarters of the time left, and replaces `finalExportContext`. Tests: `TestFlushContext`,
   `TestCollectorHangsOnStop` in `telemetry/trace`, and `TestDeadCollectorWhileTracesExportToo`, which now has 20 spans
   that each need an export. The last two fail without the limit in `trace.New`.
2. `trace.Params.MeterProvider` made the final metric export wait for that unlimited flush, so a dead traces' collector
   cost an app its final metrics. The field is gone, and with it the stop order and the dependency cycle, from the code,
   the tests and the README. `TestOnlyTheTracesCollectorIsDead` fails without the limit in `trace.New`. Round 2's third
   finding no longer applies.
3. The README's supplied-provider example shut down under the whole stop deadline. Confirmed: with its gRPC exporter
   beside the module's gRPC tracer provider and nothing listening, stopping took 15.0 seconds and failed, whichever
   provider was built first. It uses `telemetry.FlushContext` now, and stops in 13.8 seconds without an error.

The tests in which metrics must arrive, `TestSlowCollectorOnStop` and `TestOnlyTheTracesCollectorIsDead`, run
OpenTelemetry's HTTP exporters against an in-memory collector on `testing/synctest`'s fake clock, at the default stop
timeout. On the wall clock they failed on an overloaded machine, whatever their margins. The metric
`TestCollectorHangsOnStop` no longer checks that the listener had accepted a connection, for the same reason: the
warning it requires shows the export was cut off. The tests still on the wall clock leave half a second before the
deadline, except that one, whose one second comes from the spec and leaves a quarter.

Round 4 (2026-12-29), documentation only:

1. The migration steps didn't say that OpenTelemetry 1.48 limits an HTTP export and all its retries to
   `OTEL_EXPORTER_OTLP_TIMEOUT`. They do now, with what to raise and how far. Both places that suggest lowering the
   variable for quick exits say it shortens retries during an outage too. Checked with 13 seconds of 503s: at 30000 the
   span arrived in 6 runs of 6, at the default in none.
2. The migration steps didn't say that `OTEL_GO_X_CARDINALITY_LIMIT` is no longer read. They do now, and point to a
   supplied provider with `sdkmetric.WithCardinalityLimit`. Checked with 3,000 series and a limit of 5,000: all come
   out, against 2,000 without it.

## Outcome

Built in one pull request: `telemetry` 0.9.0. Decisions 1 to 6 were built as designed. Decision 7 came out of the
implementation review and is on its third version, for the reasons it gives. The review took five rounds and the last
found nothing.

The reasons marked for `docs/telemetry.md` are in its sections on the Go runtime's metrics and on a down collector.

Open follow-ups, none needed by this change:

- The module has no setting for the limit of 2,000 series per metric, now that OpenTelemetry's variable is gone.
- `telemetry/trace/otlpgrpc`'s test `setup` doesn't empty the `OTEL_BSP_*` variables, so
  `OTEL_BSP_EXPORT_TIMEOUT=1` in a developer's shell fails its tests.
- Nothing sets GOMEMLIMIT from the container's limit, which `go.memory.limit` now makes visible.
