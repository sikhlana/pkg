# telemetry

Sets OpenTelemetry up for an fx app: who the app is, how trace context propagates and where spans and metrics are exported, configured by an operator for a service or by a developer for a CLI tool, and samples spans as `OTEL_TRACES_SAMPLER` says. Nothing is exported until something configures an endpoint, and OpenTelemetry's own errors go to the app's logger.

## Configuration

Each setting comes from the Config when it's set there, and otherwise from the OpenTelemetry environment variables listed for it; the sampler, below, comes only from the environment. A set field reaches the exporter as an explicit option, which beats the variables; an empty one reaches it as no option, and the SDK reads the variables itself, so their own syntax and precedence apply: a per-signal variable such as `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` beats its generic form, and a per-signal endpoint is used as-is, without `/v1/traces` appended.

Export is on when the Config or the environment sets an endpoint, `OTEL_SDK_DISABLED` isn't `true` (any case) and `OTEL_TRACES_EXPORTER` isn't `none` (any case). Without one, nothing is exported and nothing connects; the module doesn't fall back to OTLP's localhost default. `OTEL_TRACES_EXPORTER` is read as a comma-separated list: when the module builds the provider and `OTEL_SDK_DISABLED` isn't `true`, any entry other than `otlp`, or `none` on its own, fails startup with `ErrUnsupportedExporter`, whether or not an endpoint is set. The endpoint variable the exporter would read (the `TRACES_` one when it's set, otherwise the generic one, and neither when the Config sets an endpoint) fails startup with `ErrInvalidEndpointVariable` when it isn't an http or https URL with a host, since the SDK would otherwise drop it for localhost. Whitespace around it is dropped, such as the newline a file ends in, and a blank one counts as unset. An http endpoint in the Config means plaintext even when `OTEL_EXPORTER_OTLP_CERTIFICATE` or its siblings are set.

Metrics follow the same rules with their own variables: `OTEL_METRICS_EXPORTER`, and the `METRICS_` forms such as `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`, whose endpoint is used as-is, without `/v1/metrics` appended. They have no Config of their own: the shared Config applies, and the SDK reads `OTEL_METRIC_EXPORT_INTERVAL` (milliseconds between exports, 60000 by default), `OTEL_METRIC_EXPORT_TIMEOUT` (milliseconds per export, 30000 by default), `OTEL_METRIC_EXPORT_MAX_BATCH_SIZE` (the most data points in one export request, no limit by default) and `OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE` (cumulative by default). A malformed interval, timeout or batch size is logged at Error and the default used.

Spans are sampled as `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG` say, which the SDK reads; no Config has a sampler. The sampler is always_on, always_off, traceidratio, parentbased_always_on, parentbased_always_off or parentbased_traceidratio, trimmed and compared case-insensitively, and unset or blank means parentbased_always_on. The argument is the ratio, from 0 to 1, for traceidratio and parentbased_traceidratio, 1 when unset; beside any other sampler, or without one, it's ignored. When the module builds the tracer provider, an unknown sampler fails startup with `ErrInvalidSampler`, and a ratio sampler's argument that isn't a number from 0 to 1 with `ErrInvalidSamplerArg`, since the SDK would otherwise fall back to a default and, for a bad ratio, sample everything.

configloader validates the Config when it loads it, tags included. For a Config built by hand, call `configloader.Validate` (or `configvalidator.Validate`) yourself: the modules trust what they're given, except that TLS files they can't read fail startup and TLS is never sent to a plaintext endpoint.

### Config

Shared by every signal.

