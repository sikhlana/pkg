# Design

## Context

`telemetry` is one module: the core package (Config, resource, propagator, `ErrorSink`, `InstallGlobals`, log middleware) and the `telemetry/trace` signal with its `telemetry/trace/otlpgrpc` exporter. The core was built for more signals: `Config.Enabled(signal)` takes the signal's name, every signal's constructor depends on `ErrorSink`, and `.golangci.yml` already bans OpenTelemetry's global meter getters and setters. See proposal.md for why metrics come now.

The SDK constrains the shape:

1. A metric reader can only be attached when `sdkmetric.NewMeterProvider` builds the provider. Trace attaches its span processor later, on start; metrics can't.
2. `sdkmetric.NewPeriodicReader` starts its collection goroutine as soon as it's constructed.
3. `sdkmetric.Reader` has unexported methods, so the module can't write its own reader. `sdkmetric.Producer` is exported, and `sdkmetric.WithProducer` feeds one into a reader.
4. A reader's temporality and aggregation are read as instruments are created, which can happen in constructors before start. They come from the exporter, which reads `OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE` itself.

## Goals / Non-Goals

**Goals:**

- Keep the trace signal's guarantees for metrics: silent unless configured, nothing in the background before start, a down collector never fails the app, a flush on stop, and a supplied provider used unchanged.
- One copy of the OTLP plumbing both signals use.
- No hand-written collection loop or environment parsing: the SDK owns both, as it does for trace.

**Non-Goals:**

- Any metric Config: interval, timeout, views, cardinality limits, exemplars and temporality are left to the SDK, its defaults and its `OTEL_*` variables. This matches trace, whose batching settings have no Config fields. Promoting one to Config later is cheap.
- Go runtime metrics, a Prometheus endpoint, and meter providers for the HTTP modules (see proposal.md).

## Decisions

### 1. `telemetry/metric` mirrors `telemetry/trace`

`Module` provides `New(Params) (metric.MeterProvider, error)`, the same as trace. `Params` has `Lifecycle`, `Logger`, `Resource`, `ErrorSink`, an optional `Telemetry`, an optional `Exporter` named `telemetry/metric:exporter::wired`, and an optional `Supplied` provider named `telemetry/metric:provider::supplied`. There is no `Config` field (see Non-Goals). Developer wiring gets the usual pairs: `AsMeterProvider`/`WithMeterProvider` and `AsExporter`/`WithExporter`. `Exporter` pairs an `ExporterProvider` with the protocols it speaks, and `NewHTTPExporter` is the default. `telemetry/metric/otlpgrpc` has `New` and `ProvideExporter`, as trace's does. The package defines no sentinel of its own: its failures are the core's (`ErrUnsupportedExporter`, `ErrInvalidEndpointVariable`, `ErrUnsupportedProtocol`) and wrapped exporter-build errors.

New returns, in order:

1. the supplied provider, after warning about unused settings (Decision 5);
2. `metric/noop`'s provider when `Enabled("METRICS")` reports false;
3. otherwise an SDK provider (Decision 2).

Alternative: one generic signal type shared by trace and metric. Rejected: the two SDKs share no exporter or provider interface, so the generic layer would be type parameters around two different shapes with nothing in common.

### 2. A ManualReader in New, and a PeriodicReader fed through a Producer bridge on start

In explore, Saif chose to keep the before-start guarantee by running the export only from start to stop. The review found a way to do that without writing the loop, and Saif accepted it.

New:

1. builds the exporter through the `ExporterProvider`;
2. builds `sdkmetric.NewManualReader`, with the exporter's `Temporality` and `Aggregation` as its selectors;
3. builds the app's provider with the resource and that reader, and returns it.

Neither the OTLP exporters nor the ManualReader starts a goroutine or opens a connection: the exporters connect lazily. The ManualReader aggregates from registration, so measurements recorded before start go out with the first export.

OnStart builds a second, internal provider: `sdkmetric.NewMeterProvider(WithResource(res), WithReader(NewPeriodicReader(exporter, WithProducer(bridge))))`. The bridge is an unexported `sdkmetric.Producer` whose `Produce` collects from the ManualReader and returns its scope metrics. Nothing creates instruments on the internal provider, so its PeriodicReader exports only what the bridge produces, carrying the internal provider's resource, which is the same `*resource.Resource`.

The internal provider is needed because a PeriodicReader that no provider registered refuses to collect (`ErrReaderNotRegistered`).

The SDK then owns:

- the interval and timeout, read from `OTEL_METRIC_EXPORT_INTERVAL` and `OTEL_METRIC_EXPORT_TIMEOUT` when the PeriodicReader is built in OnStart, after the error sink is installed, so a malformed value reaches the app's logger;
- skipping a tick while an export is still running;
- reporting a failed export through `otel.Handle`, which the error sink logs at Warn;
- the final collect and export on shutdown, bounded by the context it's given.

