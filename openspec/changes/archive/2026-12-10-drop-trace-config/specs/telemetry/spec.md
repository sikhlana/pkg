# Spec Delta

## ADDED Requirements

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

## MODIFIED Requirements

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

### Requirement: Settings the module can't build fail startup

For a config that skipped validation, TLS files the module can't read SHALL fail startup.

#### Scenario: A CA file that doesn't exist
- **WHEN** the config enables TLS with a CA file that doesn't exist, beside an `https` endpoint
- **THEN** starting the app fails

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

## REMOVED Requirements

### Requirement: An invalid sampler fails validation

**Reason**: The config no longer has a sampler setting, so there's nothing to validate at load. A bad sampler variable fails startup instead (see "An invalid sampler variable fails startup").

**Migration**: Move `trace.sampler` and `trace.sampler_arg`, whether set in the config file or through the app's `<APP>_TRACE_SAMPLER` and `<APP>_TRACE_SAMPLER_ARG`, to `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG`, and drop the `trace` section and its `Validate` call from the app's config.
