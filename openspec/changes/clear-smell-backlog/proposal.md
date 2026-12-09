# Proposal

## Why

A read-only review on 2026-10-20 parked a backlog of smells across the foundational modules. Re-checked against main at 5158840 on 2026-12-08: one item is fixed (gorelease's cancel handling), the rest still hold. Several are failures a caller can't match because they have no exported sentinel, one is a config check that silently ignores what the operator set, and the rest are duplicated code, stale docs and nits the constitution's own rules flag. Clearing them before more modules build on these keeps the patterns the next modules copy clean.

## What Changes

- kernelrun: a recovered runner panic matches a new `ErrPanicked`; the three runner-check failures also match a new umbrella `ErrCheck`, with their messages unchanged. Its repeated-result-tag test asserts what the failure says; a duplicate test goes; scattered declarations are grouped.
- kernel: matches `kernelrun.ErrCheck` instead of hand-listing three sentinels; drops an unreachable nil-logger branch; its Options panic message names `New`; its three near-identical help tests become one table; its README names `ErrCheck` and drops its "Moving from kernel 0.1.0" history section.
- configloader: its documented failures get sentinels: `ErrUnsupportedFormat` (an extension viper doesn't know, or one it knows but can't decode), `ErrUndecodableValue` (any value that doesn't decode as its type, numbers and text-decoded types alike), `ErrUnexportedEmbedded`, `ErrInvalidEntryName`. It uses configvalidator's exported entry-name and tag-option helpers instead of its own copies.
- configvalidator: exports the entry-name rule and tag-option parse configloader copies; parenthesises a mixed `||`/`&&`; docs/config.md names the exports.
- tlsconfig: a client config setting `ca` with `insecure_skip_verify` fails validation with a new `ErrCAUnused`, as the server already rejects an unused client CA; client and server share their Enabled/Validate/options prologue; a roundabout `!supported` is simplified; godocs broken mid-paragraph are re-flowed; the README and docs/tls.md stop describing the CA as ignored under skipped verification.
- amqpclient: one test case built a client config with both `ca` and `insecure_skip_verify`; it drops the CA so it passes under either tlsconfig version.
- telemetry: the README gains the missing `trace.Exporter` and `metric.Exporter` field rows and missing Params fields, corrects `ErrUnsupportedExporter`'s description and a repeated phrase; the `fx.Invoke(func(ErrorSink){})` gets a comment saying it builds and installs the sink even when no signal depends on it.
- cli: the README's With fx section uses `kernelrun.Run` instead of hand-written Start/wait/Stop; the re-exec test setup is shared.
- tools/release: one "which majors" helper; the test-only `Workspace.Owner` goes; `"%w, not %q"` errors take the constitution's `"%w: %q"` shape; a shadowed `marker` is renamed; `serialGuard`'s 20ms sleep becomes a deterministic barrier.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `kernelrun`: runner panics and runner-check failures are matchable by sentinels.
- `configloader`: its documented load failures are matchable by sentinels.
- `tlsconfig`: a client CA set beside skipped verification is a config error.

The rest changes no behaviour a spec describes.

## Impact

- `kernelrun` 0.5.0 to 0.6.0: new exports `ErrPanicked`, `ErrCheck`; error messages unchanged.
- `config/configvalidator` 0.3.0 to 0.4.0: new exports (entry-name and tag-option helpers).
- `tls/tlsconfig` 0.3.0 to 0.4.0: new export `ErrCAUnused`; a client config with `ca` and `insecure_skip_verify` that loaded before now fails, a behaviour change users see.
- `amqp/amqpclient` 0.1.0 to 0.1.1: test only.
- `telemetry`, `cli`: patch bumps, docs, comments and tests only.
- `kernel` 0.5.0 to 0.6.0 (go.mod raises kernelrun to a new minor): internals and README.
- `config/configloader` 0.4.0 to 0.5.0: new exports (four sentinels); go.mod raises configvalidator.
- `tools/release`: no version; internal.
- Two pull requests by release tier: kernelrun, configvalidator, tlsconfig, amqpclient, telemetry, cli and tools/release first; kernel and configloader once kernelrun and configvalidator are published.