OnStop:

1. shuts the internal provider down with the hook's context, which flushes once more and shuts the exporter down;
2. then shuts the app's provider down;
3. logs a failure from either at Warn rather than returning it.

The export is background flushing inside the SDK, like trace's `BatchSpanProcessor`, not a serving loop, so it needs no `ProvideRunner` under the constitution's run-loop rule.

Alternatives:

- **A hand-written collect-and-export loop.** It was the plan before review. It repeated `PeriodicReader` in about 50 lines, needed its own parser for the interval variables, against `docs/telemetry.md`'s rule that the module doesn't parse the SDK's variables, and its OnStop wait could outlast fx's stop timeout. Rejected for the bridge.
- **The SDK's `PeriodicReader`, attached in New.** Its goroutine runs, and exports, from build time, and an app that fails before start never runs OnStop, so the goroutine leaks. Rejected for breaking the before-start guarantee.
- **A deferred exporter that drops until start.** It would report a temporality before the real exporter exists, so instruments created in constructors could get the wrong one. Rejected.
- **A provider that delegates to one built on start.** That means wrapping every instrument type, as OpenTelemetry's internal global delegate does. Rejected as too much code for the gain.

The cost: the exporter is built in New, so TLS files it can't read fail building the app rather than starting it (the spec's build-failure requirement says so). An app that fails before start leaves a built, idle exporter behind, with no connection. The HTTP exporter holds no goroutine. The gRPC exporter's client does: `grpc.NewClient` starts three idle `grpcsync.CallbackSerializer` goroutines when `otlpmetricgrpc.New` builds it. They end on stop, and remain if the app fails before start. Saif accepted this in implementation and narrowed the spec: before start the module exports nothing, opens no connection and starts no goroutine of its own. Building the gRPC exporter on start instead would need its temporality before it exists, the problem the deferred-exporter alternative ran into. Trace's guarantee keeps its wording but now names spans, so the two signals' requirements don't conflict.

The metric HTTP exporter speaks only `http/protobuf`: OpenTelemetry's `otlpmetrichttp` sends only protobuf, unlike the trace HTTP exporter. With metrics enabled, an `http/json` protocol fails startup with `ErrUnsupportedProtocol`, since failing beats ignoring the setting. An operator who wants JSON for traces sets `OTEL_EXPORTER_OTLP_METRICS_PROTOCOL=http/protobuf` beside it.

### 3. Shared OTLP plumbing moves to the core

These move from `telemetry/trace` to `telemetry`:

1. `ProtocolHTTPProtobuf`, `ProtocolHTTPJSON` and `ProtocolGRPC`;
2. `CheckProtocol(signal string, protocols []string) error` with `ErrUnsupportedProtocol`, which reads `OTEL_EXPORTER_OTLP_<signal>_PROTOCOL`, then `OTEL_EXPORTER_OTLP_PROTOCOL`;
3. `Config.EndpointURL(path string) (string, error)`, which joins a signal's path (`v1/traces`, `v1/metrics`) onto `Endpoint`.

`telemetry/trace` keeps `const ProtocolGRPC = telemetry.ProtocolGRPC` (and the other two) and `var ErrUnsupportedProtocol = telemetry.ErrUnsupportedProtocol`, so its API and `errors.Is` matches don't change. gorelease sees only additions to the core. Two godocs that name only traces become signal-neutral: `Config.Endpoint`'s "appends /v1/traces" and the moved `ErrUnsupportedProtocol`'s variable names.

What stays per signal: the exporter types (each SDK has its own exporter interface), each signal's HTTP and gRPC exporter options (the option types differ by package), and the unused-settings warning (each signal has its own variables).

Alternative: leave the copies in place. Rejected by Saif: the constitution's one-copy rule.

### 4. `InstallGlobals` also sets the meter provider

`globalsParams` gains an optional `metric.MeterProvider`, and `InstallGlobals` sets the global when one is present, as it already does for the tracer provider.

### 5. The unused-settings warning counts only the signal's own settings

The config's `Endpoint` and `OTEL_EXPORTER_OTLP_ENDPOINT` feed both signals. An app that supplies one signal's provider and exports the other signal through the shared endpoint uses that endpoint, so warning about it is wrong. Each signal now warns only about settings no other signal reads:

- trace: `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` and the sampler (config or `OTEL_TRACES_SAMPLER`);
- metric: `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`, `OTEL_METRIC_EXPORT_INTERVAL` and `OTEL_METRIC_EXPORT_TIMEOUT`.

