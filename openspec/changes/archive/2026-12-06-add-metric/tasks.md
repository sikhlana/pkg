# Tasks

## 1. Shared OTLP plumbing in the core

- [x] 1.1 Move `ProtocolHTTPProtobuf`, `ProtocolHTTPJSON` and `ProtocolGRPC` into the `telemetry` package, and leave constants in `telemetry/trace` with the same names that point at the core's. Verify `go doc ./trace` still lists them.
- [x] 1.2 Move the protocol check into the core as `CheckProtocol(signal, protocols)`, with `ErrUnsupportedProtocol` in `telemetry/errors.go` and a godoc naming the per-signal and generic variables. It reads `OTEL_EXPORTER_OTLP_<signal>_PROTOCOL`, then the generic variable. `trace.ErrUnsupportedProtocol` becomes `= telemetry.ErrUnsupportedProtocol`. Verify with a core test per signal name and a trace test showing `errors.Is` matches both names.
- [x] 1.3 Add `Config.EndpointURL(path)`, switch trace's HTTP exporter to it, and make `Config.Endpoint`'s godoc name both signals' paths. Verify with a core test for endpoints with and without a trailing slash; trace's `TestExportsOverHTTP` still passes.
- [x] 1.4 Add an optional `metric.MeterProvider` to `globalsParams` and set the global in `InstallGlobals` when one is present. Verify with tests for the "Opted in with metrics", "Opted in without metrics" and "Left in place on stop" scenarios.
- [x] 1.5 Narrow trace's `warnUnused` to `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` and the sampler. Verify with tests for the modified supplied-tracer-provider scenarios, including "The config's endpoint alone".
- [x] 1.6 Update `telemetry/README.md`: the telemetry Exported Members for the new core exports and `InstallGlobals`'s meter provider, and the trace section's description of the unused-settings warning. Verify the tables have every new export, with no backticks in cells and equal column counts.

## 2. Dependencies

- [x] 2.1 Add `go.opentelemetry.io/otel/metric` (promoted from indirect), `go.opentelemetry.io/otel/sdk/metric`, `otlpmetrichttp` and `otlpmetricgrpc` to `telemetry/go.mod` at the release the trace packages use, then `go mod tidy`. Verify `go build ./...` succeeds and `git diff telemetry/go.mod` shows only these requirements and their indirect dependencies.

## 3. telemetry/metric

- [x] 3.1 Add `metric/exporter.go`: `ExporterProvider`, `Exporter`, `NewHTTPExporter` (`EndpointURL("v1/metrics")`, headers, TLS and plaintext as trace does), and `AsExporter`/`WithExporter`. Verify with a test against an HTTP collector on 127.0.0.1:0, the headers scenario, the TLS private-CA scenario, and the protocol-mismatch scenarios through the core's check.
- [x] 3.2 Add `metric/metric.go`, the package doc and `New`:
  - return the supplied provider, with a warning about `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`, `OTEL_METRIC_EXPORT_INTERVAL` and `OTEL_METRIC_EXPORT_TIMEOUT` when set;
  - otherwise a noop provider when `Enabled("METRICS")` is false;
  - otherwise the exporter, a ManualReader with the exporter's temporality and aggregation, and the app's SDK provider with the resource;
  - an OnStart that builds the internal provider, whose PeriodicReader is fed by the unexported Producer bridge;
  - an OnStop that shuts down the internal provider, then the app's, logging failures at Warn.

  Verify with tests for: nothing configured, the exporter variable `none`, unsupported exporter, malformed metrics endpoint variable, `OTEL_SDK_DISABLED`, the per-signal and config-wins endpoint scenarios, resource, a short interval, a malformed interval (an error-level record naming the variable), measurement before start, flushed on stop, a collector that hangs on stop, nothing listening, supplied provider, and shared endpoint alone. Run the export tests with `OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE` unset and set to `delta`.
- [x] 3.3 Add the build-failure test: TLS enabled with a missing CA file beside an `https` endpoint fails building the app, and `Start` is never reached. Verify it passes.
- [x] 3.4 Add `metric/module.go` with `Module` (`fx.Module("telemetry/metric", fx.Provide(New))`) and the `AsMeterProvider`/`WithMeterProvider` pair. Verify with an fxtest run of the real Module with `telemetry.Module` and supplied dependencies.
- [x] 3.5 Add the "later constructor fails" test: with export configured, a failing constructor after `New` leaves no goroutine started by the module and no connection attempted. Verify it passes with the HTTP exporter.
- [x] 3.6 Update `telemetry/README.md`:
  - a telemetry/metric Exported Members section;
  - a note in Configuration that metrics use the shared Config and the `OTEL_METRIC_EXPORT_*` variables;
  - With fx usage listing `metric.Module`.

  Verify every export in `go doc -all ./metric` has a row.

## 4. telemetry/metric/otlpgrpc

- [x] 4.1 Add `metric/otlpgrpc/otlpgrpc.go` with `New` (endpoint, headers, TLS credentials, plaintext dial option as trace's otlpgrpc does) and `ProvideExporter`. Verify with the "gRPC when wired" scenario against a gRPC metrics service on 127.0.0.1:0, and the "HTTP asked for, gRPC linked" protocol mismatch.
- [x] 4.2 Run task 3.5's later-constructor test with the gRPC exporter. If it finds goroutines from the gRPC client, stop and revisit design.md Decision 2 with Saif before working around it.
- [x] 4.3 Add the telemetry/metric/otlpgrpc rows to `telemetry/README.md`'s Exported Members. Verify the table format.

## 5. Docs and version

- [x] 5.1 Update the root `README.md` telemetry row to mention OTLP metric export. Verify the table's column counts.
- [x] 5.2 Update the Purpose of `openspec/specs/telemetry/spec.md` to cover metrics. Verify `openspec validate add-metric --strict` passes.
- [x] 5.3 Bump `telemetry/VERSION` minor (0.5.0 to 0.6.0): new exports in the core and new packages. Verify the file holds `0.6.0`.

## 6. Verification

- [x] 6.1 In `telemetry/`: `modernize -fix ./...`, `golangci-lint run --fix ./...`, a no-fix `golangci-lint run ./...` if files changed, `go test ./...`, then `govulncheck ./...`. Verify every step exits 0.
- [x] 6.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 6.1 and 6.2 until both pass.

## 7. Review fixes

- [x] 7.1 Document in `metric.New`'s godoc and the telemetry/metric README section that the returned provider's `ForceFlush` doesn't export, and record it in design.md's Risks. Verify the godoc and README say so.
- [x] 7.2 Make the gRPC note in `metric.New`'s godoc its own sentence, and rewrap the comments this change edited (`metric.New`, `telemetry.Module`, `telemetry.InstallGlobals`, `trace.New`) at 120 columns. Verify no touched Go file has a line over 120 characters.
- [x] 7.3 Re-run task 6.1's chain and task 6.2's sweep. Verify every step exits 0.
