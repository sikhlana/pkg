# Design

## Context

See proposal.md for why. What the code does today on `origin/main`:

- `httpserver.NewProvider(ProviderParams{Logger})` returns the Provider. `ProvideServer` hands it `Chain(spec.Handler, mws...)`, so middleware sits around the handler and the Provider sees the chained handler. The client IP resolver reaches requests through `http.Server.BaseContext`. Nothing in `httpserver` imports OpenTelemetry.
- `httpclient.NewProvider(ProviderParams{Logger})` returns a client whose `Transport` is a `*http.Transport` cloned from the default. `ProvideClient` then sets `c.Transport = Chain(c.Transport, mws...)`, and Chain's links pass `CloseIdleConnections` on to whatever is next. `ExampleProvideMiddleware` and the `Decorator` godoc both show otelhttp as a Decorator.
- `httprouter.Config` embeds `httpserver.Config` (squashed). Its `report` middleware renames a recording span after the matched route and records errors on it (`report.go`). otelhttp appears only in its tests, which wrap the router in `otelhttp.NewHandler` directly.
- `httphealth` builds its server with `httpserver.NewProvider(httpserver.ProviderParams{Logger: p.Logger})`, never the app's Provider (`module.go:79`). It requires httpserver v0.7.0.
- CI tests every module with `GOWORK=off`, so a module's tests see the sibling versions its go.mod requires, not the working tree.
- otelhttp v0.72.0:
  - Its `newConfig` starts from `otel.GetTextMapPropagator()` and `otel.GetMeterProvider()` and lets options override them. It uses `otel.GetTracerProvider()` when no tracer provider is given. So any of the three left out means the global is used.
  - Its default server span name is the semconv one, the method, whatever operation name it's given.
  - Its `*Transport` has no `CloseIdleConnections`.
  - Its handler puts a `Labeler` in the request context and adds the labeler's attributes to the server metrics. After the handler returns, it reads `req.Pattern` from its own copy of the request, the one it passed down, naming the span `<method> <pattern>` and adding `http.route` to the metrics, though not to the span's attributes.
- Echo v5.4.7 sets `req.Pattern` on every request it routes (`router.go:1202`): the matched route's template, the route's template for a 405, and the catch-all's path for a request a not-found route serves. An unknown path with no catch-all leaves it empty. So otelhttp already sees the route, unless a server middleware copied the request with `WithContext` before the router, which hands Echo a copy otelhttp never reads.
  - `WithPublicEndpointFn` makes the server span a new root linked to the extracted remote span, but only through a tracer that honours `WithNewRoot`: the no-op tracer ignores start options and returns the extracted remote span itself. The extracted baggage stays in the context either way.

## Goals / Non-Goals

**Goals:**

- Servers and clients get spans, metrics and propagation from the providers in the graph, with no per-app wiring and no per-module flag.
- The instrumentation never uses OpenTelemetry's globals.
- No per-request setup: the otelhttp wrapper is built once per server or client.
- A server facing untrusted clients can refuse their trace context and baggage.

**Non-Goals:**

- A per-server or per-client switch to turn the instrumentation off. The only server that needs one, the health server, already builds its own Provider. Add one when a real caller needs it.
- Instrumenting the data clients; they follow the same rule in their own changes.
- Span name or attribute customisation beyond otelhttp's defaults and the router's renaming.

## Decisions

### 1. Optional providers on ProviderParams, instrument when any is present

Both `ProviderParams` gain:

```go
TracerProvider trace.TracerProvider         `optional:"true"`
MeterProvider  metric.MeterProvider         `optional:"true"`
Propagator     propagation.TextMapPropagator `optional:"true"`
```

If all three are nil, the Provider wraps nothing. If any is set, it passes otelhttp all three explicitly, filling each absent one with a no-op:

- `trace/noop.NewTracerProvider()`;
- `metric/noop.NewMeterProvider()`;
- an empty `propagation.NewCompositeTextMapPropagator()`.

That way otelhttp never uses a global.

