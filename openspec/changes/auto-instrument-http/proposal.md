# Proposal

## Why

Every app wires otelhttp by hand today. The `create-go-project` scaffold writes a `tracing.go` per server that wraps the handler in otelhttp middleware, and the `httpclient` README and example show the same for clients' transports. Now that `telemetry` provides a tracer provider, a meter provider (v0.6.0) and a propagator through fx, the HTTP modules can instrument themselves whenever those are in the graph. That removes the repeated wiring and gives every server and client spans and metrics without any setup. The modules have no consumers yet, so there's nothing to migrate.

## What Changes

- `httpserver`:
  - `ProviderParams` gains optional `TracerProvider`, `MeterProvider` and `Propagator`. When any of them is present, the Provider wraps each server's handler in otelhttp, outside the middleware chain, so a server span and the HTTP server metrics cover the whole request and an incoming W3C trace context is continued. With none present, nothing is wrapped. An absent one is replaced by a no-op, never by OpenTelemetry's globals.
  - A new operator setting, `public_endpoint`, set per server. On a server facing untrusted clients, it starts each request's span as a new trace linked to the caller's span instead of continuing it, and drops the caller's baggage. A client then can't force sampling or push baggage downstream.
- `httpclient`: `ProviderParams` gains the same three fields. When any is present, the Provider wraps each client's base transport in otelhttp. The instrumentation sits innermost, inside every middleware, so each attempt and redirect hop gets a client span and the trace context is injected into it. `CloseIdleConnections` still reaches the transport. The README, the example and the `Decorator` godoc stop recommending otelhttp as middleware.
  - A new operator setting, `external`, set per client. On a client that calls hosts outside the system, its requests carry the trace context but not the caller's baggage, so baggage from internal callers doesn't reach third-party APIs.
- `httprouter`: takes no providers. It already names and decorates whatever span the server starts. It now also adds the matched route to otelhttp's request labeler, so `http.route` reaches the server metrics, whether or not the span is sampled, even when a server middleware copies the request before the router. Echo sets `req.Pattern`, which otelhttp reads, on the request it routes, but such a copy hides it from otelhttp.
- `httphealth`: no behaviour change. It builds its server through its own `httpserver.Provider` without the providers, so probes stay uninstrumented. In the second pull request it requires the released httpserver, and a test and a spec requirement hold the behaviour in place.
- `httprestclient`: its README stops recommending otelhttp as middleware. Its clients come from `httpclient.ProvideClient`, so they're instrumented in any build that selects httpclient 0.3.0 or later.
- Constitution: the injection bullet gains the rule. A module whose dependency has OpenTelemetry instrumentation takes the providers as optional dependencies and instruments whenever one is present, with no flag. A layer over a sibling that already instruments the same request enriches the sibling's telemetry instead. `docs/telemetry.md` says why.
- `create-go-project` scaffold, in the second pull request:
  - drops each server's `tracing.go` and the otelhttp requirement;
  - lists `metric.Module` in the HTTP service variant, with the metric gRPC exporter beside the trace one in its guidance;
  - turns `public_endpoint` on for the public server by default;
  - pins the released module versions.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `httpserver`: new requirements for automatic instrumentation when the providers are in the graph, for the server span covering the whole middleware chain, and for the `public_endpoint` setting.
- `httpclient`: new requirements for automatic instrumentation of each attempt, sitting innermost in the chain, and for the `external` setting.
- `httprouter`: a new requirement that the matched route reaches the server metrics through otelhttp's labeler.
- `httphealth`: a new requirement that the app's instrumentation doesn't reach the health server.
- `go-project-scaffolding`: a new requirement that scaffolded servers get their telemetry from the modules, with no tracing middleware of their own, and that the public server starts its own traces.

## Impact

- `http/httpserver`:
  - exported API grows: three optional `ProviderParams` fields and `Config.PublicEndpoint`;
  - behaviour: servers are instrumented when the providers are in the graph;
  - new dependencies: otelhttp and OpenTelemetry's API packages, plus the SDK in tests only.
- `http/httpclient`:
  - exported API grows: three optional `ProviderParams` fields and `Config.External`;
  - behaviour: clients are instrumented when the providers are in the graph, and an external client sends no baggage;
  - otelhttp moves from a test-only to a real dependency.
- `http/httprouter`: internals only, plus a behaviour change: `http.route` on the server metrics. otelhttp moves from a test-only to a real dependency.
- `http/httphealth`: internals, plus an inert `public_endpoint` key in its config, which it inherits from httpserver's squashed Config. Its httpserver requirement moves to the released 0.8.0, which takes a minor bump, and it gains a test and README text.
- `http/httprestclient`: docs only (README).
- `openspec/config.yaml` (the constitution) and `docs/telemetry.md`: the injection rule and its reason.
- `skills/create-go-project`: the scaffold, after the module releases.
- Release order:
  1. First pull request: the constitution, `docs/telemetry.md`, `httpserver`, `httpclient`, `httprouter` and `httprestclient`. Each requires only siblings already published.
  2. Second pull request, once those are released: `httphealth` (requiring httpserver 0.8.0) and the scaffold, which pins released versions.
