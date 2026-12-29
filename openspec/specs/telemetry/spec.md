# telemetry Specification

## Purpose

Sets OpenTelemetry up for an fx app: who the app is, how trace context propagates, where spans and metrics are exported, and how spans are sampled, configured by an operator for a service or by a developer for a CLI tool, and silent unless something configures an endpoint.

## Requirements

### Requirement: Config wins over the environment, per field

Each export setting (the endpoint, the headers and the TLS settings) SHALL come from the app's config when set there, otherwise from that setting's OpenTelemetry environment variables as OpenTelemetry defines them, a per-signal variable winning over its generic form for its own signal. Each setting SHALL be decided independently.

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
- **WHEN** the config sets the endpoint, and `OTEL_TRACES_SAMPLER` is `traceidratio` with `OTEL_TRACES_SAMPLER_ARG` `0`
- **THEN** spans go to the config's endpoint, and the sampler and its argument both come from the environment, so no root span is exported

### Requirement: Nothing is exported unless an endpoint is configured

Spans SHALL be exported only when the config or the environment sets an endpoint, `OTEL_SDK_DISABLED` isn't `true`, compared case-insensitively, and `OTEL_TRACES_EXPORTER` isn't `none`. Otherwise the module SHALL provide a tracer provider that records and exports nothing, and SHALL make no network connection. It SHALL NOT fall back to OTLP's default localhost endpoint. `OTEL_TRACES_EXPORTER` SHALL be read as a comma-separated list, each entry trimmed and compared case-insensitively.

#### Scenario: Nothing configured
- **WHEN** neither the config nor the environment sets an endpoint
- **THEN** no span is exported and no connection is attempted to localhost:4318 or localhost:4317

#### Scenario: Disabled through the environment
- **WHEN** the config sets an endpoint and `OTEL_SDK_DISABLED` is `TRUE`
- **THEN** no span is exported

#### Scenario: Any other value doesn't disable
- **WHEN** an endpoint is configured and `OTEL_SDK_DISABLED` is `1`
- **THEN** spans are exported

#### Scenario: Traces switched off by their exporter variable
- **WHEN** the config sets an endpoint and `OTEL_TRACES_EXPORTER` is `none`
- **THEN** no span is exported

#### Scenario: Enum values in another case
- **WHEN** an endpoint is configured and `OTEL_TRACES_EXPORTER` is ` NONE `
- **THEN** no span is exported

### Requirement: An unsupported exporter or malformed endpoint variable fails startup

When the module builds a provider and `OTEL_SDK_DISABLED` isn't `true`, an `OTEL_TRACES_EXPORTER` listing anything but `otlp` (or `none` alone) SHALL fail startup, endpoint or not. With export otherwise on, so SHALL an endpoint variable the exporter reads that isn't an HTTP or HTTPS URL with a host. The error SHALL match an exported sentinel and name the variable. The exporter reads the per-signal variable, else the generic one, neither beside a config endpoint; any other SHALL NOT fail startup.

#### Scenario: An unsupported exporter
- **WHEN** `OTEL_TRACES_EXPORTER` is `console` and no endpoint is configured
- **THEN** startup fails with the unsupported-exporter error

#### Scenario: A list naming another exporter
- **WHEN** `OTEL_TRACES_EXPORTER` is `otlp,console`
- **THEN** startup fails with the unsupported-exporter error, naming `console`

#### Scenario: A malformed endpoint variable
- **WHEN** `OTEL_EXPORTER_OTLP_ENDPOINT` is `collector :4318`
- **THEN** startup fails with the invalid-endpoint-variable error, and nothing is exported to localhost

#### Scenario: A malformed variable that won't be read
- **WHEN** `OTEL_EXPORTER_OTLP_ENDPOINT` is `collector :4318` and `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` names a valid collector
- **THEN** the app starts and exports to that collector

### Requirement: A disabled tracer still carries trace context forward

When nothing is exported, a span started from a context that carries a valid span context SHALL carry that same trace id and span id, so the trace context propagates to outbound calls and the logs.

#### Scenario: Pass-through when disabled
- **WHEN** no endpoint is configured and a span is started from a context carrying a remote span context with trace id T
- **THEN** the new span's context has trace id T, and injecting it with the provided propagator writes a `traceparent` with trace id T