"Any" rather than "all": `telemetry.Module` alone provides a propagator, and continuing the incoming trace context is still worth having then, because a no-op tracer carries the remote span context forward and `telemetry`'s log middleware puts its ids on log records. A tracer provider without a meter provider, the common case for an app that lists only `trace.Module`, traces with no-op metrics.

Standalone callers fill the same fields by hand. Leaving them nil keeps today's behaviour exactly.

Alternatives:

- **A flag (`Instrument bool`) or an opt-in `ProvideInstrumentation()`.** Rejected: listing `telemetry` already says the app wants telemetry, and a flag on every module brings back the wiring this change removes.
- **Using the globals when nothing is injected.** Rejected by the constitution's injection rule.

### 2. httpserver wraps inside the Provider, outside the middleware chain

The Provider wraps the handler it's given, which `ProvideServer` has already chained, in `otelhttp.NewHandler`. It passes the server's `WithName` value, or `http.server`, as otelhttp's operation; otelhttp's default span name ignores it, and `httprouter` renames the span to the method and route.

So the server span is the outermost layer, and every middleware, whatever its order, and the handler run inside it (spec: "The server span covers the whole chain").

A decoration of the Provider wraps the handler before calling the inner Provider, so the decoration's wrap also runs inside the span.

The otelhttp options are built per server build, since `public_endpoint` comes from that server's Config (Decision 3). The wrapper is built once per server, which also removes the per-request `wrap(next)` the scaffold's `tracing.go` did.

Alternative: a built-in middleware at a very low order. Rejected: it would sit in the ordering namespace, where a middleware ordered lower would run outside the span. A Provider wrap can't be overtaken.

### 3. `public_endpoint` is per-server operator config

`httpserver.Config` gains `PublicEndpoint bool` (`mapstructure:"public_endpoint"`). It's operator config because whether a listener faces untrusted clients is a deployment fact, set per server like `trusted_proxies`. Through `httprouter.Config`'s squashed embedding, it's available on router servers too.

When it's set on an instrumented server:

- otelhttp gets `WithPublicEndpointFn` returning true. With an SDK tracer, the server span is a new root linked to the incoming span context: the caller's sampled flag can't force sampling, and the link keeps the two traces navigable.
- An unexported wrap just inside otelhttp then checks the request context once per request. If its span context is still remote (`trace.SpanContextFromContext(ctx).IsRemote()`), nothing replaced the caller's span, which happens with no tracer provider, the no-op one `telemetry/trace` returns when traces are off, or any tracer that ignores `WithNewRoot`. The wrap replaces it with an empty span context.
- The same wrap always removes the baggage (`baggage.ContextWithoutBaggage`), which otelhttp leaves in the context whatever the tracer does, so the instrumented httpclient can't forward the caller's baggage downstream.

Deciding by what the tracer did, rather than by whether a tracer provider is present, covers the default state of an app that lists `trace.Module` with no collector, where the provider is present but no-op.

Unset, servers continue the incoming context and baggage. That's right for internal servers behind the app's own callers.

The setting does nothing on an uninstrumented server. It isn't an error there, because the same config file serves apps with and without telemetry.

Alternatives:

- **Developer wiring (a `WithPublicEndpoint()` option).** Rejected: the developer doesn't decide whether a deployment's listener is internet-facing; the same server can be internal in one deployment and public in another.
- **Only `WithPublicEndpointFn`, keeping baggage.** Rejected: baggage from untrusted clients reaching downstream services is the larger exposure.

### 4. httpclient wraps the base transport innermost, keeping CloseIdleConnections

The Provider wraps the `*http.Transport` it builds:

```go
type instrumentedTransport struct {
	*otelhttp.Transport
	base *http.Transport
}

func (t instrumentedTransport) CloseIdleConnections() { t.base.CloseIdleConnections() }
```

It's unexported. `ProvideClient`'s middleware chain then wraps this, so the instrumentation is innermost. Each call a middleware makes to `next`, such as a retry, and each redirect hop, which `http.Client` sends through the transport, gets its own client span with the trace context injected. Chain's links already pass `CloseIdleConnections` to the next round tripper. The wrapper passes it from otelhttp to the base transport, which otelhttp's `*Transport` doesn't do.

