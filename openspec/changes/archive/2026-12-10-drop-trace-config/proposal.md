# Proposal

## Why

When the app supplies its own tracer or meter provider, `trace.New` and `metric.New` warn that some `OTEL_*` variables are unused. Telemetry can't know which variables a supplied provider reads, and the common ones do read them: dd-trace-go's providers, and any provider an app builds on the OpenTelemetry SDK. So the warning is usually false, and an app that supplies dd-trace-go's providers logs it on every start.

The only setting a supplied provider truly leaves unused is `trace.Config`'s sampler. That Config duplicates `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG`, which the SDK already reads. Dropping it removes the last reason for the warning, and leaves the sampler to the variables the OpenTelemetry ecosystem documents.

## What Changes

- A supplied tracer or meter provider no longer triggers any warning about unused settings.
- **BREAKING**: `trace.Config` goes, along with `Params.Config`, the `Sampler` type and its constants, and the `ErrSamplerArgWithoutSampler` and `ErrSamplerArgUnused` sentinels. The sampler comes only from `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG`, read by the SDK. An operator who set the sampler in the config file, or through configloader's `<APP>_TRACE_SAMPLER` and `<APP>_TRACE_SAMPLER_ARG`, moves it to those variables.
- A sampler variable the SDK would reject fails startup when the module builds its provider, as a bad endpoint variable already does. The SDK would otherwise fall back to a default, and a bad ratio would mean sampling everything. `ErrInvalidSampler` and `ErrInvalidSamplerArg` stay, and now name the variable instead of a config key.
- An argument without a sampler, or beside a sampler that takes none, is ignored as OpenTelemetry specifies, no longer rejected.
- `telemetry.Config` (endpoint, headers, TLS) is unchanged. Its TLS settings re-read rotating key pairs, which the SDK's TLS variables can't.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `telemetry`: the sampler leaves the config-over-environment rule and comes only from the environment. A bad sampler variable fails startup in place of a bad sampler config failing validation. A supplied tracer or meter provider no longer triggers a warning.

## Impact

- `telemetry`: exported API changes in `telemetry/trace`: `Config`, `Config.Validate`, `Params.Config`, `Sampler` and its six constants, `ErrSamplerArgWithoutSampler` and `ErrSamplerArgUnused` are removed. `ErrInvalidSampler` and `ErrInvalidSamplerArg` change meaning. `telemetry/metric` changes only internally (the warning goes). The core `telemetry` package and both `otlpgrpc` subpackages don't change. Breaking before 1.0, so a minor bump to 0.7.0.
- `openspec/config.yaml`: the constitution's telemetry exception gains a clause saying the trace sampler comes only from `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG`.
- `skills/create-go-project`: its scaffold pins telemetry v0.6.0 and puts `trace.Config` in the operator config. It moves to v0.7.0 in a follow-up once this releases (see design.md, Migration Plan).
- Apps that supply their own providers drop the warning by moving to v0.7.0. Operators who set the sampler through the app's config, in the file or through `<APP>_TRACE_SAMPLER` and `<APP>_TRACE_SAMPLER_ARG`, move it to the `OTEL_*` variables at the same time.
