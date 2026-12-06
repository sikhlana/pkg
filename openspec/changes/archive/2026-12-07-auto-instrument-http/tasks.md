# Tasks

## 1. The rule

- [x] 1.1 In `openspec/config.yaml`, update the injection bullet under "Run loops and cross-module integration": drop "(and, later, metric.MeterProvider)" and add design.md Decision 7's rule, including the layer-over-a-sibling exception. Verify the bullet and the `forbidigo` message for the global getters in `.golangci.yml` name the same three types, and that httprouter's new requirement (no providers) fits the exception.
- [x] 1.2 Add a section to `docs/telemetry.md` saying why modules instrument themselves by injection with no flag (Decision 1), why the server wrap sits in the Provider and the client wrap at the transport (Decisions 2 and 4), why `public_endpoint` is per-server config that also drops baggage (Decision 3), and why the route reaches the metrics through the labeler (Decision 5). Verify it links to the constitution bullet rather than restating it.

## 2. httpserver

- [x] 2.1 Add otelhttp v0.72.0 and the OpenTelemetry `otel`, `otel/trace`, `otel/metric` and `otel/baggage` API packages to `http/httpserver/go.mod` at the versions the repo already uses, plus `otel/sdk` and `otel/sdk/metric` for the tests, then `go mod tidy`. Verify `git diff http/httpserver/go.mod` shows only those requirements and their indirect dependencies.
- [x] 2.2 Add the optional `TracerProvider`, `MeterProvider` and `Propagator` fields to `ProviderParams`. When any is set, wrap each built server's handler in `otelhttp.NewHandler` with all three passed explicitly, a no-op for each absent one, and the server's name (`http.server` when unnamed) as the operation. Verify with tests for:
  - a tracer provider in the graph;
  - a meter provider in the graph;
  - only a propagator;
  - nothing given (the handler's context carries no otelhttp labeler, and globals set to recording providers record nothing);
  - the globals staying out of a partial set;
  - the outermost middleware running inside the span.

  The tests that set the globals are top-level, not parallel, and restore the globals as `telemetry`'s `restoreGlobals` helper does, with a `forbidigo` reason on each setter. Add a benchmark of a wrapped against an unwrapped handler with no-op providers, reporting allocations per request, and record its numbers in design.md's Risks.
- [x] 2.3 Add `PublicEndpoint` (`public_endpoint`) to `Config`. On an instrumented server it passes `WithPublicEndpointFn`, and an unexported wrap just inside otelhttp replaces a span context that's still remote with an empty one and removes the baggage (`baggage.ContextWithoutBaggage`), as design.md Decision 3 describes. Verify with tests for: a public server, a server that isn't public, per-server (including through ProvideServer with two servers), a public server with tracing off (a no-op tracer provider and a propagator), and a public server with only a propagator.
- [x] 2.4 Update `http/httpserver/README.md`:
  - the `public_endpoint` row in Configuration, advising it for any server facing clients you don't control;
  - the new ProviderParams fields in Exported Members;
  - an Instrumentation section under With fx;
  - the otelhttp middleware example in the middleware section replaced with a pointer to it.

  Verify the tables have no backticks in cells and equal column counts.
- [x] 2.5 Bump `http/httpserver/VERSION` minor (0.7.0 to 0.8.0): new exports and new requirements. Verify the file holds `0.8.0`.
- [x] 2.6 Review fixes, round 1 (design.md, Review fixes): pass `otelhttp.WithServerName` per server (the name, or `http.server`, with the configured port when set); copy `Pattern` and `MultipartForm` back from the public wrap's request copy; set the span's `client.address` from `clientip.FromRequest` just inside otelhttp; correct `wrap`'s godoc and add `untrusted.ServeHTTP`'s; supply the providers in the fx tests of httpserver and httpclient with `fx.Supply`. Document the address attributes in the README's Instrumentation section. Verify with `TestHostHeaderAddsNoMetricSeries`, `TestPublicServerKeepsWhatTheHandlerSetsOnItsRequest` and `TestSpanClientAddressFollowsTrustedProxies`, each failing with its fix removed.
- [x] 2.7 Review fixes, round 2 (design.md, Review fixes): copy `Pattern` and `MultipartForm` back from the public wrap's request copy in a defer, so a handler that panics still hands net/http its multipart form. Verify with `TestPublicServerKeepsTheMultipartFormOfAnAbortedHandler`, failing before the fix.

- [x] 2.8 Review fixes, round 3 (design.md, Review fixes): always pass otelhttp the server name joined with the configured port, so port 0 records no `server.port` rather than reading Host; say in the README that the trusted-proxy `client.address` is set after the span starts, so samplers see otelhttp's value. Verify with the port 0 case of `TestHostHeaderAddsNoMetricSeries`, failing before the fix.
## 3. httpclient

- [x] 3.1 Add the optional `TracerProvider`, `MeterProvider` and `Propagator` fields to `ProviderParams`. When any is set, wrap the built `*http.Transport` in `otelhttp.NewTransport`, with all three passed explicitly and a no-op for each absent one, inside the unexported wrapper that passes `CloseIdleConnections` to the base transport. Verify with tests for:
  - a tracer provider in the graph (the parent span, and the `traceparent` the server receives);
  - a meter provider in the graph;
  - nothing given (no `traceparent`, and the globals record nothing; top-level, not parallel, with the globals restored);
  - a retrying middleware (two client spans);
  - a redirect (a span per hop);
  - idle connections closing through the instrumentation.
- [x] 3.2 Run `go mod tidy` in `http/httpclient`, so otelhttp and the OpenTelemetry API packages it imports outside tests become direct requirements, with `otel/sdk` and `otel/sdk/metric` for the tests. Verify `git diff http/httpclient/go.mod` changes only those lines.
- [x] 3.3 Replace otelhttp in `ExampleProvideMiddleware` (`example_test.go`) and the `Decorator` godoc (`middleware.go`) with another ecosystem round-tripper wrapper, since the Provider now instruments. Verify the example's output check still passes and `grep -n otelhttp http/httpclient/*.go` finds only the Provider's use and its tests.
- [x] 3.4 Update `http/httpclient/README.md`:
  - the new ProviderParams fields in Exported Members;
  - an Instrumentation section;
  - the otelhttp `Decorator` example replaced to match 3.3;
  - the Logging paragraph's "add logging, or otelhttp, as middleware" corrected.

  Verify the table format.
- [x] 3.6 Add `External` (`external`) to httpclient's `Config`. On an instrumented client it wraps the propagator handed to otelhttp so `Inject` runs without the context's baggage, as design.md Decision 9 describes, with the otelhttp options built per client build. Document it in the README's Configuration table and Instrumentation section, and in `docs/telemetry.md`. Verify with tests for an external client (a `traceparent` and no `baggage` header), an internal client (both) and per-client (two clients through ProvideClient), the external ones failing with the wrap removed.
- [x] 3.5 Bump `http/httpclient/VERSION` minor (0.2.1 to 0.3.0): new exports and new requirements. Verify the file holds `0.3.0`.

## 4. httprouter and httprestclient

- [x] 4.1 In `report.go`, add `semconv.HTTPRoute(route)` to `otelhttp.LabelerFromContext`'s labeler for a matched route, before and independent of the `span.IsRecording()` check. Verify with tests that wrap the router in `otelhttp.NewHandler` directly, as `report_test.go` does (not through httpserver's new fields, which CI's httpserver v0.7.0 lacks): a matched route with a recording meter provider, an unsampled request, and no matching route.
- [x] 4.2 Update `http/httprouter/README.md`: replace the otelhttp middleware example in the `ProvideServer` section with a note that httpserver instruments servers when the app has telemetry, that `public_endpoint` can be set in the router's Config with httpserver 0.8.0 or later, and that the route reaches the server metrics too. Verify no example still wires otelhttp by hand.
- [x] 4.3 Bump `http/httprouter/VERSION` minor (0.10.2 to 0.11.0): no new exports, but go.mod adds a requirement (`otel/sdk/metric`, for the tests), which gorelease counts as a minor change. Verify the file holds `0.11.0` and gorelease against `http/httprouter/v0.10.2` suggests v0.11.0.
- [x] 4.4 In `http/httprestclient/README.md`, replace "add logging, or otelhttp, as httpclient middleware": clients are instrumented by httpclient 0.3.0 or later when the app has telemetry. Bump `http/httprestclient/VERSION` patch (0.4.1 to 0.4.2). Verify the file holds `0.4.2`.
- [x] 4.5 In `http/httprestclient/README.md`, say that TLS and pool settings come from httpclient's config and that resty's transport-typed helpers (HTTPTransport, SetTLSClientConfig, SetRootCertificates) don't work on an instrumented client. Verify the line is there.

## 5. Cross-module docs and verification (first pull request)

- [x] 5.1 Update `docs/http.md` where it describes otelhttp as httpserver middleware or an httpclient `Decorator`. Verify that `grep -rn otelhttp docs http --include=*.md` and `grep -rln otelhttp http --include=*.go` show no hand-wiring advice left outside the instrumentation code and its tests.
- [x] 5.2 In each of `http/httpserver`, `http/httpclient`, `http/httprouter` and `http/httprestclient`: `modernize -fix ./...`, `golangci-lint run --fix ./...`, a no-fix `golangci-lint run ./...` if files changed, `go test ./...`, then `govulncheck ./...`. Verify every step exits 0 in all four.
- [x] 5.3 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 5.2 and 5.3 until both pass.

## 6. httphealth (second pull request: waits for httpserver 0.8.0's release)

- [x] 6.1 Once httpserver 0.8.0 is released, require it in `http/httphealth/go.mod`, adding `otel/sdk/metric` for the tests, then `go mod tidy`. Verify `git diff http/httphealth/go.mod` shows only those changes.
- [x] 6.2 Add the "Telemetry in the app" test: with a recording tracer provider and meter provider in the app, a probe on the health server records no server span and no server metric. Verify it passes with `GOWORK=off`.
- [x] 6.3 Update `http/httphealth/README.md`: the "mount on the app's own servers" caveat now says the app server's instrumentation spans every probe mounted there, and the health server's own section says it isn't instrumented and that the `public_endpoint` key it now inherits from httpserver's Config has no effect there. Verify no line still says otelhttp is wired as middleware.
- [x] 6.4 Bump `http/httphealth/VERSION` minor (0.2.2 to 0.3.0): it raises its httpserver requirement. Verify the file holds `0.3.0`.
- [x] 6.5 In `http/httphealth`: `modernize -fix ./...`, `golangci-lint run --fix ./...`, a no-fix `golangci-lint run ./...` if files changed, `go test ./...`, then `govulncheck ./...`. Verify every step exits 0.

## 7. Scaffold (second pull request: waits for the first pull request's releases)

- [x] 7.1 Once httpserver 0.8.0, httpclient 0.3.0 and httprouter 0.11.0 are released, update `skills/create-go-project/SKILL.md`:
  - delete both `tracing.go` templates and their `httpserver.ProvideMiddleware(Name, newTracing)` lines;
  - remove the layout lines and the "Server middleware" guidance that name `tracing.go`;
  - drop otelhttp from the pinned requirements and the `go get` line;
  - add `metric.Module` beside `trace.Module` in the HTTP service variant's `InfrastructureModules` only, leaving the CLI variant's untouched;
  - name `telemetry/metric/otlpgrpc` beside `telemetry/trace/otlpgrpc` in the gRPC export guidance;
  - set `PublicEndpoint: true` in the public server's default Config;
  - pin the released versions, `telemetry` v0.6.0 and httphealth 0.3.0 among them.

  Verify `grep -n "tracing.go\|otelhttp" skills/create-go-project/SKILL.md` finds nothing.
- [x] 7.2 Scaffold each variant and layout the skill offers into `.scratch/` from the final `SKILL.md` alone, and run each scaffold's own gates. Fix `SKILL.md` and repeat until a run from the final text passes. Verify each scaffold's gates exit 0. Verify that a scaffolded HTTP service run with a local collector exports a server span named after the method and route, and that a `traceparent` sent to its public API starts a new linked trace. With no collector configured, check that the trace id from a `traceparent` sent to the public API doesn't appear in the service's log records.
- [x] 7.3 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 6.5 and 7.3 until both pass.