A Provider decoration that replaces `c.Transport` replaces the instrumentation too. That's the decoration's choice and needs no guard.

`ExampleProvideMiddleware` and the `Decorator` godoc switch from otelhttp to another ecosystem round-tripper wrapper, since otelhttp as a Decorator would now give two client spans per request.

Alternative: the instrumentation as an ordered middleware. Rejected for the same reason as servers: an order could put middleware inside it, and a retry middleware's attempts would then share one span.

### 5. httprouter adds the route to otelhttp's labeler

`report` already finds the matched route. Before its `span.IsRecording()` check, it now calls `otelhttp.LabelerFromContext(ctx)` and, when there is a labeler, adds `semconv.HTTPRoute(route)`. It's outside the recording check because metrics are recorded for every request, sampled or not.

With no middleware between otelhttp and the router, the labeler only repeats what otelhttp reads from the `req.Pattern` Echo sets. It matters when a server middleware copies the request with `r.WithContext` before the router, as any middleware adding a context value does: Echo then sets the pattern on a copy otelhttp never reads, while the labeler lives in the context and survives the copy. The router doesn't clear `req.Pattern` for an unmatched request, so a 405 and a request a catch-all not-found route serves still reach the metrics, and otelhttp's span name, with Echo's pattern; the specs describe that.

The router takes no providers (spec). It only reads a context value otelhttp puts there. Its tests wrap the router in `otelhttp.NewHandler` directly, as `report_test.go` already does, because in CI httprouter's tests run against httpserver v0.7.0.

### 6. The health server stays uninstrumented with no switch

`httphealth` already builds a Provider of its own with only a Logger, so the new fields are nil there and the health server isn't wrapped. A test only means something once httphealth builds against an httpserver that can instrument. So in the second pull request, httphealth requires httpserver 0.8.0 (a minor bump, as gorelease demands for a raised requirement) and gains a test and a spec requirement, so the behaviour holds if someone later passes the app's providers through. Readiness checks keep their own `Tracing` opt-in, which is unrelated.

### 7. The rule goes into the constitution

The injection bullet under "Run loops and cross-module integration" drops "(and, later, metric.MeterProvider)" and gains:

> A module wrapping a library that has OpenTelemetry instrumentation takes `trace.TracerProvider`, `metric.MeterProvider` and `propagation.TextMapPropagator` as optional dependencies in its Params or ProviderParams; it instruments whenever any is present, with a no-op for each absent one so the instrumentation never uses the globals, and wraps nothing when none is. No flag turns it on. A layer over a sibling that already instruments the same request or call (httprouter over httpserver) takes no providers and enriches the sibling's span and labeler instead.

The rationale goes into `docs/telemetry.md` in the first pull request, so the rule and its reason land together. The data client changes then apply the rule rather than restate it.

### 8. Scaffold

`skills/create-go-project/SKILL.md`, in the second pull request:

- deletes both `tracing.go` templates and their `httpserver.ProvideMiddleware(Name, newTracing)` lines;
- removes the layout lines and the "Server middleware" guidance that point at `tracing.go`;
- drops otelhttp from the pinned requirements and the `go get` line;
- adds `metric.Module` beside `trace.Module` in the HTTP service variant's `InfrastructureModules` (the CLI variant keeps traces only, since it serves no requests), and names `telemetry/metric/otlpgrpc` beside `telemetry/trace/otlpgrpc` in the gRPC export guidance;
- sets `PublicEndpoint: true` in the public server's default Config, beside its default port;
- updates the pins to the releases this change produces, and `telemetry` to v0.6.0.

The skill's text is verified by running it (CLAUDE.md): scaffold each variant into `.scratch/` from the final `SKILL.md` and run its own gates.

### 9. `external` is per-client operator config

`httpclient.Config` gains `External bool` (`mapstructure:"external"`). Every instrumented client injects the app's propagator into every request, third-party hosts included, so baggage set by internal callers would reach external APIs. Whether a client calls outside the system is a deployment fact, like whether a server faces untrusted clients, so it's operator config set per client, mirroring `public_endpoint`.