This changes trace's behaviour (the shared config endpoint no longer warns) and its spec requirement. Saif accepted it in review.

Alternative: count the shared endpoint only when the other signal isn't enabled. Rejected: a signal can't tell whether the other signal's package is in the app.

### Dependencies

`go.opentelemetry.io/otel/metric` (already indirect), `.../sdk/metric`, `.../exporters/otlp/otlpmetric/otlpmetrichttp` and `.../otlpmetricgrpc`, at the same release as the trace packages already required. These are OpenTelemetry's own SDK and exporters; nothing hand-rolled could replace them. gRPC stays behind `telemetry/metric/otlpgrpc`, so only apps that import it build gRPC, as with trace.

## Risks / Trade-offs

- [The gRPC exporter starts goroutines when built] → Found in implementation; accepted by Saif. `grpc.NewClient` connects lazily but starts three idle goroutines. The spec allows them (Decision 2's cost), and the gRPC "later constructor fails" test asserts only that no connection is attempted.
- [The bridge's collection and the PeriodicReader's timing interact oddly] → The bridge does one `Collect` per `Produce`, and nothing else collects from the ManualReader, so delta temporality resets once per export as it would with the reader attached directly. Tests run delta and cumulative through the collector.
- [A slow final flush delays stopping] → The SDK bounds it by the hook's context; the "collector that hangs on stop" scenario covers it.
- [The returned provider's ForceFlush exports nothing] → Found in review. The app's provider holds only the ManualReader, so its `ForceFlush` returns nil without reaching the PeriodicReader on the internal provider. Accepted and documented rather than changed: apps stop through fx, which exports once more. New's godoc and the README say metrics go out only on the export interval and on stop.
- [A hung collector makes fx report the stop deadline] → The exporter retries until the hook's context ends, and fx's `Stop` returns `context deadline exceeded` whenever a hook is still running at its deadline, even though the hook returns nil. The "collector that hangs on stop" scenario says so: stopping returns within the timeout, any error is only fx's deadline exceeded, and the module itself returns none. Trace stops the same way.
- [The SDK reports a malformed interval at Error, not Warn] → That's the SDK's internal logger level, which the error sink maps to Error. The spec says so.

## Migration Plan

This is release tier 1 of the data-clients plan. It's one pull request touching only the `telemetry` module, and merging it releases the new `telemetry` version. The redis, postgres and mysql client changes then require that version. Consumers of the trace signal see one behaviour change: supplying a tracer provider beside a config endpoint no longer logs a warning. Rolling back means reverting the pull request: no consumer depends on the new packages yet.

## Rollup at archive

Into `docs/telemetry.md`:

- a new section on why the metric signal builds its exporter in New and exports through a Producer bridge on start (Decision 2);
- a new paragraph saying that shared OTLP plumbing lives in the core while signal-typed pieces stay in each signal (Decision 3);
- an amendment to "A down collector never fails the app", whose "The exporter is built on start" now holds for spans only: metrics build theirs with the provider, and TLS failures surface when the app is built;
- an amendment to the provider-seam paragraph: the unused-settings warning now counts only per-signal settings (Decision 5);
- the "only variables the module reads" sentence, extended with the variables read only to check whether a warning is due.

## Review fixes

Round 1 of the implementation review (2026-12-06):

1. `ForceFlush` on the returned provider exports nothing (see Risks). Documented in New's godoc and the telemetry/metric README section; behaviour unchanged.
2. New's godoc had a 202-character line with the gRPC note spliced into a sentence. The note is its own sentence now, wrapped at 120 columns.
3. The `Module` and `InstallGlobals` godocs in the core and trace's `New` godoc, edited in this change, ran past 120 columns. Rewrapped at 120.

## Outcome

What happened against this design, recorded at archive (2026-12-06):

- Deviations, each decided by Saif during implementation:
  - The gRPC exporter's `grpc.NewClient` starts three idle goroutines at build, with no connection (Risk 1 came true). The before-start requirement was narrowed to allow them, rather than building the exporter twice.
  - `otlpmetrichttp` sends only protobuf, so the metric HTTP exporter declares only `http/protobuf`, and `http/json` with metrics on fails startup.
  - fx's `Stop` always reports a deadline exceeded while a hook still runs at the deadline, so the hung-collector scenario now allows that error and nothing else.
- Review fixes: see Review fixes above (proposal review: 15 findings; implementation review: 3).
- Durable rationale rolled into `docs/telemetry.md`.
- Follow-ups left open:
  - `auto-instrument-http`: httpserver and httpclient take the providers by injection, and httprouter adds the route to otelhttp's labeler.
  - Go runtime metrics.
  - A Prometheus scrape endpoint, parked.
