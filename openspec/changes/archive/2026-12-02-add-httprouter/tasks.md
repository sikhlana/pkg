## 1. Scaffold

The module is new, so it starts at 0.1.0 with no bump task. httpserver isn't changed, so it gets no bump either. No mocked interface is involved, so there's no go generate task. Nothing is copied from the earlier library's `http/router`: every block is rewritten for Echo v5, with fresh godoc and comments.

- [x] 1.1 Run `git fetch`, then branch `add-httprouter` off `origin/main` (`~/.ai/tools/branch_from_origin.py add-httprouter`). Done when `git log -1` shows `origin/main`'s head.
- [x] 1.2 Create `http/httprouter/` with:
  - a `go.mod` for `github.com/sikhlana/pkg/http/httprouter`, with the go directive from `.go-version`;
  - a `VERSION` containing `0.1.0`;
  - the files laid out per the constitution: `httprouter.go` (package doc), `config.go`, `provider.go`, `server.go`, `errors.go`, `module.go`.

  Register `./http/httprouter` in the root `go.work`. Require `github.com/labstack/echo/v5` at v5.4.7, the published `http/httpserver` v0.2.0 and `config/configvalidator`, fx, `go.opentelemetry.io/otel/trace`, `go.opentelemetry.io/otel/semconv`, and testify. Done when `go build ./...` passes in the module.

## 2. Config

- [x] 2.1 `config.go`, per design Decision 3:
  - `Config` embeds `httpserver.Config` with `mapstructure:",squash"`, plus `body_limit` (int64 bytes), `context_timeout`, `cors` (`CORSConfig`) and `csrf` (`CSRFConfig`);
  - `DefaultBodyLimit` (1 MiB) and `DefaultContextTimeout` (2.5s), each with an unexported resolver;
  - `CORSConfig` keeps the earlier library's fields minus `UnsafeWildcardOriginWithAllowCredentials`;
  - `CSRFConfig` keeps the earlier library's fields, including `trusted_origins`;
  - conversion to Echo v5's `middleware.CORSConfig` and `middleware.CSRFConfig`.

  Done when the package builds.
- [x] 2.2 `Config.Validate` joins `configvalidator.ValidateField(&c, &c.Config)` with:
  - `ErrNegativeValue` for `body_limit` and `context_timeout`;
  - CORS, only when enabled: `ErrCORSNoOrigins` and `ErrCORSWildcardCredentials`;
  - CSRF, only when enabled: `ErrCSRFInvalidSameSite`, `ErrCSRFSameSiteNoneRequiresSecure` and `ErrCSRFInvalidTokenLookup`.

  Every sentinel goes in `errors.go`. Done when the package builds.
- [x] 2.3 Tests in `config_test.go` for the spec's "Config defaults and validation", "CORS only when enabled" and "CSRF only when enabled" validation scenarios:
  - zero values resolving to the defaults;
  - server and router problems reported together, each under its key;
  - one block loaded through configloader with `port`, `body_limit` and `cors.enabled` side by side;
  - each CORS and CSRF sentinel;
  - disabled blocks with invalid settings passing.

  Done when `go test -run 'TestConfig' -v ./...` passes.

## 3. Provider, handlers and the request stack

- [x] 3.1 `provider.go`, per design Decisions 2, 4, 5, 6, 7 and 9:
  - `Handler` with `Register(g *echo.Group)`;
  - `Provider`, `ProviderParams` and `NewProvider`, closing over the logger;
  - `Option` and `WithName`.

  The Provider:
  - builds Echo with `echo.NewWithConfig(echo.Config{NoGroupAutoRegister404Routes: true})` (Decision 2, review Finding E);
  - validates the Config and fails on an invalid one;
  - sets `e.Logger` to the named logger and leaves `e.IPExtractor` unset;
  - sets `e.HTTPErrorHandler` to `echo.ProblemDetailsHTTPErrorHandler(false)`;
  - builds RemoveTrailingSlash (Pre), then report, Recover, CORS and CSRF when enabled, BodyLimit and ContextTimeout (Use), all through `ToMiddleware()` so errors return;
  - drops nil handlers, including a nil pointer or func behind the interface;
  - calls each handler's `Register` on its own `e.Group("")`, recovering a panic into `ErrRouteRegistration` that wraps the panic and names the handler's type;
  - returns `*echo.Echo`.

  Done when the package builds.
- [x] 3.2 The report middleware (Decision 8):
  - it uses `trace.SpanFromContext`;
  - when a route matched, it names the span `<METHOD> <route template>` and sets semconv's `http.route`. A route counts as matched only when `c.RouteInfo().Name` is neither `echo.NotFoundRouteName` nor `echo.MethodNotAllowedRouteName` and `c.RouteInfo().Method` isn't `echo.RouteNotFound`, never by `c.Path()` (Decision 8, review Finding D);
  - it records the chain's error;
  - it sets the span's status to error for a 5xx, taking the status the client gets (a committed response's, else what the error handler renders: `*echo.ProblemError`, `ProblemErrorer`, `echo.HTTPStatusCoder`, else 500), and leaves the status alone for a 4xx (amended by code review Finding 2, task 7.2);
  - it logs a `*middleware.PanicStackError` at Error with its stack, through the named logger with the request's context;
  - it starts no span.

  Done when the package builds.