On an instrumented client with it set, the propagator handed to `otelhttp.NewTransport` is wrapped so `Inject` runs on `baggage.ContextWithoutBaggage(ctx)`: the `baggage` header is dropped and `traceparent` still goes out, as Risks accepts. The otelhttp options are built per client build, since the setting comes from that client's Config. Unset, clients propagate in full, which is right for calls between the app's own services. Like `public_endpoint`, it does nothing on a client that isn't instrumented.

### Dependencies

- `httpserver` gains otelhttp (v0.72.0, as `httpclient` and `httprouter` already pin) and OpenTelemetry's `otel`, `otel/trace`, `otel/metric` and `otel/baggage` API packages, at the versions the repo already uses. The SDK (`otel/sdk`, `otel/sdk/metric`) is used only in tests, for recording providers.
- These are the API packages plus `felixge/httpsnoop`, not an SDK or an exporter, so they don't count as the heavy dependency the constitution puts behind a subpackage.
- Writing this by hand would mean re-implementing otelhttp's semantic conventions.
- `httpclient` and `httprouter` already require otelhttp; it moves from test-only use to real use. `httpclient`'s tests also need the SDK.
- `httpclient` gains `golang.org/x/oauth2` (v0.38.0) as a test-only dependency, imported only by `ExampleProvideMiddleware`. The example, the `Decorator` godoc and the README needed a real ecosystem round-tripper wrapper in place of otelhttp, which the Provider now applies itself; `oauth2.Transport` is a common one, and a hand-written wrapper would show nothing about wiring the ecosystem's.

## Risks / Trade-offs

