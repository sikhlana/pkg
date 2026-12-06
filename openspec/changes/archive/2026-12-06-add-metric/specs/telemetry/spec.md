# Spec Delta

## ADDED Requirements

### Requirement: Metrics export only when an endpoint is configured for them

Metrics SHALL be exported only when the config or the environment sets an endpoint, `OTEL_SDK_DISABLED` isn't `true` and `OTEL_METRICS_EXPORTER` isn't `none`. These variables SHALL be read as for traces, with the same failures for an unsupported exporter or a malformed endpoint variable. Otherwise the module SHALL provide a meter provider that records and exports nothing, and SHALL make no network connection.

#### Scenario: Nothing configured
- **WHEN** neither the config nor the environment sets an endpoint, and an instrument records a measurement
- **THEN** nothing is exported and no connection is attempted to localhost:4318 or localhost:4317

#### Scenario: Metrics switched off by their exporter variable
- **WHEN** the config sets an endpoint and `OTEL_METRICS_EXPORTER` is `none`
- **THEN** no metric is exported, while spans still are

#### Scenario: An unsupported metric exporter
- **WHEN** `OTEL_METRICS_EXPORTER` is `prometheus`
- **THEN** startup fails with the unsupported-exporter error, naming `prometheus`

#### Scenario: A malformed metrics endpoint variable
- **WHEN** the config sets no endpoint and `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` is `collector :4318`
- **THEN** startup fails with the invalid-endpoint-variable error, and nothing is exported to localhost

#### Scenario: Disabled through the environment
- **WHEN** the config sets an endpoint and `OTEL_SDK_DISABLED` is `true`
- **THEN** no metric is exported

### Requirement: Metrics export over OTLP HTTP by default, or over gRPC when wired

With export enabled, metrics SHALL be sent over OTLP HTTP as protobuf to the endpoint, with `/v1/metrics` appended when it came from the config. When the app wires the metric gRPC exporter, metrics SHALL be sent over OTLP gRPC instead. An `http://` endpoint SHALL be plaintext and an `https://` one TLS, using the rotating TLS client settings as traces do.

#### Scenario: HTTP by default
- **WHEN** the endpoint is `http://127.0.0.1:<port>`, a counter is incremented and the app stops
- **THEN** an HTTP collector on that port has received a POST to `/v1/metrics` containing the counter

#### Scenario: gRPC when wired
- **WHEN** the app wires the metric gRPC exporter, the endpoint is `http://127.0.0.1:<port>`, a counter is incremented and the app stops
- **THEN** a gRPC metrics service on that port has received the counter

#### Scenario: Headers reach the collector
- **WHEN** the config's headers include `authorization: Bearer x`
- **THEN** the collector sees that header on the metrics export request

#### Scenario: TLS to a private CA
- **WHEN** TLS is enabled with a CA file that issued the collector's certificate and the endpoint is `https://127.0.0.1:<port>`
- **THEN** metrics are exported to that collector

### Requirement: The environment's protocol must match the wired metric exporter

With metric export enabled, when `OTEL_EXPORTER_OTLP_METRICS_PROTOCOL`, or failing that `OTEL_EXPORTER_OTLP_PROTOCOL`, names a protocol the wired metric exporter doesn't speak, compared trimmed and case-insensitively, startup SHALL fail with the same unsupported-protocol error traces use, naming the variable and both protocols.

#### Scenario: gRPC asked for, HTTP linked
- **WHEN** the app doesn't wire the metric gRPC exporter, an endpoint is configured, and `OTEL_EXPORTER_OTLP_METRICS_PROTOCOL` is `grpc`
- **THEN** startup fails with the unsupported-protocol error

#### Scenario: HTTP asked for, gRPC linked
- **WHEN** the app wires the metric gRPC exporter, an endpoint is configured, and `OTEL_EXPORTER_OTLP_METRICS_PROTOCOL` is `http/protobuf`
- **THEN** startup fails with the unsupported-protocol error

#### Scenario: JSON asked for, HTTP linked
- **WHEN** the app doesn't wire the metric gRPC exporter, an endpoint is configured, and `OTEL_EXPORTER_OTLP_PROTOCOL` is `http/json`
- **THEN** startup fails with the unsupported-protocol error

#### Scenario: Ignored when metrics are disabled
- **WHEN** an endpoint is configured, `OTEL_METRICS_EXPORTER` is `none` and `OTEL_EXPORTER_OTLP_PROTOCOL` is `grpc`
- **THEN** startup succeeds

### Requirement: Metrics export at the environment's interval and timeout