- [x] 3.3 Tests in `provider_test.go`, routers built through `NewProvider` and served with `httptest`, for the spec's "The standard request handling", "Errors render as problem details", "The client IP is the remote address" and "Routers without fx" scenarios:
  - a trailing slash routing to `/users`;
  - a body over the limit giving 413;
  - a handler outliving the context timeout giving 503;
  - a panic giving a 500 problem-details body and an Error record with the stack and `server=api` (via a recording `slog.Handler`);
  - `http.ErrAbortHandler` reaching net/http with no 500 body;
  - an `*echo.HTTPError` 409 with its message as the detail;
  - a plain error's message absent from the 500 body;
  - an unknown route giving a 404 problem body;
  - a forged `X-Forwarded-For` ignored by `RealIP`;
  - an invalid Config failing with `ErrNegativeValue`;
  - CORS preflights allowed or refused;
  - CSRF with a missing token (400) and a wrong token (403).

  Done when `go test -run 'TestProvider' -v ./...` passes.
- [x] 3.4 Tests for the spec's "Handlers and route conflicts" and "A handler's middleware stays on its routes" (review Findings A and E):
  - Handler scoping: handler X adds a middleware on its group and registers `GET /x`, handler Y registers `GET /y`. A request to `/x` runs the middleware and one to `/y` doesn't.
  - An unknown path: handler X adds a middleware on its group, and a request matching no route doesn't run it and gets a 404 problem body (Finding E).
  - Two handlers each calling `Use` on their own groups: each serves its own routes with only its own middleware (Finding E).
  - The standard stack is unchanged by handlers: with X listed, a panic in Y still renders a 500 problem body and is logged.
  - Route errors: two distinct handler types both registering `GET /users` fail with an error matching `ErrRouteRegistration` whose message names one of the two types (dig's order decides which, so don't assert which). A handler whose `Register` panics with a nil dereference fails with `ErrRouteRegistration` naming its type (review round 2, Finding F).
  - Handler count: a nil handler is left out, and no handlers give a 404 problem body.

  Done when `go test -run 'TestHandler' -v ./...` passes.
- [x] 3.5 Span tests with `sdktrace` and `tracetest.SpanRecorder` (test-only dependency):
  - `GET /users/42` on `/users/:id` names the span `GET /users/:id` and sets `http.route`;
  - a 500 records the error with status error;
  - a 404 `HTTPError` records the error without status error;
  - an unmatched route leaves the span's name alone;
  - a 405 (`POST` to a GET-only route) leaves the span's name alone and sets no `http.route` (Finding D);
  - a request caught by a not-found route the handler registered (`g.RouteNotFound("/*", h)`) leaves the span's name alone and sets no `http.route` (Finding D);
  - a request with no span in its context creates none.

  Run one case with otelhttp in front (test-only dependency) to prove the final span name survives otelhttp's end. Done when `go test -run 'TestSpan' -v ./...` passes.

## 4. fx wiring

- [x] 4.1 `server.go`: `ProvideServer(name, config, handlers...)`, per design Decisions 1, 2 and 10:
  - check the name first and fail through `fx.Error` with `ErrInvalidName`;
  - annotate each handler constructor with `fx.As(new(Handler))` and the private tag `group:"httprouter:handler::provided:<name>"`;
  - provide the config constructor's `Config` privately;
  - register through `httpserver.ProvideServer(name, ...)` with a constructor that collects the group and builds the router through the graph's Provider with `WithName(name)`;
  - wrap any build failure with the server's name.

  `module.go`: `Module` (`fx.Module("httprouter")`) providing `NewProvider`. Done when the package builds.
- [x] 4.2 Tests under `fxtest`, with the real `httpserver.Module` and `httprouter.Module` and `fx.Supply` for config and logger, plus `kernelrun.Run` with `httpserver.ProvideRunner` where a command runs a server, for the spec's "A server declared with its routes" scenarios:
  - `GET /ping` served through httpserver;
  - a command that neither runs nor injects `api` calling no config or handler constructor (counted);
  - httpserver middleware for `api` running before the router;
  - `api` declared twice (httprouter and httpserver) failing startup;
  - `api:v1` failing with `ErrInvalidName`;
  - one handler constructor listed for two servers building two instances;
  - a constructor whose result doesn't implement `Handler` failing startup;
  - a duplicate route failing startup with `ErrRouteRegistration` naming the server.

  Done when `go test -run 'TestProvideServer' -v ./...` passes.
- [x] 4.3 Test a Provider decoration at the app root (review Finding C):
  - decorated `e.Use` middleware runs on every route, after CORS, CSRF, the body limit and the context timeout;
  - a panic in it is recovered, rendered as a 500 problem body and logged by report.

  Done when `go test -run 'TestDecoratedProvider' -v ./...` passes.