| Field | Type | Variables | Description |
|-------|------|-----------|-------------|
| endpoint | string | OTEL_EXPORTER_OTLP_ENDPOINT, OTEL_EXPORTER_OTLP_TRACES_ENDPOINT, OTEL_EXPORTER_OTLP_METRICS_ENDPOINT | The collector's base URL, an http or https URL with a host, such as http://collector:4318. The HTTP exporters append /v1/traces or /v1/metrics; the gRPC exporters use only its host and port. The scheme picks plaintext (http) or TLS (https). |
| headers | map of string to string | OTEL_EXPORTER_OTLP_HEADERS, OTEL_EXPORTER_OTLP_TRACES_HEADERS, OTEL_EXPORTER_OTLP_METRICS_HEADERS | Sent with every export request. Names and values must be valid HTTP field names and values. |
| tls | tlsconfig.ClientConfig | OTEL_EXPORTER_OTLP_CERTIFICATE, OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE, OTEL_EXPORTER_OTLP_CLIENT_KEY and their TRACES_ and METRICS_ forms | How an https endpoint is verified, and the key pair presented to it, as inline PEM or files re-read as they rotate. Enabling it needs an https endpoint in the same Config. With a ca, an endpoint given as an IP address is verified against that address unless server_name is set. Its reload_interval key is gone. See [tls/tlsconfig](../tls/tlsconfig/README.md) for its fields. |

Timeouts, compression, batching, the protocol and the sampler have no Config fields; set them with their `OTEL_*` variables.

Migrating from an earlier version: `headers` entries can no longer come from `_FILE` variables, such as `MY_SVC_TELEMETRY_HEADERS_AUTHORIZATION_FILE`, since `config/configloader` dropped its `_FILE` twin. Set them in the config file, or override an entry the file defines through its env name, such as `MY_SVC_TELEMETRY_HEADERS_AUTHORIZATION`. In the `tls` section, `reload_interval`, `ca_file`, `cert_file` and `key_file` now fail the load: drop the first, and move each path to `ca`, `cert` or `key` as a `file:` URI. The trace package's Config is gone: move the `trace` section's `sampler` and `sampler_arg`, and any `<APP>_TRACE_SAMPLER` or `<APP>_TRACE_SAMPLER_ARG`, to `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG`, and drop the field holding it from the app's config, with its validation. A `trace` section left in the config file fails the load, but `<APP>_TRACE_*` variables left behind are silently ignored.

When moving past 0.8.0:

- An app that calls `Start` from `go.opentelemetry.io/contrib/instrumentation/runtime` removes the call, whether it passes the injected meter provider or, under `telemetry.InstallGlobals`, no provider at all, which reaches the same one. The module makes the call now, and with both the values add up: GOMAXPROCS, goroutines and memory read double, without an error.
- The scheme of an endpoint variable now always picks plaintext or TLS, where `OTEL_EXPORTER_OTLP_INSECURE` and its per-signal forms used to override it. A deployment that sets one against the scheme changes the scheme and drops the variable: `true` beside `https://` becomes `http://`, or a plaintext collector receives nothing and only failed exports are logged, and `false` beside `http://` becomes `https://`, or everything, headers included, is sent in plaintext with no warning.
- An app that lists `metric.Module` but takes no meter provider now has its metric settings checked, which nothing read before. An `OTEL_METRICS_EXPORTER` other than `otlp` or `none`, a malformed endpoint variable, a protocol the metric exporter doesn't speak, such as `http/json`, or a TLS file that can't be read fails its startup. For the protocol, set `OTEL_EXPORTER_OTLP_METRICS_PROTOCOL` to `http/protobuf`, or to `grpc` with the gRPC exporter; `OTEL_METRICS_EXPORTER=none` turns metrics off, and all of these checks with them.
- With the collector down and spans left to send, an app that exports traces over HTTP now takes up to three quarters of its stop timeout to stop, 11.25 seconds by default, where it took no time: OpenTelemetry's exporter now retries a refused connection. Lower `OTEL_EXPORTER_OTLP_TIMEOUT` for a command that must exit quickly, which also shortens how long exports are retried during an outage.
- Over HTTP, `OTEL_EXPORTER_OTLP_TIMEOUT`, 10 seconds by default, now limits an export with all its retries, as it already did over gRPC. It used to limit each attempt, and exports were retried for up to 30 seconds. An outage longer than the timeout now loses spans and metrics, with only the failed exports logged. Where outages last longer, raise it: 30000 brings the 30 seconds back, and beyond that `OTEL_BSP_EXPORT_TIMEOUT` and `OTEL_METRIC_EXPORT_TIMEOUT`, also 30000 by default, have to be raised with it, up to the minute after which the exporters stop retrying.
- `OTEL_GO_X_CARDINALITY_LIMIT` is no longer read, so a deployment that sets it is back to 2,000 series per metric, with the rest folded into one and nothing logged. An app that needs another limit supplies its own meter provider, built with `sdkmetric.WithCardinalityLimit`; see "Your own provider".

