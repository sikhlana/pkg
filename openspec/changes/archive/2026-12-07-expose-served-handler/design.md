# Design

## Context

`httpserver.NewProvider` stores `instr.wrap(handler, name, cfg)` as `Server.handler` (httpserver 0.8.0) and serves it. `httproutertest.New` decorates the Provider to record `served{cfg, handler}` from the Provider's arguments, then serves `served.handler`, the handler from before the wrap. It also reads `served.cfg` for the client IP resolver and TLS. See proposal.md for why.

## Goals / Non-Goals

**Goals:** handler tests see exactly what production serves, telemetry included.

**Non-Goals:** exposing the Server's Config, or anything else of its internals; changing `NewHandler`'s single-handler server beyond what serving `Handler()` brings.

## Decisions

1. **`Server.Handler() http.Handler` returns `s.handler`.** A field set once at build, so it needs no lock. It excludes what `Serve` adds per connection through `http.Server`: the client IP resolver in `BaseContext`, TLS and the timeouts. The godoc says so, and that an in-process caller adds the resolver with `clientip.NewContext`, as httproutertest's `Do` already does. Folding the resolver into `Handler()` was considered and left out: the harness would still need the Config for `TLS.Enabled`, and the handler would then differ from what `Serve` hands net/http. Alternatives: an exported `Instrument` function that the harness applies itself, which duplicates the Provider's wrap and would drift; or the harness rebuilding otelhttp itself, rejected for the same reason.
2. **httproutertest keeps its decoration for the Config.** It still needs `TrustedProxies` and `TLS.Enabled`. It serves `server.Handler()` from the `*httpserver.Server` it already captures by name, rather than the decoration's handler argument. A server a decoration replaced without calling the real Provider still fails as before.
3. **No new module in the graph.** `otel/sdk` becomes a direct test require of httproutertest; it's already required by httpserver, so consumers' module graphs gain nothing.

## Risks / Trade-offs

- [`Handler()` makes the served handler part of httpserver's API] → It's the value `Serve` uses, so it can't drift from production. Its godoc says it's for in-process serving such as tests.

## Migration Plan

1. One pull request: httpserver, a minor bump for the new export.
2. Once it's released, a second: httproutertest requires it, a minor bump for the raised requirement. Archive the change in that pull request.

## Rollup at archive

- **docs/http.md:** alongside task 2.4's rewrite of "The handler is captured, not rebuilt", Decision 1's rationale: why `Handler()` leaves the client IP resolver out (the harness still needs the Config for `TLS.Enabled`, and the handler would differ from what `Serve` hands net/http), and why an exported instrument function the harness applies itself was rejected (it duplicates the Provider's wrap and would drift).

## Outcome

What happened against this design, recorded at archive (2026-12-07):

- Shipped in two pull requests:
  - #87: httpserver 0.9.0 with `Server.Handler()`, alongside two auto-instrument-http follow-ups (the scaffold's httphealth pin, httprestclient 0.4.3's timing test);
  - the second: httproutertest 0.2.0 serving `Server.Handler()`, and this archive.
- Deviations: none from the decisions. The test fixture gained a `GET /users/:id` route, and the trusted-client-address scenario uses two forwarded entries, so otelhttp's own unchecked pick can't pass it.
- Review fixes: the Handler tests moved to `server_test.go`, with a shared span helper and `t.Context()`; `NewHandler`'s godoc and README now mention telemetry; the comments were re-flowed.
- Durable rationale is in `docs/http.md` ("The handler is captured, not rebuilt").
- Follow-ups: none.
