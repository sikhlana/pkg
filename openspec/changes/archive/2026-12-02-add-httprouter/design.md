## Context

See proposal.md for why. The source is the earlier library's `http/router` (Echo v4): `router.New` builds the Echo instance with a fixed middleware stack, `router.ProvideServer(name, extractor, opts...)` builds one of that library's servers from a handler group filled by `ProvideHandler`, and the router reports the route and error to `http/accesslog`, takes request ids, renders through `http/problem` and negotiates through `http/negotiation`.

This repo differs in ways that reshape the port:

- httpserver builds its servers itself from a `Spec` a constructor returns, through the app's Provider, with `WithName` (docs/http.md, "The module builds every server itself").
- Request ids were dropped in favour of OpenTelemetry; `telemetry` and `telemetry/trace` provide the tracer provider and propagator by injection. No accesslog, problem or negotiation module exists.
- httpserver has no trusted proxies or client IP. A middleware for it is planned and out of scope here.
- Echo v5 (v5.4.x) changed the API under the port: `*echo.Context` is a struct, `e.Logger` is a `*slog.Logger`, middleware configs build through `ToMiddleware()` and return errors, `BodyLimit` takes bytes, CORS requires an origin and refuses `*` with credentials outright, Recover returns the panic as a `*middleware.PanicStackError` instead of logging it, and `echo.ProblemDetailsHTTPErrorHandler` renders RFC 9457 itself. Routing still happens before `Use` middleware runs (`echo.go`, `buildRouterChains`), so `c.Path()` holds the route template there.

## Goals / Non-Goals

**Goals:**

- One call declares a server, its routes and its router config, so a reader finds a server's whole surface in one place.
- The server stays httpserver's: run, middleware, injection, names and lifecycle all go through httpserver unchanged.
- One span per request, named after the route, without the router owning tracing.

**Non-Goals:**

- Request validation and body-binder dispatch. Echo's per-route binding works; a validator helper can be added later as a minor bump.
- An access log. OTel spans cover per-request visibility for now.
- Client IP through trusted proxies (see Decision 9).
- HTTP metrics. otelhttp's labeler can carry `http.route` once `telemetry/metric` exists.

## Decisions

### 1. httprouter is a layer over httpserver and imports it

`httprouter.ProvideServer(name, config, handlers...)` builds the router and registers it through `httpserver.ProvideServer(name, ...)`, so the server is httpserver's in every respect but its handler. The constitution's rule is "A module doesn't import a sibling just to integrate with it." httprouter isn't integrating with a sibling: its only job is to sit on httpserver, as `telemetry/trace` sits on `telemetry`. The constitution gains that exception in this change, so later reviews don't flag it.

The name is `ProvideServer`, not `ProvideRouter`: the call declares a server, and nothing router-specific comes out of it. Package qualification keeps it apart from httpserver's.

Alternatives considered:

- **httprouter provides a named handler; the app's httpserver constructor takes it by `fx.ParamTags(httprouter.NameTag(name))`.** No import, but two declarations per server, the name in three places, and a tag the app formats. Rejected for readability.
- **httprouter exposes only a Provider the app calls inside its own httpserver constructor.** Fully centralised and import-free, but every server repeats the same five-line constructor. Rejected for the same reason; the Provider still exists for standalone use (Decision 4).

### 2. Handlers are listed in the call and collected through a private group

Each handler constructor is annotated with `fx.As(new(Handler))` and the private tag `group:"httprouter:handler::provided:<name>"`, and the server's constructor collects the group. Nothing names a handler type in a parameter, and the call is the one place a server's routes are listed. Handlers are private to their server: a constructor listed for two servers builds two instances, and nothing else can inject them. The `::provided` action segment and the ban on `:` in names keep the private tag from colliding with one built from a server name.

Order doesn't matter, though dig shuffles groups: Echo v5 rejects a duplicate method and path instead of letting the later one win (Decision 7), so no registration order changes which handler serves a route.