### Requirement: The resource identifies the service, and the environment overrides wiring

Exported spans SHALL carry `service.name` and `service.version` from developer wiring when it sets them. `OTEL_SERVICE_NAME` and the attributes in `OTEL_RESOURCE_ATTRIBUTES` SHALL override the wiring, with `OTEL_SERVICE_NAME` winning over a `service.name` in `OTEL_RESOURCE_ATTRIBUTES`. With neither set, `service.name` SHALL be OpenTelemetry's `unknown_service` default.

#### Scenario: Wiring alone
- **WHEN** the developer wires the service name `notary` and version `1.2.3`, and neither variable is set
- **THEN** exported spans carry `service.name` `notary` and `service.version` `1.2.3`

#### Scenario: The environment renames the service
- **WHEN** the developer wires `notary` and `OTEL_SERVICE_NAME` is `notary-canary`
- **THEN** exported spans carry `service.name` `notary-canary`

#### Scenario: Resource attributes from the environment
- **WHEN** `OTEL_RESOURCE_ATTRIBUTES` is `deployment.environment.name=prod`
- **THEN** exported spans carry that attribute alongside the wired ones

### Requirement: The propagator is W3C tracecontext and baggage

The module SHALL provide a propagator that injects and extracts W3C `traceparent`, `tracestate` and `baggage`, whether or not anything is exported.

#### Scenario: Round trip
- **WHEN** a context with a span and a baggage member is injected into a carrier and extracted into a fresh context
- **THEN** the extracted context has the same trace id, span id and baggage member

### Requirement: Spans export over OTLP HTTP by default, or over gRPC when wired

With export enabled, spans SHALL be sent over OTLP HTTP, as protobuf unless the environment's protocol is `http/json`, to the endpoint, with `/v1/traces` appended when it came from the config. When the app wires the gRPC exporter, spans SHALL be sent over OTLP gRPC instead. An `http://` endpoint SHALL be plaintext and an `https://` one TLS.

#### Scenario: HTTP by default
- **WHEN** the endpoint is `http://127.0.0.1:<port>` and a span ends
- **THEN** an HTTP collector on that port receives a POST to `/v1/traces` containing the span

#### Scenario: gRPC when wired
- **WHEN** the app wires the gRPC exporter, the endpoint is `http://127.0.0.1:<port>` and a span ends
- **THEN** a gRPC trace service on that port receives the span

#### Scenario: Headers reach the collector
- **WHEN** the config's headers include `authorization: Bearer x`
- **THEN** the collector sees that header on the export request

### Requirement: The environment's protocol must match the wired exporter

With export enabled, when `OTEL_EXPORTER_OTLP_TRACES_PROTOCOL`, or failing that `OTEL_EXPORTER_OTLP_PROTOCOL`, is set to a protocol, compared trimmed and case-insensitively, that the wired exporter doesn't speak (the HTTP exporter speaks `http/protobuf` and `http/json`, the gRPC exporter `grpc`), startup SHALL fail with an error matching an exported sentinel that names the variable and both protocols.

#### Scenario: gRPC asked for, HTTP linked
- **WHEN** the app doesn't wire the gRPC exporter, an endpoint is configured, and `OTEL_EXPORTER_OTLP_PROTOCOL` is `grpc`
- **THEN** startup fails with the unsupported-protocol error

#### Scenario: JSON asked for over HTTP
- **WHEN** the app doesn't wire the gRPC exporter, an endpoint is configured, and `OTEL_EXPORTER_OTLP_PROTOCOL` is `http/json`
- **THEN** startup succeeds and spans are exported as JSON

#### Scenario: HTTP asked for, gRPC linked
- **WHEN** the app wires the gRPC exporter, an endpoint is configured, and `OTEL_EXPORTER_OTLP_TRACES_PROTOCOL` is `http/protobuf`
- **THEN** startup fails with the unsupported-protocol error

#### Scenario: Ignored when disabled
- **WHEN** no endpoint is configured and `OTEL_EXPORTER_OTLP_PROTOCOL` is `grpc`
- **THEN** startup succeeds

### Requirement: TLS to the collector uses rotating client settings

When the config enables TLS beside an `https` endpoint, the exporter SHALL verify the collector against the configured CA file and present the configured key pair, re-reading both as the TLS client settings module does, without a restart.

