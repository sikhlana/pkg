# Tasks

## 1. No warning for a supplied provider

- [ ] 1.1 In `telemetry/metric/metric.go`, delete `warnUnused` and its call in `New`, and drop the warning from `New`'s godoc. Replace `TestSuppliedProviderUnusedSettings` and the warning assertions in the supplied-provider test with tests for the meter requirement's scenarios: no warning with `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`, `OTEL_METRIC_EXPORT_INTERVAL` and `OTEL_METRIC_EXPORT_TIMEOUT` set, and none with only the config's endpoint. Verify with `go test -race -run Supplied -v ./metric/` from `telemetry/`, seeing the tests run and pass.
- [ ] 1.2 In `telemetry/trace/trace.go`, delete `warnUnused` and its call in `New`, and drop the warning from `New`'s godoc. Replace `TestSuppliedProviderUnusedSettings` and the warning assertions with tests for the tracer requirement's scenarios: no warning with `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` and `OTEL_TRACES_SAMPLER` set, none with only `OTEL_EXPORTER_OTLP_ENDPOINT`, and none with only the config's endpoint. Verify with `go test -race -run Supplied -v ./trace/`, seeing them run and pass.
- [ ] 1.3 Update the docs for the warning's removal:
  - `telemetry/README.md`: the two `Params.Logger` rows, and "Your own provider" plus its metric counterpart.
  - `docs/telemetry.md`:
    - The "a few more … are only checked for being set" clause in "Config over the environment".
    - In "The provider seam": "which settings count as unused", and the settings-are-logged sentences, which become why a supplied provider gets no warning.
  - Verify with `git grep -n -i 'unused' telemetry/README.md docs/telemetry.md`, which no longer describes a supplied-provider warning.

## 2. Sampler from the environment only, checked at startup

- [ ] 2.1 In `telemetry/trace`:
  - Delete `config.go`, `config_test.go`, `Params.Config`, `ErrSamplerArgWithoutSampler` and `ErrSamplerArgUnused`.
  - Reword the messages of `ErrInvalidSampler` and `ErrInvalidSamplerArg` to "invalid sampler" and "invalid sampler argument". Their godoc lists the six accepted names and says a ratio is from 0 to 1 (design.md, decision 4).
  - Update the godoc of `New`, `Params` and the package to describe environment-only sampling.
  - Verify that `go build ./...` passes from `telemetry/`. The tests compile again after 2.2.
- [ ] 2.2 Rewrite the trace tests that set `Config.Sampler` to use `t.Setenv`, and delete the ones testing config-only validation (such as `TestUnvalidatedSamplerFailsStartup`). Cover the scenarios of "Samplers follow OpenTelemetry's names" and "The sampler and its argument come together". Verify that `go vet ./...` and `go test -race -v ./trace/` pass, and that `git grep -n 'trace\.Config\|Config{Sampler' -- 'telemetry/*.go'` is empty.
- [ ] 2.3 Add the sampler-variable check to `trace.New` (design.md, decision 3), run only when building an SDK provider.
  - It fails with `ErrInvalidSampler` or `ErrInvalidSamplerArg`, wrapped to name the variable and its value.
  - Add tests for every scenario of "An invalid sampler variable fails startup", using `errors.Is` on the sentinel and checking the variable name in the message.
  - Add the drift test. It builds a provider for each accepted name, and for each ratio sampler with a valid argument, captures `otel.Handle` reports through `telemetry.InstallErrorSink` with a recording logger, and asserts none.
  - Verify with `go test -race -run 'Sampler' -v ./trace/`, seeing them run and pass.
- [ ] 2.4 Update the docs for environment-only sampling:
  - `telemetry/README.md`:
    - Remove the `trace.Config` section and the removed members' rows. Move its "Timeouts, compression, batching and the protocol have no Config fields" sentence somewhere it survives.
    - Reword `New`, `ErrInvalidSampler` and `ErrInvalidSamplerArg`.
    - Fix line 13's "a sampler they can't build" note.
    - Drop `trace.Config` from the service usage, its `sampler:` YAML and the CLI tool's `fx.Supply(trace.Config{...})`.
    - Say that the sampler now comes from `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG`, with a migration note: move a `trace:` section and any `<APP>_TRACE_SAMPLER` or `<APP>_TRACE_SAMPLER_ARG` to those variables.
  - `docs/telemetry.md`:
    - Rewrite the "The module doesn't parse those variables" paragraph in "Config over the environment". It should name every variable the module reads or checks, and point at the sampler paragraph for the one deliberate copy of the SDK's parsing.
    - Rewrite the sampler paragraph to say why the sampler is environment-only and why the module checks its variables (design.md, decisions 2 and 3).
    - Fix the sampler mention in "A down collector never fails the app".
  - Verify that `git grep -n 'trace\.Config\|Config{Sampler' telemetry/README.md` is empty, and that `git grep -n -i 'sampler\|parse' telemetry/README.md docs/telemetry.md` shows only current text.
- [ ] 2.5 Amend the telemetry exception under "Config vs developer-time wiring" in `openspec/config.yaml` with one clause saying the trace sampler comes only from `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG` (design.md, decision 2; approved by Saif 2026-12-10). Verify with `openspec validate drop-trace-config --strict` and `git diff openspec/config.yaml` showing only that clause.

## 3. Version and verification

- [ ] 3.1 Bump `telemetry/VERSION` from 0.6.1 to 0.7.0, a minor bump for removed exports before 1.0. Verify with `cat telemetry/VERSION`.
- [ ] 3.2 Run the constitution's chain on telemetry: `make -C telemetry fix`, `make -C telemetry lint` (re-run after any fix changed files), `make -C telemetry test` (the full `go test -race ./...`) and `make -C telemetry vulncheck`. Verify that each exits 0.
- [ ] 3.3 Run `make sweep` (`go test -short ./...` across every module in `go.work`). Verify that it exits 0; if it fails, fix it and repeat 3.2 and 3.3 until both pass.

## Workflow follow-up

- After merge releases `telemetry/v0.7.0`: a follow-up pull request moves `skills/create-go-project` to v0.7.0 and drops `Trace trace.Config` from its scaffold's operator config, verified by scaffolding and running the scaffold's gates (design.md, Migration Plan).