### Go runtime metrics

With metric export on, the module also exports OpenTelemetry's [Go runtime metrics](https://opentelemetry.io/docs/specs/semconv/runtime/go-metrics/). Nothing has to be set, and no setting turns off only these; drop `go.*` in the collector instead.

| Metric | Description |
|--------|-------------|
| go.memory.used | Memory the runtime uses, for stacks and for everything else. |
| go.memory.limit | The memory limit, from GOMEMLIMIT or debug.SetMemoryLimit. Exported only when there is one. |
| go.memory.allocated | Bytes allocated on the heap. |
| go.memory.allocations | Objects allocated on the heap. |
| go.memory.gc.goal | The heap size the garbage collector aims to end its cycle at. |
| go.goroutine.count | Live goroutines. |
| go.processor.limit | GOMAXPROCS. |
| go.config.gogc | GOGC. |
| go.schedule.duration | A histogram of how long goroutines that could run waited for a CPU. |

Three more show garbage collection itself: `go.memory.gc.cycles` counts completed cycles, `go.cpu.time` splits CPU time between the app's code, the collector, the scavenger that returns memory to the system, and idling, and `go.memory.gc.pause.duration` is a histogram of the pauses. They're what ties a latency spike to garbage collection. Each is exported only when `OTEL_GO_X_RUNTIME_METRICS_OPTIN`, a comma-separated list that OpenTelemetry's instrumentation reads, names it:

```bash
OTEL_GO_X_RUNTIME_METRICS_OPTIN=go.memory.gc.cycles,go.cpu.time,go.memory.gc.pause.duration
```

Values are read from the runtime at most every 15 seconds. With `OTEL_METRIC_EXPORT_INTERVAL` at 15000 or less, some exports repeat the last ones, and so does the export on stop when the one before it was under 15 seconds earlier.

The two histograms differ from the rest:

- Each has 162 buckets, which some backends bill as a series each. Drop one by name in the collector if that costs too much.
- Their temporality is always cumulative, whatever `OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE` says.
- Go reports how many values fell in each bucket, not the values, so their sums are underestimates. Read percentiles from them, not averages.

## Exported Members

### telemetry