#### Scenario: A private CA
- **WHEN** TLS is enabled with a CA file that issued the collector's certificate and the endpoint is `https://127.0.0.1:<port>`
- **THEN** spans are exported to that collector

#### Scenario: An http endpoint beside TLS variables
- **WHEN** the config sets an `http://` endpoint and `OTEL_EXPORTER_OTLP_CERTIFICATE` names a CA file, over HTTP or gRPC
- **THEN** the app starts and spans are exported in plaintext

#### Scenario: TLS settings beside a plaintext endpoint
- **WHEN** a config that skipped validation enables TLS beside an `http://` endpoint, over HTTP or gRPC
- **THEN** spans are exported in plaintext

#### Scenario: An untrusted collector
- **WHEN** TLS is enabled with a CA file that didn't issue the collector's certificate
- **THEN** no span reaches the collector, the app keeps running, and the failure is logged

### Requirement: Samplers follow OpenTelemetry's names

The sampler SHALL come from `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG` only; the config SHALL have no sampler setting. The variable SHALL accept `always_on`, `always_off`, `traceidratio`, `parentbased_always_on`, `parentbased_always_off` and `parentbased_traceidratio`, with a ratio argument for the two ratio samplers, defaulting to 1, behaving as OpenTelemetry defines them. With no sampler set, the sampler SHALL be `parentbased_always_on`.

#### Scenario: Always off
- **WHEN** `OTEL_TRACES_SAMPLER` is `always_off`
- **THEN** no span is exported

#### Scenario: A ratio from the environment
- **WHEN** `OTEL_TRACES_SAMPLER` is `parentbased_traceidratio` and `OTEL_TRACES_SAMPLER_ARG` is `0`
- **THEN** no root span is exported

#### Scenario: A blank sampler variable
- **WHEN** `OTEL_TRACES_SAMPLER` holds only spaces
- **THEN** the app starts and the sampler is `parentbased_always_on`

#### Scenario: Parent-based by default
- **WHEN** no sampler is set and a span starts from a remote parent that isn't sampled
- **THEN** the span isn't exported

#### Scenario: An argument without a sampler
- **WHEN** `OTEL_TRACES_SAMPLER_ARG` is `0` and `OTEL_TRACES_SAMPLER` is unset
- **THEN** the app starts, the argument is ignored, and a root span is exported

### Requirement: Invalid configuration fails at load or startup

Validating the config, as configuration loading does, SHALL fail with an error naming the config key for: an endpoint that isn't an `http` or `https` URL with a host; a header name or value that isn't a valid HTTP field name or value, without the value appearing in the error; TLS enabled without an `https` endpoint in the same config; or invalid TLS settings. Every cause other than the endpoint's shape SHALL match an exported sentinel.

#### Scenario: An endpoint without a scheme
- **WHEN** the config sets the endpoint to `collector:4318`
- **THEN** validating the config fails under the endpoint's key

#### Scenario: A header value ending in a newline
- **WHEN** the config sets a header whose value ends in a newline
- **THEN** validating the config fails with the invalid-header-value error, which names the header and not the value

#### Scenario: TLS beside a plaintext endpoint
- **WHEN** the config enables TLS and sets the endpoint to `http://collector:4318`
- **THEN** validating the config fails with the TLS-without-HTTPS error

### Requirement: Settings the module can't build fail startup

For a config that skipped validation, TLS files the module can't read SHALL fail startup.

#### Scenario: A CA file that doesn't exist
- **WHEN** the config enables TLS with a CA file that doesn't exist, beside an `https` endpoint
- **THEN** starting the app fails

### Requirement: A malformed resource environment never fails the app

When `OTEL_RESOURCE_ATTRIBUTES` can't be fully parsed, the resource SHALL keep the attributes that did parse, a warning SHALL be logged, and the app SHALL start.

#### Scenario: An attribute without a value
- **WHEN** `OTEL_RESOURCE_ATTRIBUTES` is `deployment.environment.name=prod,service.name`
- **THEN** the app starts, the resource carries `deployment.environment.name` `prod`, and a warning is logged

### Requirement: Nothing runs in the background before start

The span exporter and its background processing SHALL be created when the app starts, not when it's built. An app that fails before starting SHALL leave no span exporter or background goroutine behind. Spans ended before start SHALL be dropped.

