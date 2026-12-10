# Design

## Context

See proposal.md, Why. Today the telemetry module reads its operator settings in two layers: `telemetry.Config` (endpoint, headers, TLS) and `trace.Config` (sampler, argument) win over the `OTEL_*` variables. Where a field is empty, the module passes no option, and the SDK reads the variable itself (docs/telemetry.md, "Config over the environment"). The module reads only a few variables directly. `Enabled` reads the endpoint variables and `OTEL_SDK_DISABLED`, and fails startup on values the SDK would drop. `warnUnused` in each signal checks the per-signal variables for being set.

The SDK (`go.opentelemetry.io/otel/sdk` v1.47.0, `trace/provider.go` and `trace/sampler_env.go`) reads `OTEL_TRACES_SAMPLER` when the provider is built without `WithSampler`:
- It trims and lowercases the name, and trims the argument.
- It ignores an argument the sampler doesn't take.
- On a bad value it calls `otel.Handle` and falls back: an unknown name becomes `parentbased_always_on`, and a bad or out-of-range ratio becomes 1.0.

`trace.New` builds the provider before start, and `telemetry.NewErrorSink` installs the app's logger only on start. So that error goes to OpenTelemetry's default handler on standard error, not the app's logger.

## Goals / Non-Goals

**Goals:**
- No warning that depends on guessing what a supplied provider reads.
- A bad sampler setting still stops the app, as a bad sampler config did and a bad endpoint variable does.

**Non-Goals:**
- Changing `telemetry.Config` or how the endpoint, headers or TLS are resolved.
- Warning when an app supplies both providers and `telemetry.Config` is wholly unused. 0.6.1 doesn't warn there either, and doing so would mean guessing at app intent again.
- Installing the error sink earlier so the SDK's build-time errors reach the app's logger. The check below makes the sampler case moot, and the sink's start-to-stop window is its own design.

## Decisions

### 1. No unused-settings warning for a supplied provider, in either signal

Both `warnUnused` functions go. Once `trace.Config` is gone, every setting they checked is an `OTEL_*` variable. Telemetry can't know whether a supplied provider reads it, and the providers apps actually supply (dd-trace-go's, or one built on the SDK) do.

Alternatives:
- Keep the checks with a way to turn them off: wiring that exists only to silence a false positive.
- Recognise known provider types: couples telemetry to vendors and still guesses for the rest.

### 2. Drop `trace.Config`; keep `telemetry.Config`

`OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG` express exactly what `trace.Config` did, and the SDK already parses them. Dropping the Config also deletes the sampler builder and the rule that the argument must travel with a config sampler.

`telemetry.Config` stays for two reasons:
- Its TLS settings re-read a rotating key pair through tlsconfig, whereas the SDK loads `OTEL_EXPORTER_OTLP_CERTIFICATE` and its siblings once.
- A CLI tool supplies it in code, where the alternative is setting environment variables from inside the process.

This makes the sampler operator config that never passes through configloader. That pulls against the constitution's "if an operator could change it, it's a Config field". Saif decided to accept that on 2026-12-10. The constitution's telemetry exception gains a clause saying so, so a later review doesn't flag the sampler as a violation.

The CLI-tool argument cuts the other way for the sampler. A CLI tool loses `fx.Supply(trace.Config{Sampler: …})`, and its only in-code route left is supplying a whole provider. That's accepted: the default `parentbased_always_on` samples every root span, which is what a CLI tool wants. A developer-wiring sampler hook can come later, if a tool ever needs another sampler.

Alternatives:
- Drop both Configs: loses TLS rotation for long-running pods.
- Keep `trace.Config` and warn only about it: keeps a second route to the same setting, plus the warning and its tests, for no capability the environment lacks.

### 3. `trace.New` fails on a sampler variable the SDK would reject

With export on and no supplied provider, `trace.New` checks the two variables before building the provider:
- The name, trimmed and lowercased, must be one of the six.
- For the two ratio samplers, a non-empty trimmed argument must parse as a float from 0 to 1.

Two edges follow the SDK, with one exception:
- A name that's empty after trimming counts as unset, as the SDK treats it.
- `NaN` is rejected, which is the exception. The SDK accepts it, because `ParseFloat("NaN")` passes both of its range checks; today's `ratio()` guards it with `math.IsNaN`, and the check keeps that guard.

Anything else fails with the existing sentinel, wrapped in `CheckProtocol`'s shape to name the variable and the value, e.g. `invalid sampler: OTEL_TRACES_SAMPLER is "sometimes"`. Unlike an endpoint, a sampler name or ratio can't carry a credential, so the operator sees what they typed. An argument beside a sampler that takes none, or with no sampler, is left alone, since the SDK ignores it too. Nothing is checked when export is off or a provider is supplied, since nothing built by the module would read the variables. This follows docs/telemetry.md's rule of checking only what will actually be read.

The check lives in `telemetry/trace`, not the core: only the trace signal has a sampler.