| Name | Description |
|------|-------------|
| Module | Provides the resource, the propagator and the ErrorSink, which installs the error sink while the app runs. Needs a *slog.Logger. Leaves OpenTelemetry's globals alone. |
| InstallGlobals | An fx option that sets OpenTelemetry's global propagator to the app's and, when the app has them, its global tracer provider and meter provider. Never puts them back; process-wide. |
| Config | The operator's shared export settings. |
| Config.Validate | Returns every problem, joined, each under its config key: ErrInvalidEndpoint, ErrInvalidHeaderName, ErrInvalidHeaderValue, ErrTLSWithoutHTTPS and the tls settings' own errors. |
| Config.Enabled | Whether a signal, such as TRACES or METRICS, exports: an endpoint in the Config or the environment, OTEL_SDK_DISABLED not true and OTEL_<signal>_EXPORTER not none. Fails with ErrUnsupportedExporter or ErrInvalidEndpointVariable. |
| ErrUnsupportedExporter | An OTEL_<signal>_EXPORTER naming an exporter other than otlp or none, or listing none beside another. Names the variable and the entries it doesn't support. |
| ErrInvalidEndpointVariable | An endpoint variable that isn't an http or https URL with a host. Names the variable, never the value. |
| Config.EndpointURL | The endpoint with a signal's path, such as v1/traces or v1/metrics, joined onto it. Fails when the endpoint can't be parsed. |
| ProtocolHTTPProtobuf | http/protobuf. |
| ProtocolHTTPJSON | http/json. |
| ProtocolGRPC | grpc. |
| Protocol | The protocol the environment names for a signal, trimmed and lowercased: OTEL_EXPORTER_OTLP_<signal>_PROTOCOL, or OTEL_EXPORTER_OTLP_PROTOCOL when that's blank. Empty when neither is set. An exporter of your own that speaks several protocols should be told which by this, since the SDK matches the exact spelling alone. |
| CheckProtocol | Fails with ErrUnsupportedProtocol when the protocol the environment names for a signal, as Protocol reads it, is outside the ones given. |
| ErrUnsupportedProtocol | The environment's protocol isn't one the exporter speaks. Names the variable, its value and the protocols. |
| Config.UseTLS | Whether an exporter should use the tls settings: enabled, with an https endpoint. |
| Config.TLSConfig | The *tls.Config an exporter dials the endpoint with, built from the tls settings, or nil when they're disabled. An exporter of your own should use it rather than build one from the tls settings, so an endpoint given as an IP address is verified. |
| Config.Plaintext | Whether the endpoint is an http URL, so an exporter turns off TLS settings the environment would load. |
| ErrInvalidEndpoint | A Config's endpoint that isn't an http or https URL with a host, one with a port alone, such as http://:4318, included. Never carries the endpoint. |
| ErrInvalidHeaderName | A header name that isn't a valid HTTP field name. Carries the name. |
| ErrInvalidHeaderValue | A header value that isn't a valid HTTP field value. Carries the header's name, never the value. |
| ErrTLSWithoutHTTPS | TLS enabled without an https endpoint in the same Config. |
| ResourceParams | NewResource's inputs: a Logger, and ServiceName and ServiceVersion, both optional. |
| NewResource | Builds the resource: the SDK's attributes and unknown_service fallback, then the wired service name and version, then OTEL_RESOURCE_ATTRIBUTES and OTEL_SERVICE_NAME. A malformed OTEL_RESOURCE_ATTRIBUTES is logged at Warn and what parsed is kept. |
| NewPropagator | Returns the W3C tracecontext and baggage propagator. |
| InstallErrorSink | Sends OpenTelemetry's reported errors and warnings to a logger at Warn, an error carrying the error, errors from its internal logger at Error, and its informational and debug messages below Info, until the returned function uninstalls it. With no logger installed, errors and warnings go to standard error. A nil logger discards. Process-wide: the latest logger still installed wins, and uninstalling it falls back to the one before. |
| ErrorSink | The error sink Module installs while the app runs. A signal's constructor takes it, so the signal's stop hooks run before the sink is uninstalled. |
| ErrorSinkParams | NewErrorSink's inputs: Lifecycle and Logger. |
| NewErrorSink | Appends a hook that installs Logger as the error sink on start and uninstalls it on stop. |
| FlushContext | Returns a context that ends after three quarters of the time left until the given one's deadline, or with it when it has none. The signals flush under it on stop, so a collector that's down doesn't make stopping fail; use it in the stop hook of a provider of your own. |
| LogMiddleware | A log.Middleware that adds trace_id and span_id, as hex, to records logged inside a valid span. Its zero value is ready to use. |
| LogMiddleware.Handle | Adds the span context's ids to the record, when there is a valid one, and passes it on. |
| LogMiddleware.Order | 500, log's band for attribute injectors, so samplers run before it and redactors see its attributes. |
| AsServiceName | Annotates a string, or a constructor returning one, as service.name. |
| WithServiceName | Supplies service.name. |
| AsServiceVersion | Annotates a string, or a constructor returning one, as service.version. |
| WithServiceVersion | Supplies service.version. |

### telemetry/trace

