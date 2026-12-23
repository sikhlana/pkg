## Why

httpserver serves any `http.Handler` but gives an app no router: no route templates, binding, CORS, CSRF or error rendering. The earlier library has one in `http/router`, on Echo v4, wired through request-id, access-log, problem and negotiation modules this repo hasn't ported and, for request ids, decided against. This change ports it as `http/httprouter` on Echo v5, as a layer over httpserver: one call declares a server, its routes and its router config, and the router reports what OpenTelemetry needs to name each request's span.

## What Changes

- New module `http/httprouter` (`github.com/sikhlana/pkg/http/httprouter`), starting at 0.1.0, on `github.com/labstack/echo/v5`:
  - **Config.** Embeds `httpserver.Config`, squashed, so a server's keys and the router's sit in one block, and adds `body_limit`, `context_timeout`, and `cors` and `csrf` blocks, each off unless enabled. Its `Validate` joins the server's checks with the router's.
  - **Handler.** `Register(g *echo.Group)`: a type that mounts its routes on a server's router. Each handler gets its own root group, so middleware it adds reaches only its own routes, and it can't change server-wide settings such as the error handler.
  - **Provider.** A function from a Config and handlers to a `*echo.Echo`, closing over the logger, with a `WithName` option. The one way to build a router, standalone or under fx.
  - **`ProvideServer(name, config, handlers...)`.** Declares the httpserver server `name`: the config constructor returns the router's Config, each handler constructor builds a Handler for that server alone, and the router built from them becomes the server's handler. The server then runs and takes middleware through httpserver's own `ProvideRunner(name)` and `ProvideMiddleware(name, ...)`.
  - **The standard stack.** Trailing-slash removal, panic recovery that turns a panic into an error, optional CORS and CSRF, the body limit and the context timeout; errors render as RFC 9457 problem details through Echo's own handler.
  - **Tracing.** The router names the request's active span after its route template (`GET /users/:id`), sets `http.route`, and records the error a handler returns. It creates no span: otelhttp, wired as httpserver middleware, does.
  - **Failures fail startup.** An invalid Config, an invalid name, or a handler whose routes Echo rejects (a duplicate method and path) fails startup naming the server, rather than panicking.
- Left behind from the earlier library: the access-log reporter and its slot, request ids, the problem module (Echo v5 renders RFC 9457 itself), negotiation and the Responder, the validator and body-binder groups, `WithMiddleware`, `WithConfigure`, the exported handler group and `ProvideHandler`, and client-IP resolution through trusted proxies. Client IP returns as a later httpserver middleware the router plugs into; until then `RealIP` is the remote address.
- Constitution: a module that is a layer over a sibling (httprouter over httpserver) imports it, as an exception to the sibling-integration rule; and a helper whose variadic is taken by constructors it provides (handlers) takes no annotations.
- `docs/http.md` gains a section on why httprouter is a layer over httpserver and where tracing is split between them.

## Capabilities

### New Capabilities

- `httprouter`: a server declared with its routes in one call; handlers private to their server, with the middleware a handler adds running only on that handler's routes; config defaults and validation, including the embedded server's; the standard middleware stack and its order; CORS and CSRF only when enabled; panics and handler errors rendered as problem details; route conflicts failing startup; the active span named after the route and carrying the handler's error; `RealIP` as the remote address.

### Modified Capabilities

None. httpserver's behaviour doesn't change; httprouter only uses its existing API.

## Impact

- **`http/httprouter` (new module):** all of its exported API is new. Exposure shape: Provider, for a `*echo.Echo` built per Config, with `ProvideServer` building one per named server. It has a `Module` and a `Config`, and no runner of its own: its servers run through `httpserver.ProvideRunner`.
- **`http/httpserver`:** untouched; exported API unchanged. httprouter requires its published release.
- **New dependencies:** `github.com/labstack/echo/v5` and `go.opentelemetry.io/otel/trace` (and `go.opentelemetry.io/otel/semconv` for the attribute key). In-repo: `http/httpserver` and `config/configvalidator`.
- **Docs and repo files:** `openspec/config.yaml` (the two amendments), `docs/http.md` (new section), `README.md` (a Modules row), `go.work` (`use ./http/httprouter`).
- **Release:** one pull request. Merging publishes `http/httprouter/v0.1.0`.