#### Scenario: A later constructor fails
- **WHEN** export is configured and another constructor in the app fails before it starts
- **THEN** no span exporter is built

### Requirement: An unreachable collector never fails the app

Startup SHALL succeed when the collector is unreachable. Failed exports SHALL be logged and SHALL NOT stop the app. On stop, buffered spans SHALL be flushed within three quarters of the time left to stop; a flush or shutdown failure SHALL be logged and SHALL NOT make stopping fail.

#### Scenario: Nothing listening
- **WHEN** the endpoint names a port nothing listens on
- **THEN** the app starts, runs, and stops without error, and a warning about the failed export is logged

#### Scenario: Flushed on stop
- **WHEN** a span ends just before the app stops, with the collector reachable
- **THEN** the collector has received it by the time stopping returns

#### Scenario: A collector that hangs on stop
- **WHEN** the collector accepts connections but never answers, spans are waiting, and the app stops
- **THEN** stopping returns within the timeout, without an error, and a warning is logged

### Requirement: OpenTelemetry's own errors and logs go to the app's logger

Errors the OpenTelemetry SDK reports, and its internal log messages, SHALL be written through the app's injected logger from when the app starts until it stops: errors reported through its error handler and its warnings at warning level, an error carrying the error as an attribute, errors its internal logger reports at error level, informational and debug messages at or below debug level.

#### Scenario: An export failure
- **WHEN** an export fails because the collector refuses the connection
- **THEN** the app's logger receives a warning-level record carrying the error

#### Scenario: An SDK warning at the default level
- **WHEN** the app logs at Info and the SDK logs a warning
- **THEN** the app's logger writes it at warning level

### Requirement: OpenTelemetry's errors reach the app's logger with or without the globals, and on stop

Writing the OpenTelemetry SDK's errors and internal log messages through the app's logger SHALL hold whether or not the globals are installed, and SHALL cover errors from flushing on stop, in whatever order the app lists its modules.

#### Scenario: A flush failure on stop
- **WHEN** a module listed before the telemetry module builds the tracer provider, and the final flush on stop fails
- **THEN** the app's logger receives the error

### Requirement: OpenTelemetry's errors and logs leave a stopped app's logger

After the app stops, the OpenTelemetry SDK's errors and internal log messages SHALL no longer reach its logger. While another app in the process is still running, they SHALL reach that app's logger; with none running, errors and warnings SHALL go to standard error.

#### Scenario: After stop
- **WHEN** the SDK reports an error after the app has stopped, with no other app running
- **THEN** the stopped app's logger receives nothing, and the error is written to standard error

#### Scenario: Another app still running
- **WHEN** two apps run in one process and the one that started last stops
- **THEN** the SDK's errors reach the other app's logger

### Requirement: The app can supply its own tracer provider

When the app supplies a tracer provider, the module SHALL provide that provider unchanged, SHALL build no exporter, SHALL NOT shut the supplied provider down, and SHALL log nothing about the settings it leaves unused, since it can't know which the supplied provider reads itself.

#### Scenario: A supplied provider
- **WHEN** the app supplies a recording provider and `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` names a collector
- **THEN** spans started through the module's provider are recorded by the supplied one, the module sends nothing to the collector, and the supplied provider is still usable after the app stops

#### Scenario: Trace variables beside a supplied provider
- **WHEN** the app supplies a tracer provider and `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` and `OTEL_TRACES_SAMPLER` are set
- **THEN** no warning is logged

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

### Requirement: Log records carry the trace and span ids

The log middleware SHALL add `trace_id` and `span_id`, as lowercase hex strings, to every record logged with a context carrying a valid span context, and SHALL pass every other record on unchanged. It SHALL declare order 500 in the log module's chain, so middleware ordered below it, such as samplers, run before it and middleware ordered above it, such as redactors, see its attributes.

#### Scenario: A record inside a span
- **WHEN** a record is logged with a context carrying a span with trace id T and span id S
- **THEN** the record has `trace_id` T and `span_id` S as hex strings

#### Scenario: A record without a span
- **WHEN** a record is logged with a context that carries no span context
- **THEN** the record has neither attribute