| Name | Description |
|------|-------------|
| Module | Provides the app's trace.TracerProvider, built by New. Needs telemetry.Module and a *slog.Logger. |
| Params | New's inputs: Lifecycle, Logger, Resource and ErrorSink, and the optional Telemetry, Exporter and Supplied. |
| Params.Lifecycle | Takes New's start hook, which builds the span exporter, and its stop hook, which shuts the provider down. |
| Params.Logger | Receives shutdown failures and the exporter's tlsconfig records. |
| Params.Resource | The resource every span carries: telemetry.Module's under fx. |
| Params.ErrorSink | Orders New's stop hook before the error sink is uninstalled, so errors from the final flush are logged. |
| Params.Telemetry | The shared export settings, which decide whether traces export and reach the exporter. Optional: the zero value leaves everything to the environment. |
| Params.Exporter | Builds the span exporter, wired with AsExporter or WithExporter. Optional: without one, spans go over OTLP HTTP. |
| Params.Supplied | A provider New returns unchanged and never shuts down, wired with AsTracerProvider or WithTracerProvider. Optional. |
| New | Returns the supplied provider, a noop provider when export is off, or an SDK provider, sampling as OTEL_TRACES_SAMPLER and OTEL_TRACES_SAMPLER_ARG say, whose exporter is built on start and which is shut down on stop. Checks the environment's protocol, and fails on a sampler variable the SDK would replace with a default. |
| ErrInvalidSampler | An OTEL_TRACES_SAMPLER other than always_on, always_off, traceidratio, parentbased_always_on, parentbased_always_off and parentbased_traceidratio, compared trimmed and case-insensitively. Names the variable and its value. |
| ErrInvalidSamplerArg | An OTEL_TRACES_SAMPLER_ARG beside traceidratio or parentbased_traceidratio that isn't a ratio from 0 to 1. Names the variable and its value. |
| ErrUnsupportedProtocol | telemetry.ErrUnsupportedProtocol, so errors.Is matches either name. |
| ProtocolHTTPProtobuf | telemetry.ProtocolHTTPProtobuf. |
| ProtocolHTTPJSON | telemetry.ProtocolHTTPJSON. |
| ProtocolGRPC | telemetry.ProtocolGRPC. |
| ExporterProvider | Builds a span exporter from the shared Config, passing set fields as options. |
| Exporter | An ExporterProvider and the protocols its exporters speak. |
| Exporter.Provider | Builds the span exporter. |
| Exporter.Protocols | The OTLP protocols the exporters speak, which the environment's protocol is checked against. |
| NewHTTPExporter | The ExporterProvider for OTLP over HTTP, the default, speaking http/protobuf and http/json. |
| AsExporter | Annotates an Exporter, or a constructor returning one, as the exporter New uses. |
| WithExporter | Supplies the exporter New uses in place of OTLP over HTTP. |
| AsTracerProvider | Annotates a tracer provider, or a constructor returning one, as the provider New returns unchanged. |
| WithTracerProvider | Supplies the provider New returns unchanged. |

### telemetry/trace/otlpgrpc

| Name | Description |
|------|-------------|
| New | The trace.ExporterProvider for OTLP over gRPC. Connects lazily. |
| ProvideExporter | Wires New as trace.Module's exporter, speaking grpc. |

### telemetry/metric