## 5. Constitution and docs

- [x] 5.1 Make the two amendments in `openspec/config.yaml` (design Decisions 1 and 2):
  - a module that is a layer over a sibling (httprouter over httpserver) imports it, as an exception to the sibling-integration rule;
  - a helper whose variadic is taken by constructors it provides takes no annotations.

  Done when `openspec validate add-httprouter --strict` still passes.
- [x] 5.2 Add a `docs/http.md` section from design.md's "For docs/http.md at archive" list:
  - why httprouter is a layer over httpserver;
  - the private handler group, the per-handler groups and why there are no annotations;
  - why `NoGroupAutoRegister404Routes` is set;
  - where decorated middleware lands;
  - the tracing split.

  Done when the section links the archived change.
- [x] 5.3 Write `http/httprouter/README.md` in the constitution's order:
  - overview;
  - Configuration, with the embedded server keys and `body_limit`, `context_timeout`, `cors` and `csrf`, plus the context-timeout versus write-timeout note;
  - Exported Members;
  - Usage, Standalone (`NewProvider`, `httptest`);
  - Usage, With fx: `httprouter.ProvideServer` beside `httpserver.ProvideRunner` and otelhttp through `httpserver.ProvideMiddleware`; handlers registering on their own group; returning `echo.NewHTTPError` or `*echo.ProblemError`; nil handlers for conditional routes; decorated middleware running innermost (Finding C); CORS through the router's `cors` block, not per-group CORS, which doesn't answer preflights on unmatched paths; calling a group's `Use` before adding its routes (Finding E).

  No backticks in table cells. Done when every exported symbol has a row.
- [x] 5.4 Add the `httprouter` row to the root `README.md` Modules table, in alphabetical order. Done when the table's column counts match.

## 6. Verification

- [x] 6.1 In `http/httprouter/`, run the constitution's chain:
  1. `modernize -fix ./...`;
  2. `golangci-lint run --fix ./...`, then again without `--fix` if it changed files;
  3. the full `go test ./...` plus `go test -race ./...`;
  4. `govulncheck ./...`, built from `tools/release`'s pinned version.

  Done when each command exits 0.
- [x] 6.2 Run `go test -short ./...` across every module in `go.work`. If it fails, fix it and repeat 6.1 and 6.2. Done when the sweep prints a passing line for every module.

## 7. Code review fixes

- [x] 7.1 Malformed origins fail validation: `ErrInvalidOrigin` from `CORSConfig.Validate` (allow_origins) and `CSRFConfig.Validate` (trusted_origins). Tests: `TestConfigRejectsMalformedOrigins` (`app.example.com` and `https://app.example.com/path`, both blocks), `TestConfigAcceptsWellFormedOrigins` (`https://app.example.com`, `http://localhost:8080`), and `TestConfigIgnoresDisabledBlocks` with bad origins in disabled blocks.
- [x] 7.2 The span's status follows the response: committed status, else the error handler's precedence. Tests: `TestSpanTakesTheStatusFromAProblemErrorer` (a ProblemErrorer-only 404 leaves the status unset) and `TestSpanKeepsACommittedStatus` (an error after a written 200 leaves it unset).
- [x] 7.3 `param:` token lookups are accepted; `cookie:` stays refused, with the reason documented. Tests: `TestConfigAcceptsValidCSRF` with `param:csrf`, and the `cookie source` case of `TestConfigValidatesEnabledCSRF`.
- [x] 7.4 `body_limit` and `context_timeout` move to `gte=0` tags and `ErrNegativeValue` is removed. Tests: `TestConfigReportsTagProblemsTogether` (`port = 70000` with `body_limit = -1` reports both), `TestConfigRejectsNegativeLimits`, `TestConfigReportsServerAndRouterProblemsTogether` and `TestProviderRejectsAnInvalidConfig` reworked.
- [x] 7.5 docs/http.md links this change's design.md, with a follow-up to repoint it on archive. No test: a docs link.
- [x] 7.6 The constitution defines the tag form with an action and an instance name, `<module>:<purpose>::<action>:<name>`. No test: a constitution rule; httpserver's private tags checked first.

- [x] 7.7 A `*` CSRF trusted origin fails validation with `ErrInvalidOrigin` under `csrf.trusted_origins`: only CORS reads `*` as a wildcard, so `checkOrigins` checks every entry and `CORSConfig.Validate` drops `*` before calling it. Tests: `TestConfigRejectsAWildcardTrustedOrigin`, and `TestConfigAcceptsAWildcardAllowedOrigin` (CORS `*` without credentials still passes).

## Workflow follow-up

- Open the pull request as a draft, titled `feat(httprouter): add httprouter on echo v5`. Mark it ready once CI is green and Saif says so.
- After merge, check that `http/httprouter/v0.1.0` was published.
- On archive, repoint docs/http.md's add-httprouter link at the archived path.
- Archive the change, recording deviations and review fixes in design.md and rolling the flagged rationale into `docs/http.md`.