A nil handler, or a nil pointer or function behind one, is left out, as httpserver leaves out nil middleware: conditional routes (debug endpoints behind a flag) come from a constructor returning nil.

Each handler registers on its own root group: the Provider calls `Register(e.Group(""))`, a fresh group per handler. A handler keeps `GET`, `POST`, `Group`, `Use` and `AddRoute`, but its `Use` adds middleware only to the routes it registers afterwards on that group. It can't reach `e.Use`, `e.Pre`, `e.HTTPErrorHandler` or `e.IPExtractor`, so the standard stack and its order (Decision 5) are the same whatever handlers a server lists, and no handler's middleware position depends on dig's order. That matches the constitution's rule that order comes from the member, never from registration. Server-wide Echo changes go through a Provider decoration, which still gets the `*echo.Echo` (Decision 4).

The Provider builds Echo with `echo.NewWithConfig(echo.Config{NoGroupAutoRegister404Routes: true})` (`echo.go:347-351`, `echo.go:395`, `group.go:19-23`). Without the flag, `Group.Use` registers not-found routes for the group's prefix, `""` and `"/*"`, with overwrite allowed (`group.go:34-52`). Every handler's group has the `""` prefix, so one handler calling `Use` would run its middleware on every unknown path on the server. Which handler's middleware ran would depend on dig's order, and auth on a handler's group would answer 401 for every unknown path. With the flag set, group middleware runs only on routes registered through that group after `Use` was called, because `AddRoute` copies the group's middleware into the route at that moment (`group.go:220-226`). The trade-off: an unknown path under a group's prefix (`/v1/x`) gets the router's 404 without running that group's middleware, the same answer every time.

This supersedes the round-one reasoning for leaving the flag unset, which was that it would stop group middleware such as CORS running on unmatched paths. That doesn't apply here: CORS is router-wide (`e.Use`, Decision 5), so it still runs on unmatched paths and preflights. *Review fix (planning review 2, Finding E): accepted by Saif on 2026-12-02.*

Rejected: `Register(e *echo.Echo)`, as in the earlier library. A handler's `e.Use` or `e.Pre` would apply to every route on the server, innermost, in dig's order, and a handler could replace the server's error handler or IP extractor. *Review fix (planning review, Finding A): accepted by Saif on 2026-12-02.*

`ProvideServer` takes no `anns ...fx.Annotation`: the variadic holds the handlers, and an annotation would have no single constructor to apply to. A handler or config constructor that needs a tagged dependency takes an `fx.In` struct with static tags, which the constitution already allows. The constitution's rule on forwarding annotations gains this exception.

Alternatives considered:

- **The earlier library's exported `ProvideHandler(name, ctor)` group.** Routes spread across modules, and a typo in a name contributes to a server that doesn't exist. Rejected; an exported `HandlerGroup(name)` with `ProvideHandler` is additive if another module ever needs to add routes.
- **A constructor returning `httprouter.Spec{Config, Handlers}`.** Type-checked at compile time, but every handler appears as a parameter and again in the slice. Rejected at the user's request.

### 3. The Config embeds httpserver's

`httprouter.Config` embeds `httpserver.Config` with `mapstructure:",squash"`, so the operator writes one block per server, with `cors` and `csrf` tables under it. It adds `body_limit` (int64 bytes, as Echo v5 takes it; zero means `DefaultBodyLimit`, 1 MiB), `context_timeout` (zero means `DefaultContextTimeout`, 2.5s), and the `CORSConfig` and `CSRFConfig` blocks. Negative values fail their `validate:"gte=0"` tags under their key, so they're reported in configvalidator's tag pass beside the server's host and port. *Code review fix (Finding 4): they were `ErrNegativeValue` from `Validate`, which configvalidator skips when any tag fails, so `port = 70000` hid them; the sentinel is gone.*