| Name | Description |
|------|-------------|
| Module | Provides the app's metric.MeterProvider, built by New, and builds it even when nothing takes it. Needs telemetry.Module and a *slog.Logger. |
| Params | New's inputs: Lifecycle, Logger, Resource and ErrorSink, and the optional Telemetry, Exporter and Supplied. |
| Params.Lifecycle | Takes New's start hook, which begins the periodic export, and its stop hook, which exports once more and shuts the provider down. |
| Params.Logger | Receives shutdown failures and the exporter's tlsconfig records. |
| Params.Resource | The resource every metric carries: telemetry.Module's under fx. |
| Params.ErrorSink | Orders New's stop hook before the error sink is uninstalled, so errors from the final export are logged. |
| Params.Telemetry | The shared export settings, which decide whether metrics export and reach the exporter. Optional: the zero value leaves everything to the environment. |
| Params.Exporter | Builds the metric exporter, wired with AsExporter or WithExporter. Optional: without one, metrics go over OTLP HTTP. |
| Params.Supplied | A provider New returns unchanged and never shuts down, wired with AsMeterProvider or WithMeterProvider. It gets no Go runtime metrics. Optional. |
| New | Returns the supplied provider, a noop provider when export is off, or an SDK provider whose exporter is built with it, which exports periodically from start and once more on stop, the Go runtime metrics included. Checks the environment's protocol; an exporter that can't be built fails building the app. Metrics go out only on the export interval and on stop: the returned provider's ForceFlush doesn't export. |
| ExporterProvider | Builds a metric exporter from the shared Config, passing set fields as options. |
| Exporter | An ExporterProvider and the protocols its exporters speak. |
| Exporter.Provider | Builds the metric exporter. It must not connect until it first exports, since New builds it before the app starts. |
| Exporter.Protocols | The OTLP protocols the exporters speak, which the environment's protocol is checked against. |
| NewHTTPExporter | The ExporterProvider for OTLP over HTTP, the default, speaking http/protobuf only. |
| AsExporter | Annotates an Exporter, or a constructor returning one, as the exporter New uses. |
| WithExporter | Supplies the exporter New uses in place of OTLP over HTTP. |
| AsMeterProvider | Annotates a meter provider, or a constructor returning one, as the provider New returns unchanged. |
| WithMeterProvider | Supplies the provider New returns unchanged. |

### telemetry/metric/otlpgrpc

| Name | Description |
|------|-------------|
| New | The metric.ExporterProvider for OTLP over gRPC. Connects lazily, though its client holds idle goroutines from when it's built. |
| ProvideExporter | Wires New as metric.Module's exporter, speaking grpc. |

## Usage

### Standalone

Every constructor takes a plain struct. Build the resource, install the error sink, and hand both to `trace.New` with the Config and a lifecycle you run yourself:

```go
cfg := telemetry.Config{Endpoint: "http://localhost:4318"}

res, err := telemetry.NewResource(telemetry.ResourceParams{Logger: logger, ServiceName: "notary", ServiceVersion: version})
if err != nil {
	return err
}

uninstall := telemetry.InstallErrorSink(logger)
defer uninstall()

tp, err := trace.New(trace.Params{Lifecycle: lc, Logger: logger, Resource: res, Telemetry: cfg})
```

`metric.New` takes the same inputs:

```go
mp, err := metric.New(metric.Params{Lifecycle: lc, Logger: logger, Resource: res, Telemetry: cfg})
```

`lc` is an `fx.Lifecycle` you start and stop yourself, such as `fxtest.NewLifecycle(t)` in a test: starting it builds the span exporter and starts the metric export, and stopping it flushes and shuts the providers down.

`telemetry.LogMiddleware{}` works on its own with [log](../log/README.md): put it in `log.Params.Middleware`, or call its `Handle` from your own handler.

### With fx

List `telemetry.Module` with `trace.Module`, `metric.Module` or both, and give the app a `*slog.Logger` (usually `log.Module`). A signal's module without `telemetry.Module` fails startup with fx's missing-dependency error. Inject the providers and propagator where they're needed:

```go
fx.Invoke(func(tp oteltrace.TracerProvider, mp otelmetric.MeterProvider, propagator propagation.TextMapPropagator) {
	tracer := tp.Tracer("github.com/acme/notary/signer")
	meter := mp.Meter("github.com/acme/notary/signer")
	// ...
})
```

#### A service

Hand the Config section over from configloader, with `fx.Out`, so the operator sets it in the config file or through configloader's env names. `OTEL_*` still works for whatever the config file leaves unset, and the sampler comes only from `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG`:

```go
type Config struct {
	fx.Out

	Telemetry telemetry.Config `mapstructure:"telemetry"`
}

app := fx.New(
	log.Module,
	configloader.Provide(configloader.Options[Config]{Name: "notary"}),
	telemetry.Module,
	trace.Module,
	metric.Module,
	telemetry.WithServiceName("notary"),
	telemetry.WithServiceVersion(version),
)
```

```yaml
telemetry:
  endpoint: https://collector.observability:4318
  headers:
    authorization: Bearer abc
  tls:
    enabled: true
    ca: file:///etc/otel/ca.pem
```

#### A CLI tool

A tool has no config file. Leave the Config out and the operator decides through `OTEL_*`: with no endpoint there, the tool never exports.

```go
app := fx.New(
	log.Module,
	telemetry.Module,
	trace.Module,
	telemetry.WithServiceName("notary-cli"),
)
```

A tool that should export somewhere specific supplies a Config. Its fields then win over `OTEL_*`, as an operator's would, and fields it leaves empty still come from the environment:

```go
fx.Supply(telemetry.Config{Endpoint: "http://localhost:4318"}),
```

#### Trace ids in the logs

Register `LogMiddleware` with the log module. Records logged with a context inside a span gain `trace_id` and `span_id`; this works whether or not anything is exported, as long as the context carries a span context. It declares order 500, so it needs no order of its own; wrap it in `log.Ordered` to place it elsewhere:

```go
log.WithMiddleware(telemetry.LogMiddleware{})
```

#### Globals

The modules never touch OpenTelemetry's global tracer provider, meter provider or propagator. Instrumentation that takes a provider and propagator as options should get them from the graph. A third-party library that can only read the globals traces nothing and propagates nothing unless the app lists:

```go
telemetry.InstallGlobals
```

It sets the globals when the app is built, so invokes see them, and never puts them back: OpenTelemetry's default global provider is a proxy that delegates to the first provider set, for good, so there's nothing to restore. The globals are process-wide, so list `InstallGlobals` in an app, not in tests that build several apps in one process. The repo's lint config bans OpenTelemetry's global getters and setters everywhere else.