- [Every request pays otelhttp's work once telemetry is listed, even when nothing exports] → `telemetry.Module` always provides a propagator, so any app that lists it is instrumented. Per request, with no-op providers, otelhttp still:
  - extracts through the propagator;
  - builds the request's trace attributes;
  - wraps the body and the response writer (`httpsnoop`);
  - allocates a labeler;
  - copies the request with `WithContext`;
  - builds the metric attribute slice.

  Task 2.2 adds a benchmark of wrapped against unwrapped allocations per request, so the cost is a number. Accepted over trying to detect no-op providers by type. An app that doesn't list `telemetry` pays nothing.

  Measured by `BenchmarkInstrumentation` in `http/httpserver` (Apple M-series, Go 1.27, an `httptest` recorder and a handler writing "ok"): unwrapped 520 ns, 1016 B and 10 allocations per request; wrapped with no-op tracer and meter providers and the W3C propagator, 1496 ns, 2810 B and 37 allocations. So about 1 µs, 1.8 KB and 27 allocations per request.
- [An internal server continues untrusted context if it's ever exposed] → `public_endpoint` is per-server config. The scaffold turns it on for its public server, and the README says to set it on any server that faces clients you don't control.
- [Outbound requests carry `traceparent` to third parties] → That's W3C propagation's normal behaviour and what otelhttp does wherever it's wired. No caller needs to strip it today; noted, not acted on. Baggage is different: an `external` client drops it (Decision 9).
- [A test or caller type-asserting `c.Transport.(*http.Transport)`] → Only `httpclient`'s own tests do, on clients built without providers, which stay `*http.Transport`.
- [Tests that set OpenTelemetry's globals race with parallel tests] → The "nothing given" and "partial set" tests are top-level and not parallel. They restore the globals as `telemetry`'s `restoreGlobals` helper does, with a `forbidigo` reason on each setter.

## Decided during implementation

- **httpclient's example wrapper.** No ecosystem round-tripper wrapper was among httpclient's dependencies. `ExampleProvideMiddleware`, the `Decorator` godoc and the README use `&oauth2.Transport{Source: src, Base: next}` with a static token source, with `golang.org/x/oauth2` as a test-only dependency (see Dependencies), so the example shows a real ecosystem wrapper. `docs/http.md` and a test comment that said otelhttp passes `CloseIdleConnections` on were corrected to match.
- **httprouter's version.** v0.10.2 was already tagged when implementation started, so task 4.3 bumps from 0.10.2. Review round 3 made that bump 0.11.0 rather than 0.10.3 (see Review fixes), and task 7.1 pins 0.11.0.
- **Echo sets `req.Pattern`.** The Context and Decision 5 first said Echo never sets it; it does, on every routed request. The router gets no code beyond the labeler and doesn't clear the pattern. The httprouter spec delta now says what happens: an unknown path on a router with no catch-all carries no `http.route` on the metrics, a 405 carries the route's template, and a MODIFIED copy of "The route reaches the request's span" records that otelhttp names a 405's span `POST /users` with no `http.route` attribute while the router itself starts no span and renames none for an unmatched request.
- **httphealth's scaffold pin.** Task 7.1 named httphealth 0.3.0, but 0.3.0 is released only when the second pull request merges, and the scaffold pins released versions only, so `SKILL.md` pins v0.2.2. httphealth v0.2.2 requires httpserver v0.7.0, and the scaffold requires httpserver v0.8.0, so Go's minimal version selection builds the scaffold with httpserver v0.8.0 beside httphealth v0.2.2 (checked in the task 7.2 runs with `go mod graph`). The health server still stays uninstrumented: v0.2.2 already builds it through an httpserver Provider of its own with only a Logger, and the collector run recorded no span for a probe. Follow-up: once httphealth v0.3.0 is released, move the `SKILL.md` pin (the Step 2 table and the Step 5 `go get` line) to v0.3.0.

## Review fixes

Round 1 of the implementation review:

1. **Host header cardinality.** otelhttp took `server.address` and `server.port` from the client's `req.Host` on every span and `http.server.*` data point, so any client could add metric series. The Provider now passes `otelhttp.WithServerName` per server: the server's name, or `http.server` unnamed, joined with the configured port (round 3 made the port unconditional). Test: `TestHostHeaderAddsNoMetricSeries`.
2. **The public wrap's request copy.** `untrusted` passes the handler a copy of the request when it drops the caller's span context or baggage. What the handler set on the copy was lost: `req.Pattern`, so the span name and `http.route` depended on whether the client sent baggage, and `MultipartForm`, so net/http didn't remove multipart temp files. It now copies both back after the handler, as otelhttp does for its own copy. Test: `TestPublicServerKeepsWhatTheHandlerSetsOnItsRequest`.
3. **client.address.** otelhttp records the first X-Forwarded-For entry as the span's `client.address` with no trust check. Every instrumented server now has an unexported wrap just inside otelhttp, outside the public wrap, so the span still records, that sets `client.address` on a recording span from `clientip.FromRequest`, overwriting otelhttp's value, so it follows the server's `trusted_proxies`. It resolves once per recorded request, nothing for an unsampled one. Test: `TestSpanClientAddressFollowsTrustedProxies`.
4. **wrap's godoc** said the span is named after the server; otelhttp names it after the method. Corrected.
5. **fx tests** in httpserver and httpclient supply the providers with `fx.Supply(fx.Annotate(..., fx.As(...)))` instead of hand-written `fx.Provide` constructors, as the constitution's testing rule asks.
6. **untrusted.ServeHTTP** gained a godoc, as did the new `clientAddress.ServeHTTP`.

Round 2:

1. **A panicking handler on a public server.** `untrusted` copied `Pattern` and `MultipartForm` back only after the handler returned, so a panic, such as `http.ErrAbortHandler`, which httprouter's Recover re-panics, left net/http's cleanup without the form and the multipart temp files on disk. Confirmed by a failing test before the fix. The copy-back now runs in a defer, as otelhttp's does. Test: `TestPublicServerKeepsTheMultipartFormOfAnAbortedHandler`.
2. **External clients.** New scope, decided in review: `httpclient.Config.External` drops the baggage from what an instrumented client injects (Decision 9). Tests: `TestExternalClientSendsNoBaggage` and `TestExternalIsPerClient`.
3. **httprestclient's README** says TLS and pool settings come from httpclient's config, and that resty's transport-typed helpers don't work on an instrumented client, whose transport isn't an `*http.Transport`.

Round 3:

1. **httprouter's version.** gorelease, run against `http/httprouter/v0.10.2` on a throwaway clone with the uncommitted changes committed, suggested v0.11.0: go.mod adds `otel/sdk/metric` for the tests, and an added requirement counts as a minor change. httprouter now bumps to 0.11.0, and tasks 4.3 and 7.1 say so. The same run confirmed httpserver 0.8.0, httpclient 0.3.0 and httprestclient 0.4.2.
2. **server.port with port 0.** `wrap` added the port to otelhttp's server name only when it wasn't zero, and a name without a port makes otelhttp read the port from the Host header, so with port 0 a client still controlled `server.port`. Confirmed by a failing test before the fix. The name now always carries the configured port, and a port of 0 records no `server.port`. Test: the port 0 case of `TestHostHeaderAddsNoMetricSeries`.
3. **client.address and samplers.** The trusted-proxy `client.address` is set after the span starts, so a sampler, or a span processor reading start attributes, still sees otelhttp's unchecked value. The httpserver README says so.

Round 4:

1. **httprouter's README** said there was no tracing to wire, unqualified, while httprouter still requires httpserver v0.7.0, which doesn't instrument. It now says so only for httpserver 0.8.0 or later, as the `public_endpoint` line does, and that an app on an older httpserver keeps its own otelhttp middleware.

Second pull request:

1. **The scaffold's drain test was flaky.** `TestServeDrains` in `SKILL.md`'s `cmd/serve_test.go` template failed about one run in ten during task 7.2: the first 503 readiness answer it saw listed only `httpserver:private` as draining. Cause: every server starts draining when the app stops, but each reports it on its own, and the test asserted the public server on whichever 503 came first. It predates this change. The template now waits until a 503 names the public server; it then passed 15 runs of 15.
2. **Final nits.** The http-service `.envrc.example` comment says traces and metrics export once an endpoint is set; the gRPC export guidance shows the two `otlpgrpc` packages under the aliases `traceotlpgrpc` and `metricotlpgrpc`; and the `internal/config` template's `TestProvideDefaultsAndEnv` asserts the public server's `PublicEndpoint` default is true and the private server's false.

## Migration Plan

There are no consumers, so nothing to migrate. Release order:

1. One pull request with the constitution, `docs/telemetry.md`, `httpserver` (minor), `httpclient` (minor), `httprouter` (minor, for its added test requirement) and `httprestclient` (patch, README). Each requires only siblings already published.
2. Once CI has released those, a second pull request on the same change branch:
   - moves `httphealth` to httpserver 0.8.0, with its test and README (minor);
   - updates the scaffold's pins and templates;
   - archives the change.

## Rollup at archive

Task 1.2 writes the rationale into `docs/telemetry.md` in the first pull request. At archive, check it still matches what was built, and add anything the implementation changed.

## Outcome

What happened against this design, recorded at archive (2026-12-07):

- Shipped in two pull requests:
  - #85: the constitution, `docs/telemetry.md`, httpserver 0.8.0, httpclient 0.3.0, httprouter 0.11.0, httprestclient 0.4.2;
  - the second: httphealth 0.3.0, the scaffold and this archive.
- Scope added by Saif during review and implementation:
  - httpserver's `public_endpoint` (proposal review);
  - httpclient's `external` (implementation review);
  - x/oauth2 as a test-only dependency of httpclient.
- Deviations: Echo sets `req.Pattern`, so the httprouter specs were narrowed to Echo's behaviour (see "Decided during implementation"); httprouter's floor was a minor bump; the scaffold pins httphealth v0.2.2 until v0.3.0 is released.
- Review fixes: see Review fixes above. Durable rationale is in `docs/telemetry.md`, including the attribute overrides added in review.
- Follow-ups left open:
  - move the scaffold's httphealth pin to v0.3.0 once released;
  - testing/httproutertest serves the handler from before the instrumentation, so handler tests see no server span;
  - httprestclient's `TestProviderTimeoutBoundsEachAttempt` is flaky under load.