#### Scenario: Its place in the chain
- **WHEN** the log middleware is registered with the log module without an order, beside middleware declaring orders 400 and 600 that each record what they receive, and a record is logged inside a span
- **THEN** the order-400 middleware receives the record without `trace_id`, and the order-600 one receives it with `trace_id`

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

The metric exporter SHALL be built when the meter provider is, so TLS files it can't read SHALL fail building the app, before it starts, rather than starting it, whether or not anything in the app takes the provider.

#### Scenario: A CA file that doesn't exist
- **WHEN** the config enables TLS with a CA file that doesn't exist, beside an `https` endpoint, and the app lists the metric module without taking the meter provider
- **THEN** building the app fails, and the app never starts

### Requirement: An unreachable collector never fails the app's metrics

Startup SHALL succeed when the collector is unreachable. A failed metric export SHALL be logged at warning level through the app's logger and SHALL NOT stop the app or the exports that follow. On stop, the module SHALL collect and export once more, within three quarters of the time left to stop, then shut the exporter down; a failure SHALL be logged and SHALL NOT make stopping fail.

#### Scenario: Nothing listening
- **WHEN** the endpoint names a port nothing listens on
- **THEN** the app starts, runs and stops without error, and a warning about the failed export is logged

#### Scenario: Flushed on stop
- **WHEN** a counter is incremented just before the app stops, with the collector reachable and the default export interval
- **THEN** the collector has received the increment by the time stopping returns

#### Scenario: A collector that hangs on stop
- **WHEN** the collector accepts connections but never answers, and the app stops with a one-second stop timeout
- **THEN** stopping returns within the timeout, without an error

#### Scenario: A dead collector while traces export too
- **WHEN** metrics and traces both export over gRPC, nothing listens at the endpoint, more spans are waiting than one export takes, and the app stops
- **THEN** stopping returns within the timeout, without an error

#### Scenario: Only the traces' collector is dead
- **WHEN** nothing listens at the traces endpoint, the metrics endpoint names a working collector, a counter is incremented, a span has ended, and the app stops
- **THEN** the metrics collector has received the increment by the time stopping returns

#### Scenario: A slow collector on stop
- **WHEN** a counter is incremented, the collector takes a third of the stop timeout to answer the final metric export, and the app stops
- **THEN** the collector has received the increment by the time stopping returns

### Requirement: The app can supply its own meter provider

When the app supplies a meter provider, the module SHALL provide it unchanged, SHALL build no exporter, SHALL NOT shut the supplied provider down, and SHALL log nothing about the settings it leaves unused, since it can't know which the supplied provider reads itself.

#### Scenario: A supplied provider
- **WHEN** the app supplies a recording meter provider and `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` names a collector
- **THEN** measurements made through the module's provider are recorded by the supplied one, the module sends nothing to the collector, and the supplied provider is still usable after the app stops

#### Scenario: Metric variables beside a supplied provider
- **WHEN** the app supplies a meter provider and `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`, `OTEL_METRIC_EXPORT_INTERVAL` and `OTEL_METRIC_EXPORT_TIMEOUT` are set
- **THEN** no warning is logged

#### Scenario: The shared endpoint alone
- **WHEN** the app supplies a meter provider and only the config's endpoint is set
- **THEN** no warning is logged

### Requirement: An invalid sampler variable fails startup

With trace export on and no supplied provider, an `OTEL_TRACES_SAMPLER` naming no accepted sampler, or an `OTEL_TRACES_SAMPLER_ARG` beside a ratio sampler that isn't a number from 0 to 1, SHALL fail startup with an error matching an exported sentinel that names the variable. Both are read as OpenTelemetry reads them: the name trimmed and compared case-insensitively, the argument trimmed. A variable nothing would read SHALL NOT fail startup.

#### Scenario: An unknown sampler
- **WHEN** traces export and `OTEL_TRACES_SAMPLER` is `sometimes`
- **THEN** startup fails with the invalid-sampler error, naming `OTEL_TRACES_SAMPLER`

#### Scenario: A ratio out of range
- **WHEN** traces export, `OTEL_TRACES_SAMPLER` is `traceidratio` and `OTEL_TRACES_SAMPLER_ARG` is `1.5`
- **THEN** startup fails with the invalid-sampler-argument error, naming `OTEL_TRACES_SAMPLER_ARG`, and no span is exported at a fallback ratio