Embedding gives `Config` httpserver's `Validate`, which would hide httprouter's own checks, so `Config.Validate` joins `configvalidator.ValidateField(&c, &c.Config)` with the router's checks, the pattern the httpserver README documents.

Body limit and context timeout were options in the earlier library (`WithBodyLimit`, `WithContextTimeout`). An operator could tune both, and `ProvideServer` has no slot left for options, so they're Config, per the constitution's test. The 2.5s context timeout sits below httpserver's 10s write timeout deliberately: the handler gives up and renders a 503 before net/http cuts the connection. The README says so.

CORS drops the earlier library's `UnsafeWildcardOriginWithAllowCredentials`: Echo v5 refuses `*` with credentials and offers only a custom origin function as the escape, which is developer wiring, not config. `Validate` reports v5's refusals (no origin, `*` with credentials, and an origin that isn't `scheme://host[:port]`) as sentinels at load time, so they don't first surface when the Provider builds the middleware. CSRF keeps the earlier library's fields and checks (SameSite mode, `none` without Secure, token lookup syntax) and `trusted_origins`, whose origins it checks the same way; its token lookup accepts `param` beside `header`, `query` and `form`, and refuses `cookie`, which would check the token against the cookie it came from. *Code review fixes (Findings 1 and 3): origins weren't checked, so a malformed one failed startup with Echo's unkeyed error, and `param` was refused although Echo reads it.*

### 4. A Provider builds every router

`Provider` is `func(cfg Config, handlers []Handler, opts ...Option) (*echo.Echo, error)`, closing over the logger; `WithName` puts `server=<name>` on its records. It validates the Config it's handed, as the constitution asks of Provider closures, and builds the middleware through Echo's `ToMiddleware()` so configuration errors return rather than panic. `ProvideServer` builds each router through the graph's Provider with `WithName(name)`, per the constitution's rule for named instances. That keeps the standalone path and lets an `fx.Decorate` of the Provider at the app's root add Echo middleware to every router, which replaces the earlier library's `WithMiddleware` and `WithConfigure`.

A decoration's `e.Use` runs innermost. The inner Provider has already installed the standard stack, and Echo appends a later `Use` to the end of the chain (`echo.go`, `Use`), so decorated middleware runs after CORS, CSRF, the body limit and the context timeout, just before the handler, and inside `report` and Recover: its panics are recovered, rendered and reported like a handler's. Middleware that has to run before CORS or CSRF (auth that must see a preflight, say) belongs in httpserver's chain instead. *Review fix (planning review, Finding C): the decoration's position wasn't stated.*

It returns `*echo.Echo`, not `http.Handler`, so a standalone caller or a decoration can still add routes or a renderer.

### 5. The middleware stack

```
Pre:  RemoveTrailingSlash
      -- routing: c.Path() = route template --
Use:  report     (span name, http.route, error, panic log)
      Recover    (panic -> *middleware.PanicStackError)
      CORS       (if enabled)
      CSRF       (if enabled)
      BodyLimit
      ContextTimeout
      handler
error -> echo.ProblemDetailsHTTPErrorHandler(false)
```

`report` runs first after routing so it sees every error the chain returns, a recovered panic included, and the route template. Recover sits inside it and turns a panic into an error, so a panic renders and is reported like any other failure; `http.ErrAbortHandler` is re-panicked by Echo, as net/http expects. CORS runs before CSRF so a preflight is answered without a token. The order is fixed. Handlers can't add to it, since each registers on its own group (Decision 2). A Provider decoration can only append innermost (Decision 4). httpserver middleware (otelhttp, auth) wraps the whole router from outside.

### 6. Errors render through Echo's RFC 9457 handler

`e.HTTPErrorHandler` is `echo.ProblemDetailsHTTPErrorHandler(false)`: an `*echo.HTTPError`'s message becomes the detail, a `*echo.ProblemError` or `ProblemErrorer` is used as is, and any other error is a 500 whose detail doesn't reveal its message. This replaces the earlier library's `http/problem` module and its per-server writer. The README's examples return `echo.NewHTTPError` or `*echo.ProblemError` from handlers.

### 7. Route conflicts fail startup

Echo v5's `e.GET` and friends panic on a duplicate method and path, or a malformed route. The Provider recovers around each handler's `Register` and returns `ErrRouteRegistration`, wrapping the panic and naming the handler's type; `ProvideServer` wraps it with the server's name. fx doesn't recover constructor panics by default, so without this a typo'd route would crash the process instead of failing startup with a message.

`Handler.Register(g *echo.Group)` has no error return, like the earlier library's `Register(e *echo.Echo)`: handlers call `g.GET` and `g.Group`, and the recovery covers what they'd otherwise return. The recovery also catches unrelated panics in `Register`, such as a nil dereference, and wraps them the same way. That's acceptable: either way the server can't be built, and the error names the handler.

### 8. The router reports the route to the active span; otelhttp owns the span

Tracing is split. otelhttp runs as httpserver middleware (the httpserver README's example, order -900), so its span covers every request, including those httpserver middleware turns away before Echo. `report` enriches whatever span the request's context carries, through `trace.SpanFromContext`:

- names it `<METHOD> <route template>` and sets `http.route` (semconv's key) when a route matched, and only then (see below);
- records the error the chain returned;
- sets the status to error for a 5xx, taking the status the client gets: the status already sent when the response was committed (`echo.ResolveResponseStatus`), otherwise what `echo.ProblemDetailsHTTPErrorHandler` will render, in its order (an `*echo.ProblemError`'s status, a `ProblemErrorer`'s, the error's `HTTPStatusCoder`, else 500); a 4xx leaves the status alone, per OpenTelemetry's server-span rules. *Code review fix (Finding 2): it took `echo.HTTPStatusCoder`, else 500, which marked a `ProblemErrorer`'s 404 and a streamed 200 as 5xx;*
- logs a `*middleware.PanicStackError` at Error with its stack, through the router's named logger, with the request's context so the record carries the trace id.

A route counts as matched only when `c.RouteInfo().Name` is neither `echo.NotFoundRouteName` nor `echo.MethodNotAllowedRouteName` (`router.go:54-56`), and `c.RouteInfo().Method` isn't `echo.RouteNotFound` (`echo.go:185`). `c.Path()` can't decide it, because Echo sets it even when no route matched:

- on a 405, a path match with no handler for the method, it's the node's template (`router.go:1164-1180`, `router.go:1201`), so `POST /users` against a GET-only `/users` would be named `POST /users` with an `http.route` no route serves;
- for a request caught by a not-found route, such as one a handler registers with `g.RouteNotFound("/*", h)`, it's `/*` or `/v1/*` (`router.go:1167-1171`);
- only when nothing matched at all is the route info empty (`router.go:1141-1144`).

*Review fix (planning review 2, Finding D).*

It starts no span and needs no tracer provider: `go.opentelemetry.io/otel/trace` is a small API module with no SDK, so it stays in the root package, not a subpackage. Without a recording span every call is a no-op.

Alternatives considered:

- **`github.com/labstack/echo-otel/v5`.** The maintained v5 instrumentation, but it starts its own span inside Echo, duplicating otelhttp's, and pulls the b3 propagator and its own metrics. It fits an app that wants Echo-only tracing; that app can add it through a Provider decoration.
- **`go.opentelemetry.io/contrib/.../otelecho`.** Echo v4 only, and deprecated in favour of echo-otel.
- **The router starts the span itself.** It would take the tracer provider and propagator, and miss requests rejected before Echo. Rejected.

### 9. Client IP stays the remote address

The Provider leaves `e.IPExtractor` unset, so `c.RealIP()` is the remote address's host, which trusts no header. A later httpserver middleware will resolve the client IP through trusted proxies; httprouter will then set `e.IPExtractor` to read it, an additive change. The earlier library's `trusted_proxies` and `server.ClientIP` aren't ported.

### 10. Names are checked before tags are built

`ProvideServer` checks the name (non-empty; letters, digits, `-`, `_`, `.`) and fails through `fx.Error` with httprouter's own `ErrInvalidName` before it builds the private group tag, since a quote in the name would break fx's tag parsing before httpserver ever saw it. A name already provided is left to httpserver's duplicate-name failure.

### Dependencies

- **`github.com/labstack/echo/v5`.** Routing with templates, binding, CORS, CSRF, body limits and RFC 9457 rendering are solved, fiddly problems; Echo is what the earlier library used, and v5 is its current major.
- **`go.opentelemetry.io/otel/trace` and `go.opentelemetry.io/otel/semconv`.** The span API and the `http.route` key, rather than a hand-typed attribute name.
- **In-repo:** `http/httpserver` (published) and `config/configvalidator` (published).

### For docs/http.md at archive

Roll up Decision 1 (why httprouter is a layer over httpserver), Decision 2's private group and missing annotations, its per-handler groups and why `NoGroupAutoRegister404Routes` is set, Decision 4's position of decorated middleware (innermost, inside Recover), and Decision 8's tracing split.

## Risks / Trade-offs

- [Echo v5 minor releases have changed behaviour (v5.4 added the RFC 9457 handler and duplicate-route errors)] → Pin a v5.4.x minimum in go.mod; tests cover duplicate routes, problem rendering and Recover's error, so a behaviour change fails CI on the bump.
- [Handler type errors surface at startup, not compile time] → fx's `As` error names the constructor; tests cover a constructor whose result doesn't implement `Handler`.
- [Two constitution exceptions in one module invite more] → Each is worded narrowly (a layer over a sibling; a variadic of provided constructors) and docs/http.md records why.
- [A server's handlers can't be shared or extended from another module] → Intended. An exported group is an additive change if a real case appears.
- [The span name depends on otelhttp not renaming the span at its end] → otelhttp names its span only at start; a test with otelhttp in the chain asserts the final name.
- [An unknown path under a group's prefix doesn't run that group's middleware (Decision 2's `NoGroupAutoRegister404Routes`)] → Intended: it gets the router's 404, the same answer every time. Per-group CORS therefore wouldn't answer preflights on unmatched paths, so the README points to the router's `cors` block instead. Group middleware applies only to routes added after `Use`, so the README says to call `Use` first. *Review fix (planning review 2, Finding E): replaces round one's Finding B entry, whose README rules the flag makes unnecessary.*
- [A context timeout above the write timeout lets net/http cut a response the handler is still writing] → The README states the relationship; validation doesn't couple the two, since streaming handlers extend their own deadlines.

## Deviations found while applying

- **Duplicate routes needed an explicit router.** Decision 2 and Decision 7 say Echo v5 rejects a duplicate method and path. Only its router does, when `AllowOverwritingRoute` is false: `echo.New` builds the default router with it true (`echo.go:413-415`), so the later route silently wins. The Provider passes `Router: echo.NewRouter(echo.RouterConfig{})` in `echo.NewWithConfig`, which flips that one setting. Behaviour now matches the spec; the README and docs/http.md say why.
- **The panicking-Register test writes to a nil map, not through a nil pointer.** Task 3.4 (review round 2, Finding F) asks for a nil dereference. On this workstation (Go 1.27.4, darwin/arm64, macOS 27.2) a nil-pointer fault hangs the process instead of panicking, inside and outside the sandbox, while non-signal runtime panics recover normally (reproduced with a ten-line program). The test uses an assignment to a nil map, also a `runtime.Error` unrelated to routing, and asserts it's wrapped in `ErrRouteRegistration` naming the handler's type. The recovery path is the same.
- **report lives in its own file.** The task list names `provider.go` for the Provider and is silent on the report middleware; it went in `report.go`, one file per idea, with its tests in `report_test.go`.

## Fixes from code review

Review of commit 9646971, approved by Saif on 2026-12-02. Each fix has a test that failed before it.

1. **Malformed origins passed validation.** `CORSConfig.Validate` and `CSRFConfig.Validate` now return `ErrInvalidOrigin` under `allow_origins` or `trusted_origins` for an origin other than `*` without a scheme or host, or with a path, query or fragment, as Echo's `validateOrigin` refuses. Decision 3 amended.
   Re-check follow-up: `checkOrigins` skipped `*` for both callers, but only Echo's CORS middleware reads it as a wildcard; Echo's CSRF middleware refuses it as missing a scheme (`middleware/csrf.go:153-154`). `CORSConfig.Validate` now drops `*` before checking, and a `*` trusted origin fails with `ErrInvalidOrigin`.
2. **The span's status could disagree with the response.** `report` takes the status the client gets (Decision 8, amended): a committed response's status, else the error handler's own precedence, so a `ProblemErrorer` with status 404 and an error after a streamed 200 no longer set the status to error. `ProblemErrorer` isn't an error interface, so `errors.AsType` goes through a local `problemErrorer` interface that embeds `error`.
3. **`param` token lookups were refused.** Accepted now; `cookie` stays refused, with the reason in the godoc, README and spec.
4. **A failing tag hid the router's problems.** `body_limit` and `context_timeout` are `gte=0` tags, so they're reported with the server's host and port in one pass, and `ErrNegativeValue` is removed. The trade-off: httpserver checks its timeouts in `Validate`, which configvalidator skips once any tag fails, so a negative `body_limit` now hides a negative `shutdown_timeout` until it's fixed, where before it was the other way round. The spec's "Server and router problems together" scenario now pairs `shutdown_timeout` with missing CORS origins, both `Validate` checks, and a new "Shape problems are reported first" requirement covers the tag pass. Moving httpserver's timeouts to tags would remove the trade-off; that's an httpserver change, not made here.
5. **docs/http.md linked an archive that doesn't exist yet.** It links this change's design.md; a workflow follow-up repoints it on archive.
6. **The tag form with an action and an instance name was undefined.** The constitution now says the name goes last, `<module>:<purpose>::<action>:<name>`, as httprouter's private tags already do. No existing private tag carries an instance name, so nothing else changes.

## Migration Plan

New module; nothing migrates. The constitution amendments and the `docs/http.md` section land in the same pull request. Merging publishes `http/httprouter/v0.1.0`. Services moving over from the earlier library replace `router.ProvideHandler` calls with handlers listed in `httprouter.ProvideServer`, the problem module with returned `*echo.HTTPError` or `*echo.ProblemError`, and request-id and access-log reliance with otelhttp and trace-correlated logs.

## Archive record

Archived on 2026-12-02, after PR #39 merged as 4dfb927 and published `http/httprouter/v0.1.0`.

- **What shipped:** the design as written, with the three deviations and seven review fixes above. Tasks 2.2 and 3.3 still name `ErrNegativeValue`; task 7.4 superseded them, and the sentinel never shipped.
- **Rolled into docs:** Decision 1 (the layering), Decision 2 (the private handler group, no annotations, per-handler groups and `NoGroupAutoRegister404Routes`), Decision 4 (where decorated middleware lands) and Decision 8 (the tracing split) are in `docs/http.md`, "httprouter is a layer over httpserver", now linked to this archive.
- **Constitution:** the three amendments landed with the change: a layer over a sibling imports it, a helper whose variadic is provided constructors takes no annotations, and a private tag with an action and an instance name puts the name last.
- **Open follow-ups:**
  - httpserver's timeout checks move to `gte=0` tags, closing review fix 4's trade-off. Parked by Saif on 2026-12-02.
  - Client IP through trusted proxies, as an httpserver middleware httprouter's `e.IPExtractor` then reads (Decision 9). Parked earlier.
  - A request validator helper and HTTP metrics through otelhttp's labeler once `telemetry/metric` exists (Non-Goals). Not started.
