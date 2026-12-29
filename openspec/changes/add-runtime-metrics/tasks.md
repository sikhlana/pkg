# Tasks

One pull request (design, Migration Plan), touching `telemetry` only. No mocked interface or README overview paragraph
changes, so there's no `go generate` task and `cmd/pkg`'s baked values stay as they are (checked in 3.2).

## 1. Dependencies

- [x] 1.1 In `telemetry/go.mod`, move every direct `go.opentelemetry.io/otel` requirement, the four OTLP exporters
  included, from v1.47.0 to v1.48.0, then run `make -C telemetry fix`. In the trial, `go get` refused the exporters at
  v1.48.0 and `go mod edit -require` followed by `go mod tidy` worked. In `telemetry/README.md`, drop
  `OTEL_EXPORTER_OTLP_INSECURE` from the Config table's `tls` row, since 1.48 lets the endpoint's scheme beat it, and
  add `OTEL_METRIC_EXPORT_MAX_BATCH_SIZE` to the metric variables the SDK reads, described as its godoc does. Add that
  variable to the ones both `setup` helpers empty, in `telemetry/metric` and `telemetry/metric/otlpgrpc`. Done when no
  `go.opentelemetry.io/otel` line names v1.47.0, the `tls` row no longer names `OTEL_EXPORTER_OTLP_INSECURE`, and `make
  -C telemetry test` passes with no other change, also with `OTEL_METRIC_EXPORT_MAX_BATCH_SIZE=1` in the shell.

## 2. Runtime metrics

- [x] 2.1 Register the instrumentation in `metric.New` (design Decisions 1 and 4), adding
  `go.opentelemetry.io/contrib/instrumentation/runtime` v0.73.0, with `New`'s godoc saying what it exports and that a
  supplied provider gets none. Write the tests first (Decision 6), teaching the HTTP collector's helper to record
  histogram names and adding `OTEL_GO_X_RUNTIME_METRICS_OPTIN` to the variables both `setup` helpers empty, in
  `telemetry/metric` and `telemetry/metric/otlpgrpc`: the spec's memory limit, no memory limit, over gRPC and supplied
  provider scenarios, and both scenarios of "Garbage collection detail is opt-in through the environment". Change
  `TestExportsOverGRPC` to look for its counter among the metrics received. Done when they pass, also with the variable
  set in the shell that runs them, and every other existing test passes unchanged.
- [x] 2.2 Make `metric.Module` build the provider (Decision 2), with its godoc saying so and a comment on the invoke
  giving the reason, as `telemetry.Module`'s has. Write the tests first: "Listing the module is enough", "An unsupported
  exporter in an app that records nothing", and `TestBuildFailure` no longer taking the meter provider. Done when all
  three fail without the invoke and pass with it.
- [x] 2.3 Update `telemetry/README.md`, leaving the overview paragraph alone, since `cmd/pkg` bakes it in:
  - Configuration: the metrics exported by default; the three behind `OTEL_GO_X_RUNTIME_METRICS_OPTIN`, and that they're
    what ties a latency spike to garbage collection; the 15-second refresh, so an export interval of 15 seconds or less
    repeats values; and, for the histograms, the bucket count, the fixed cumulative temporality and percentiles over
    averages. Correct the sentence on unsupported exporters: when the module builds the provider, they fail startup
    whether or not an endpoint is set.
  - "Migrating from an earlier version": both upgrade steps from design's Migration Plan, the instrumentation's `Start`
    to remove, since values double with it, and the endpoint schemes to change.
  - Exported Members: the rows for `Module`, `New` and `Params.Supplied`.
  - Your own provider: that it gets no runtime metrics, and both halves of adding them (Decision 4), with what's missing
    when the app can't configure the reader.
  - Starting and stopping: that listing `metric.Module` builds the provider and exports on stop from every command that
    shares it, and `OTEL_METRICS_EXPORTER=none` for one that shouldn't.

  Done when `make -C telemetry lint` passes its README check, and the code shown for a supplied provider compiles in a
  copy under `.scratch/`.
- [x] 2.4 Bump `telemetry/VERSION` to 0.9.0 (minor: raised requirements, and more is exported).

## 3. Verification

- [x] 3.1 Run the constitution's chain on `telemetry`: `make -C telemetry fix`, `lint` (rerun without fixes if files
  changed), `test` (the full suite under `-race`) and `vulncheck`. Done when each passes; failures are fixed and the
  chain rerun from `fix`.
- [x] 3.2 Run `make check-generated`, so `cmd/pkg`'s baked values are confirmed unchanged. Done when it passes.
- [x] 3.3 Run `make check-scaffold`, since the `http-service` scaffold lists `metric.Module` and this changes what it
  builds at startup. It needs the network. Done when it passes.
- [x] 3.4 Run `make sweep` from the repository root. If it fails, fix it and repeat 3.1 to 3.4 until they all pass.

## 4. Review fixes