#### Scenario: A ratio that isn't a number
- **WHEN** traces export, `OTEL_TRACES_SAMPLER` is `traceidratio` and `OTEL_TRACES_SAMPLER_ARG` is `NaN`
- **THEN** startup fails with the invalid-sampler-argument error

#### Scenario: A name in another case
- **WHEN** traces export and `OTEL_TRACES_SAMPLER` is ` Always_Off `, with spaces around it
- **THEN** the app starts and no span is exported

#### Scenario: An argument the sampler doesn't take
- **WHEN** traces export, `OTEL_TRACES_SAMPLER` is `always_on` and `OTEL_TRACES_SAMPLER_ARG` is `bogus`
- **THEN** the app starts and every span is exported

#### Scenario: Export off
- **WHEN** no endpoint is configured and `OTEL_TRACES_SAMPLER` is `sometimes`
- **THEN** the app starts

#### Scenario: A supplied provider
- **WHEN** the app supplies a tracer provider and `OTEL_TRACES_SAMPLER` is `sometimes`
- **THEN** the app starts with the supplied provider

### Requirement: Go runtime metrics are exported with the app's metrics

With metric export enabled and no supplied provider, the module SHALL export the Go runtime metrics of OpenTelemetry's
semantic conventions: memory used, bytes and objects allocated, the garbage collector's heap goal, goroutine count,
processor limit, GOGC and scheduling delay, and the memory limit when one is set. It SHALL do so without being asked,
whether or not anything in the app takes the meter provider.

#### Scenario: Listing the module is enough
- **WHEN** an endpoint is configured, the app lists the metric module, nothing in it takes the meter provider, and it
  starts and stops
- **THEN** the collector has received `go.memory.used`, `go.memory.allocated`, `go.memory.allocations`,
  `go.memory.gc.goal`, `go.goroutine.count`, `go.processor.limit`, `go.config.gogc` and `go.schedule.duration`

#### Scenario: A memory limit is set
- **WHEN** metric export is enabled and the process's Go memory limit is 1 GiB
- **THEN** the collector receives `go.memory.limit` with the value 1073741824

#### Scenario: No memory limit
- **WHEN** metric export is enabled and the process has no Go memory limit
- **THEN** the collector receives the other runtime metrics and no `go.memory.limit`

#### Scenario: Over gRPC
- **WHEN** the app wires the metric gRPC exporter, an endpoint is configured, and the app starts and stops
- **THEN** a gRPC metrics service at the endpoint has received `go.goroutine.count` and `go.schedule.duration`

### Requirement: Garbage collection detail is opt-in through the environment

With metric export enabled and no supplied provider, the module SHALL export each of `go.memory.gc.cycles`,
`go.cpu.time` and `go.memory.gc.pause.duration` when `OTEL_GO_X_RUNTIME_METRICS_OPTIN`, a comma-separated list, names
it, and SHALL NOT export it otherwise.

#### Scenario: Named in the variable
- **WHEN** metric export is enabled, `OTEL_GO_X_RUNTIME_METRICS_OPTIN` is
  `go.memory.gc.cycles,go.cpu.time,go.memory.gc.pause.duration`, and a garbage collection has run
- **THEN** the collector receives all three, beside the metrics exported without the variable

#### Scenario: Not named
- **WHEN** metric export is enabled and `OTEL_GO_X_RUNTIME_METRICS_OPTIN` is unset
- **THEN** the collector receives none of the three

### Requirement: A supplied meter provider gets no Go runtime metrics

When the app supplies a meter provider, the module SHALL record no Go runtime metrics through it.

#### Scenario: A supplied provider
- **WHEN** the app supplies a recording meter provider, and starts and stops
- **THEN** the supplied provider has recorded no metric whose name starts with `go.`

### Requirement: Metric settings are checked whether or not the provider is taken

Without a supplied provider, listing the metric module SHALL be enough for a metric setting it rejects to fail startup,
whether or not anything in the app takes the meter provider.

#### Scenario: An unsupported exporter in an app that records nothing
- **WHEN** the app lists the metric module, nothing in it takes the meter provider, no endpoint is configured, and
  `OTEL_METRICS_EXPORTER` is `prometheus`
- **THEN** startup fails with the unsupported-exporter error, naming `prometheus`