It's a small copy of the SDK's parsing, which the pet-peeve list warns about. It's accepted for the same reason `Enabled` checks the endpoint: the SDK's fallback for a bad ratio is sampling everything, which costs money at volume, and its error lands on standard error before the app's logger is installed. Saif chose this over leaving it to the SDK on 2026-12-10.

To keep the copy honest, a test builds a provider for each accepted name, and for each ratio sampler with a valid argument, through the module. It captures what the SDK reports through `otel.Handle` by installing a recording logger with `telemetry.InstallErrorSink`, rather than swapping the global handler by hand, and asserts nothing is reported. The coverage is one-way:
- A future SDK that drops or renames a sampler the module accepts fails this repo's tests rather than drifting silently.
- A sampler the SDK adds, such as `jaeger_remote` or `xray` from the OpenTelemetry spec, would be rejected by the check until it's added. That's loud at startup, so it's accepted.

Alternative: leave it to the SDK. That means no code, but a typo silently samples 100% and reports only to standard error.

### 4. Sentinels

`ErrInvalidSampler` and `ErrInvalidSamplerArg` stay exported. Their messages become "invalid sampler" and "invalid sampler argument", with no config key, and the wrap adds the variable and value. Their godoc lists the six accepted names and says a ratio is from 0 to 1. `ErrSamplerArgWithoutSampler` and `ErrSamplerArgUnused` go: OpenTelemetry says to ignore those cases, and the SDK does.

### 5. Version: telemetry 0.7.0

Removing exports is breaking. Before 1.0 the constitution takes that as a minor bump, and gorelease's floor demands at least that. 0.6.2 can't carry it.

## Risks / Trade-offs

- [An app upgrades and removes its `Trace` field to compile, but the operator's sampler setting is left behind.]
  - Left in the config file: the load fails with configloader's `ErrUnknownKeys`, so it's loud.
  - Set through configloader's `<APP>_TRACE_SAMPLER` or `<APP>_TRACE_SAMPLER_ARG`: nothing reads it any more, and the sampler silently falls back to `parentbased_always_on`.
  
  → The README's Configuration section and the PR description, which becomes the release notes, tell operators to move both the `trace:` section and the `<APP>_TRACE_*` variables to `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG`.
- [The accepted-name list drifts from the SDK's.] → The test in decision 3 runs every name through the real SDK.
- [Removing the sampler config breaks scaffolded apps when they bump telemetry.] → The scaffold moves in the follow-up below, and the compile error names `trace.Config`, so the break is loud, not silent.

## Migration Plan

1. Merging this change releases `telemetry/v0.7.0` through CI.
2. A follow-up pull request moves `skills/create-go-project` to telemetry v0.7.0: it drops `Trace trace.Config` and its `ValidateField` call from the scaffold's operator config. Per the repo's skill rule, it's verified by scaffolding from the SKILL.md and running the scaffold's gates. It can't land with this change, since the scaffold pins a published version.
3. Apps supplying their own providers upgrade to v0.7.0 to drop the warning. Operators move a `trace:` section, and any `<APP>_TRACE_SAMPLER` or `<APP>_TRACE_SAMPLER_ARG`, to `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG`.
4. Rollback: pin telemetry v0.6.1 and restore the `trace:` section.

Durable rationale for docs/telemetry.md is written in this change, not at archive: why the sampler is environment-only, why the module checks the sampler variables, and why a supplied provider gets no warning (tasks 1.3 and 2.4).

## Review fixes

Implementation review, round 1 (2026-12-10), all nits:

1. `checkSampler` trims `OTEL_TRACES_SAMPLER` once, before the switch, so `ErrInvalidSampler` quotes the trimmed name as `ErrInvalidSamplerArg` quotes the trimmed argument. Two test cases with surrounding spaces pin both messages.
2. `TestInvalidSamplerFailsStartup` no longer asserts that the collector received nothing: the app is only built, never started, so that assertion couldn't fail. The sentinel and the variable in the message carry the test.
3. The godoc of both `New`s, `checkSampler` and trace's `ErrUnsupportedProtocol` links the symbols it names, as the constitution asks of touched code.
4. telemetry/README.md's intro and the Configuration section's opening sentence say the sampler comes only from the environment.
5. docs/telemetry.md no longer calls the sampler check the one copy of the SDK's parsing: the endpoint and exporter checks copy some too, and it says so.

## Outcome

Shipped as designed. These are the points not covered above:

- The review raised one more point: `OTEL_TRACES_SAMPLER_ARG` set without a sampler is ignored, so an operator who forgets the sampler gets `parentbased_always_on` and samples every root span, with no log line. Saif decided on 2026-12-10 to keep it as specified, ignored without a warning, as OpenTelemetry says. A warning would land on standard error, logged before the app's logger is installed.
- Deviation: the README's migration note says "the trace package's Config" instead of naming the type, so task 2.4's grep for the removed type comes back empty.
- Open follow-up: move `skills/create-go-project` to telemetry v0.7.0 and drop `Trace trace.Config` from its scaffold, once this releases.