The error sink is different: listing `telemetry.Module` sends OpenTelemetry's errors and its internal log messages to the app's logger from start to stop, process-wide: errors reported through its error handler (failed exports above all) and its warnings at Warn, errors its internal logger reports (such as a variable it can't parse) at Error, its informational and debug messages below Info. The sink is uninstalled after every signal has stopped, so errors from the final flush are logged whatever order the modules are listed in. After stop, records go to the logger of another app still running in the process, or, with none, errors and warnings go to standard error as OpenTelemetry's defaults would send them.

#### gRPC

Spans go over OTLP HTTP unless the app wires the gRPC exporter, which only apps that import `otlpgrpc` build:

```go
otlpgrpc.ProvideExporter()
```

Point the endpoint at the collector's gRPC port (4317 by convention). When export is on, an `OTEL_EXPORTER_OTLP_TRACES_PROTOCOL` or `OTEL_EXPORTER_OTLP_PROTOCOL` that names a protocol the wired exporter doesn't speak fails startup with `ErrUnsupportedProtocol`: the HTTP exporter speaks `http/protobuf` and `http/json`, picking the encoding from that variable, and the gRPC exporter speaks `grpc`.

Metrics go over OTLP HTTP the same way unless the app wires their gRPC exporter, from `metric/otlpgrpc` (imported here as `metricotlpgrpc`, beside trace's `otlpgrpc`):

```go
metricotlpgrpc.ProvideExporter()
```

The metric HTTP exporter sends only protobuf, so with metrics enabled an `OTEL_EXPORTER_OTLP_METRICS_PROTOCOL` or `OTEL_EXPORTER_OTLP_PROTOCOL` of `http/json` fails startup with `ErrUnsupportedProtocol` rather than being ignored. To keep JSON for traces, set `OTEL_EXPORTER_OTLP_PROTOCOL=http/json` and `OTEL_EXPORTER_OTLP_METRICS_PROTOCOL=http/protobuf`.

#### Your own provider

Supply a provider, such as a vendor's bridge or a test recorder, and `trace.Module` provides it unchanged and builds no exporter. Its lifecycle is yours: the module never shuts it down. Nothing is logged about the settings it might leave unused, since the module can't know which `OTEL_*` variables your provider reads itself.

```go
trace.WithTracerProvider(tp)
trace.AsTracerProvider(func(lc fx.Lifecycle) *sdktrace.TracerProvider { /* ... */ })
```

`metric.WithMeterProvider(mp)` and `metric.AsMeterProvider` do the same for metrics. A constructor given to `metric.AsMeterProvider` always runs, since `metric.Module` builds the provider whether or not anything takes it.

A supplied meter provider gets no Go runtime metrics from the module. To add them, give the reader their producer and start the instrumentation on the provider. Here `runtime` is `go.opentelemetry.io/contrib/instrumentation/runtime`, `res` is the resource `telemetry.Module` provides, which names the service, and `exporter` is yours:

```go
fx.Provide(metric.AsMeterProvider(
	func(lc fx.Lifecycle, logger *slog.Logger, res *resource.Resource) (*sdkmetric.MeterProvider, error) {
		reader := sdkmetric.NewPeriodicReader(exporter, sdkmetric.WithProducer(runtime.NewProducer()))
		mp := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(reader))

		// Limited and logged, not returned, so a collector that's down doesn't fail the app's stop.
		lc.Append(fx.StopHook(func(ctx context.Context) {
			flushCtx, cancel := telemetry.FlushContext(ctx)
			defer cancel()

			if err := mp.Shutdown(flushCtx); err != nil {
				logger.LogAttrs(ctx, slog.LevelWarn, "shutting down the meter provider failed", slog.Any("error", err))
			}
		}))

		if err := runtime.Start(runtime.WithMeterProvider(mp)); err != nil {
			return nil, fmt.Errorf("registering go runtime metrics: %w", err)
		}

		return mp, nil
	},
))
```

When you can't configure the provider's reader, `Start` alone gives everything but the two histograms, `go.schedule.duration` and `go.memory.gc.pause.duration`. A vendor's provider may already report the runtime itself, so check before adding either.

#### Starting and stopping

A built tracer provider gets its exporter on start, so spans ended before then are dropped, and an app that fails before starting leaves nothing running. A TLS file that can't be read fails start. The provider is shut down when the app stops, flushing buffered spans. A collector that's down or slow never fails the app: failed exports and a failed shutdown are logged at Warn.

A built meter provider builds its exporter with it, so a TLS file that can't be read fails building the app, before start. It aggregates from the first measurement but exports nothing and connects nowhere until start; measurements recorded before then go out with the first export. From start it exports every `OTEL_METRIC_EXPORT_INTERVAL`, and on stop it collects and exports once more. Those are the only times metrics go out: the provider's `ForceFlush` doesn't export, so stop the app through fx to flush. The gRPC exporter's client holds idle goroutines from when it's built, which end on stop. A failed metric export or shutdown is logged at Warn and never makes stopping fail.

`metric.Module` builds the provider even when nothing in the app takes it, so when several commands share one list of modules, each of them exports on stop, a short one that records nothing included. Such a command adds series of its own on every run, since the resource has a random `service.instance.id`. Set `OTEL_METRICS_EXPORTER=none` for a command that shouldn't export.

On stop, the span flush and the final metric export each take at most three quarters of the time left until the app's stop timeout (kernel's, or `fx.StopTimeout`), as `telemetry.FlushContext` gives them: 11.25 seconds by default for the first of the two. fx's stop hooks share that timeout, and stopping fails when it passes, so without the limit a collector that's down would fail the stop and leave the other signal, and the hooks after both, no time. What a flush hasn't sent by its limit is lost and logged at Warn; a longer stop timeout gives it more. A collector that's down can still hold stopping for most of the timeout. Lower `OTEL_EXPORTER_OTLP_TIMEOUT` for a command that must exit quickly; it limits an export with all its retries, so a running app then gives up sooner during an outage too.