- [x] 4.1 Limit the final metric export to a quarter of the time left to stop (design Decision 7), with `New`'s godoc
  saying so. Write the tests Decision 7 names first: the stub exporter's deadline, the end-to-end one in
  `telemetry/metric/otlpgrpc` with metrics stopping first, and `TestCollectorHangsOnStop` requiring no error. Done when
  all three fail without the limit and pass with it. (5.1 replaces the quarter.)
- [x] 4.2 In `telemetry/README.md`'s migration steps for 0.8.0, without counting them: say the instrumentation's `Start`
  must also go when it's called with no provider under `telemetry.InstallGlobals`; add that an app taking no meter
  provider now fails startup on the metric settings design's Migration Plan lists, with the remedies there; and add that
  stopping with the collector down now waits for the HTTP trace exporter, up to `OTEL_EXPORTER_OTLP_TIMEOUT`.
- [x] 4.3 In the README's "Your own provider", pass the resource `telemetry.Module` provides to the example's meter
  provider, so its metrics carry the app's service name. Done when the example, run from a copy under `.scratch/` in an
  app with `telemetry.WithServiceName("notary")`, exports `service.name` `notary`.
- [x] 4.4 In the README's "Starting and stopping", describe the limit in place of the metric export holding the stop
  until its timeout, ask for a stop timeout at least a third above `OTEL_EXPORTER_OTLP_TIMEOUT`, and tell commands that
  must exit quickly to lower that variable. Done when nothing in the README or `New`'s godoc still says that a collector
  that never answers makes stopping return fx's deadline error, and `make -C telemetry lint` passes.
- [x] 4.5 Run 3.1 to 3.4 again. Done when each passes.

## 5. Review fixes, round 2

- [x] 5.1 Replace the quarter with design Decision 7 as it now reads: the `MeterProvider` field on `trace.Params`, with
  a godoc comment like `ErrorSink`'s, and three quarters in `metric.New`'s stop hook, with `New`'s godoc saying so.
  Change the tests as Decision 7 lists, adding the slow collector. Done when the slow collector's test fails with a
  quarter, the end-to-end one fails without the field and without the limit, and all pass with both. (6.1 replaces the
  field.)
- [x] 5.2 In `telemetry/README.md`: add the `Params.MeterProvider` row for `telemetry/trace`; describe the order and the
  limit in "Starting and stopping", where a stop timeout above the exporter's is again enough for one batch of spans;
  and say in "Your own provider" and the migration steps that the constructor of a supplied meter provider or metric
  exporter can't take the tracer provider. Done when nothing in the README or any godoc still mentions a quarter, and
  `make -C telemetry lint` passes.
- [x] 5.3 In the README's supplied-provider example, log a failed shutdown and return no error for it, as `metric.New`
  does, so a dead collector doesn't fail the app's stop. Done when the example, run from a copy under `.scratch/` with
  nothing listening, stops without an error and logs one.
- [x] 5.4 Run 3.1 to 3.4 again. Done when each passes.

## 6. Review fixes, round 3

- [x] 6.1 Implement design Decision 7 as it now reads: `telemetry.FlushContext` in the core, used by the stop hooks of
  `trace.New` and `metric.New` in place of `finalExportContext`, with the three godocs saying so, and the
  `MeterProvider` field gone from `trace.Params`. Write the tests Decision 7 names first, and update the existing ones.
  Done when the trace tests and the end-to-end ones fail without the limit in `trace.New`, the metric ones without it in
  `metric.New`, and all pass with both.
- [x] 6.2 In `telemetry/README.md`: add the `FlushContext` row; drop the `Params.MeterProvider` row, the dependency
  cycle and the stop order from every section, the advice to call `metric.New` first included; describe the one limit in
  "Starting and stopping" and in the migration step on slower stops, in place of the batch arithmetic; and use
  `telemetry.FlushContext` in the supplied-provider example. Done when nothing in the README or any godoc mentions the
  field, the order or the cycle, the example run with both collectors dead over gRPC stops without an error, and `make
  -C telemetry lint` passes.
- [x] 6.3 Run 3.1 to 3.4 again. Done when each passes.

## 7. Review fixes, round 4

- [x] 7.1 In `telemetry/README.md`'s migration steps for 0.8.0, add the two OpenTelemetry 1.48 changes design's Risks
  list: HTTP exports now give up after `OTEL_EXPORTER_OTLP_TIMEOUT`, retries included, and
  `OTEL_GO_X_CARDINALITY_LIMIT` is no longer read. Where the README suggests lowering `OTEL_EXPORTER_OTLP_TIMEOUT` for
  quick exits, say that it shortens retries during an outage too. Done when `make -C telemetry lint` passes.
- [x] 7.2 Run `make -C telemetry fix`, `lint` and `test`, `make check-generated` and `make sweep`. The README is all
  that changed since 6.3, so `vulncheck` and `make check-scaffold` stand. Done when each passes.

## Workflow follow-up

- Before opening the pull request, archive the change on the branch, recording in design.md what actually happened and
  moving the reasons in Decisions 1, 2 and 7 into `docs/telemetry.md`.
- The pull request's description names what an app or deployment has to change before upgrading (design, Migration
  Plan).