Metrics SHALL be collected and exported every `OTEL_METRIC_EXPORT_INTERVAL` milliseconds, 60 seconds when unset, each export bounded by `OTEL_METRIC_EXPORT_TIMEOUT` milliseconds, 30 seconds when unset. A value that isn't a positive integer SHALL be reported through the app's logger at error level, naming the variable, and the default used; the app SHALL start.

#### Scenario: A short interval
- **WHEN** `OTEL_METRIC_EXPORT_INTERVAL` is `100` and a counter is incremented
- **THEN** the collector receives repeated exports of the counter within one second

#### Scenario: A malformed variable
- **WHEN** an endpoint is configured and `OTEL_METRIC_EXPORT_INTERVAL` is `soon`
- **THEN** the app starts, and the app's logger receives an error-level record naming `OTEL_METRIC_EXPORT_INTERVAL`

### Requirement: Exported metrics carry the shared resource

Exported metrics SHALL carry the same resource as exported spans: the wired service name and version, overridden by `OTEL_SERVICE_NAME` and `OTEL_RESOURCE_ATTRIBUTES`.

#### Scenario: Wiring alone
- **WHEN** the developer wires the service name `notary` and version `1.2.3`, and a counter is exported
- **THEN** the export carries `service.name` `notary` and `service.version` `1.2.3`

### Requirement: Metric export runs nothing in the background before start

With metric export enabled, the module SHALL export nothing and open no connection until the app starts, and SHALL start no goroutine of its own before start. The gRPC exporter's client MAY hold idle goroutines from when it's built: they end on stop, and remain if the app fails before start. Measurements recorded before start SHALL be exported with the first export after start.

#### Scenario: A later constructor fails
- **WHEN** metric export is configured and another constructor in the app fails before it starts
- **THEN** no connection was attempted and, with the HTTP exporter, no goroutine started by the module remains

#### Scenario: A measurement before start
- **WHEN** a counter is incremented in a constructor, before the app starts, and the app then starts and stops
- **THEN** the collector has received the increment

### Requirement: A metric exporter that can't be built fails building the app

The metric exporter SHALL be built when the meter provider is, so TLS files it can't read SHALL fail building the app, before it starts, rather than starting it.

#### Scenario: A CA file that doesn't exist
- **WHEN** the config enables TLS with a CA file that doesn't exist, beside an `https` endpoint, and the app injects the meter provider
- **THEN** building the app fails, and the app never starts

### Requirement: An unreachable collector never fails the app's metrics

Startup SHALL succeed when the collector is unreachable. A failed metric export SHALL be logged at warning level through the app's logger and SHALL NOT stop the app or the exports that follow. On stop, the module SHALL collect and export once more within the stop hook's deadline, then shut the exporter down; a failure SHALL be logged and SHALL NOT make stopping fail.

#### Scenario: Nothing listening
- **WHEN** the endpoint names a port nothing listens on
- **THEN** the app starts, runs and stops without error, and a warning about the failed export is logged

#### Scenario: Flushed on stop
- **WHEN** a counter is incremented just before the app stops, with the collector reachable and the default export interval
- **THEN** the collector has received the increment by the time stopping returns

#### Scenario: A collector that hangs on stop
- **WHEN** the collector accepts connections but never answers, and the app stops with a one-second stop timeout
- **THEN** stopping returns within the timeout, and any error it returns is only fx's deadline exceeded; the module itself returns no error

### Requirement: The app can supply its own meter provider

When the app supplies a meter provider, the module SHALL provide it unchanged, SHALL build no exporter and SHALL NOT shut the supplied provider down. When `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`, `OTEL_METRIC_EXPORT_INTERVAL` or `OTEL_METRIC_EXPORT_TIMEOUT` is also set, a warning naming the unused settings SHALL be logged. The shared endpoint, in the config or `OTEL_EXPORTER_OTLP_ENDPOINT`, SHALL NOT trigger it, since traces share it.

#### Scenario: A supplied provider
- **WHEN** the app supplies a recording meter provider and `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` names a collector
- **THEN** measurements made through the module's provider are recorded by the supplied one, nothing is sent to the collector, a warning naming the endpoint is logged, and the supplied provider is still usable after the app stops

#### Scenario: The shared endpoint alone
- **WHEN** the app supplies a meter provider and only the config's endpoint is set
- **THEN** no warning is logged

## MODIFIED Requirements

### Requirement: Config wins over the environment, per field

