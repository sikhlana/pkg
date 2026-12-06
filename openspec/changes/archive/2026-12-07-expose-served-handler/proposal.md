# Proposal

## Why

Since httpserver 0.8.0, a server's Provider wraps the handler in its telemetry (otelhttp, the trusted client address and, on a `public_endpoint` server, the dropped caller context). `testing/httproutertest` serves the handler it captures from the Provider's argument, which is the handler before that wrap. Its spec promises the handler httpserver would serve, so in any app whose module graph resolves httpserver to 0.8.0 or later (httproutertest itself still requires 0.7.0) a handler test with a recording tracer provider sees no server span, no route renaming and no labeler. httpserver has no way to hand out the handler it actually serves.

## What Changes

- `httpserver`: `Server` gains `Handler()`, which returns the handler serving uses: the handler its Provider was given, inside the server's telemetry when it's instrumented. It doesn't include what `Serve` adds per connection (the client IP resolver, TLS, the timeouts); an in-process caller adds the resolver with `clientip.NewContext`, as the harness already does.
- `testing/httproutertest`: `Env` serves the built server's `Handler()` instead of the handler passed to the Provider. It still reads the server's Config through its Provider decoration, for the client IP resolver and TLS. It requires the httpserver release with `Handler()`.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `httpserver`: a new requirement that a server exposes the handler it serves.
- `httproutertest`: "A named server is served as the app wires it" now names the server's telemetry among what's served, with scenarios for a traced handler test, a public server and the trusted client address.

## Impact

- `http/httpserver`: the exported API grows by `Server.Handler`. The internals don't change.
- `testing/httproutertest`: behaviour change, with no new exports. Its httpserver requirement moves to the release with `Handler()`, and `otel/sdk`, already in the graph through httpserver, becomes a direct test require.
- `docs/http.md`: the "handler is captured, not rebuilt" paragraph.
- Release order: httpserver in one pull request, then httproutertest in a second once httpserver is released, since httproutertest's go.mod must require a published httpserver.