Each export setting (the endpoint, the headers, the TLS settings, and the sampler with its argument) SHALL come from the app's config when it's set there, and otherwise from the OpenTelemetry environment variables for that setting, as OpenTelemetry defines them, a per-signal variable winning over its generic form for its own signal. Each setting SHALL be decided independently of the others. The sampler's argument SHALL come with the sampler: when the config names a sampler, `OTEL_TRACES_SAMPLER_ARG` SHALL be ignored.

#### Scenario: Config wins over the environment
- **WHEN** the config sets the endpoint to collector A and `OTEL_EXPORTER_OTLP_ENDPOINT` names collector B
- **THEN** spans are exported to collector A

#### Scenario: The environment applies when the config leaves a setting unset
- **WHEN** the config sets no endpoint and `OTEL_EXPORTER_OTLP_ENDPOINT` names collector A
- **THEN** spans are exported to collector A

#### Scenario: A per-signal variable wins over the generic one
- **WHEN** the config sets no endpoint, `OTEL_EXPORTER_OTLP_ENDPOINT` names collector B and `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` names collector A
- **THEN** spans are exported to collector A

#### Scenario: A per-signal variable applies only to its signal
- **WHEN** the config sets no endpoint, `OTEL_EXPORTER_OTLP_ENDPOINT` names collector B and `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` names collector A
- **THEN** metrics are exported to collector A and spans to collector B

#### Scenario: Config wins over a per-signal variable
- **WHEN** the config sets the endpoint to collector A and `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` names collector B
- **THEN** metrics are exported to collector A

#### Scenario: Settings are decided independently
- **WHEN** the config sets the endpoint and no headers, and `OTEL_EXPORTER_OTLP_HEADERS` sets a header
- **THEN** spans are exported to the config's endpoint carrying the environment's header

#### Scenario: The sampler and its argument come together
- **WHEN** the config sets the sampler to `traceidratio` with argument `1`, and `OTEL_TRACES_SAMPLER_ARG` is `0`
- **THEN** every root span is sampled

### Requirement: Nothing runs in the background before start

The span exporter and its background processing SHALL be created when the app starts, not when it's built. An app that fails before starting SHALL leave no span exporter or background goroutine behind. Spans ended before start SHALL be dropped.

#### Scenario: A later constructor fails
- **WHEN** export is configured and another constructor in the app fails before it starts
- **THEN** no span exporter is built

### Requirement: The app can supply its own tracer provider

When the app supplies a tracer provider, the module SHALL provide that provider unchanged, SHALL build no exporter, and SHALL NOT shut the supplied provider down. When `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` is set, or a sampler is configured in the config or through `OTEL_TRACES_SAMPLER`, the module SHALL log a warning naming the settings that are unused. The shared endpoint, in the config or `OTEL_EXPORTER_OTLP_ENDPOINT`, SHALL NOT trigger it, since other signals share it.

#### Scenario: A supplied provider
- **WHEN** the app supplies a recording provider and `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` names a collector
- **THEN** spans started through the module's provider are recorded by the supplied one, nothing is sent to the collector, a warning naming the endpoint is logged, and the supplied provider is still usable after the app stops

#### Scenario: The shared endpoint variable alone
- **WHEN** the app supplies a provider and only `OTEL_EXPORTER_OTLP_ENDPOINT` is set
- **THEN** no warning is logged

#### Scenario: The config's endpoint alone
- **WHEN** the app supplies a tracer provider and only the config's endpoint is set, while metrics export through it
- **THEN** no warning is logged

### Requirement: Globals are installed only when asked

Listing the modules SHALL NOT change OpenTelemetry's global tracer provider, meter provider or propagator. When the app opts in, the module SHALL set the global propagator to the provided one, the global tracer provider to the provided one when a tracer provider is in the app, and the global meter provider to the provided one when a meter provider is in the app, and SHALL NOT put them back when the app stops: they stay process-wide.

#### Scenario: Not opted in
- **WHEN** the app lists the modules without opting in to globals
- **THEN** OpenTelemetry's global tracer provider, meter provider and propagator are unchanged

#### Scenario: Opted in
- **WHEN** the app opts in to globals
- **THEN** the global tracer provider and propagator are the ones the module provides

#### Scenario: Opted in with metrics
- **WHEN** the app lists the metric module and opts in to globals
- **THEN** the global meter provider is the one the module provides

#### Scenario: Opted in without metrics
- **WHEN** the app opts in to globals without listing the metric module
- **THEN** the global meter provider is unchanged

#### Scenario: Left in place on stop
- **WHEN** an app that opted in to globals, with the metric module listed, stops
- **THEN** the global tracer provider, meter provider and propagator are still the ones it set
