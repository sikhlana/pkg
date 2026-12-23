## Context

See proposal.md for why. httprouter sets `echo.ProblemDetailsHTTPErrorHandler(false)` as every router's error handler, and its `report` middleware re-derives that handler's status precedence in `responseStatus` and `problemOf` so the span's status matches the response. httpnegotiation's errors carry `StatusCode() int`, Echo's `HTTPStatusCoder`, for that handler to read.

The source is the earlier library's `http/problem` and its Echo bridge, `http/router.WithProblemDetails`. That module is wired per server through a router option, needs an fx-supplied service name, and composes `type` from it.

## Goals / Non-Goals

**Goals:**

- One problem shape for routers and plain net/http middleware, with errors opting in to every member a client sees.
- Room for an error to carry extension members, so httpvalidation's field violations need nothing further from httprouter.
- No change in how Echo's own errors render beyond the added members.

**Non-Goals:**

- Decoding problems in httprestclient into typed errors (parked).
- Request-id, Cloudflare-ray or trace-id extractors. The group is the seam; a trace-id extractor can follow without touching the core.
- Negotiating the problem's encoding: problems stay `application/problem+json`, as httpnegotiation already decided.

## Decisions

### 1. A module of its own, usable from plain net/http

httpproblem doesn't import Echo. Its writer takes `http.ResponseWriter` and `*http.Request`, so httpserver middleware, which runs outside Echo, writes the same problems a router does. httprestclient could later use the same problem type without Echo in its graph.

Alternative: problem rendering inside httprouter only. Rejected because middleware rejecting a request before the router would answer in plain text while handlers answer in problems, in the same API.

### 2. The Echo bridge is httprouter's `problem.go`, always on

Problem rendering is something every router always does, like binding through httpnegotiation, so httprouter owns the bridge as it owns `negotiation.go`, and imports the httpproblem core. There's no switch: every router renders through httpproblem.

Alternatives: an `httpproblem/echoproblem` sub-package plugged into an optional `ErrorHandler` on httprouter's `ProviderParams`, or an `fx.Decorate` of the Provider that swaps the handler. Both were rejected. Problem rendering isn't optional, so a switch would give httprouter two rendering behaviours to specify. A decoration reaches only its own scope and below, and two decorations would fight over the handler. The same reasoning keeps negotiation in httprouter.

### 3. Status is Echo's `StatusCode() int`

The earlier library used `HTTPStatus() int`. Using Echo's `StatusCode()` means Echo's `HTTPError` and `ProblemError`, httpnegotiation's errors and httpproblem all agree on one method. An error written for Echo's handler renders the same here, and Echo's `ResolveResponseStatus` reads the same status the problem carries.

The other interfaces keep the earlier library's names: title, detail, type, code, instance and extensions. Each is checked with `errors.AsType` along the chain, the outermost match winning (the first found unwrapping from the error itself), as in the earlier library.

### 4. Each error owns its `type`

`Typer` returns the full URI reference, written as given, or nothing for `about:blank`. The earlier library turned a slug into `urn:{service}:{slug}`, which needed a service name in the graph and panicked on a malformed one. Nothing here supplies a service name, and an error that owns its full identity needs no graph value.

As a result, `code` can no longer default to the type's slug: it's the error's `Coder` value, or the status text in snake_case, left out for a status without text.

### 5. Echo's errors through the bridge

The bridge resolves in Echo's handler's order, so rendering and span status keep matching:

1. A committed response renders nothing, as today.
2. `*echo.ProblemError` in the chain: its members become the problem's, code from its status. A `ProblemErrorer` does the same with the problem it returns, or a 500 with none.
3. `*echo.HTTPError`: an adapter carries its status, and its message as the detail when non-empty, and unwraps to the error it wraps. Being the outermost match, the adapter's status and detail win, and the wrapped error contributes type, code, title, instance and extensions. This keeps today's rendering of an HTTP error's message and lets httpvalidation wrap its error in one, as the earlier library's validator adapter does.
4. Any other error goes to httpproblem as it is.

`report.responseStatus` calls the same resolution instead of its own `problemOf`, so the span's status can't drift from the response. Extractors run for every case, Echo's problem errors included.

### 6. Shaped like httpnegotiation's codecs: no Module, a group

The core has a writer built from extractors, as a Negotiator is built from codecs, and the zero writer has none. `ExtractorGroup` is the tag constant `group:"httpproblem:extractor"`, and `ProvideExtractor` tags a constructor's result into it with `fx.ResultTags` alone. Unlike `ProvideCodec`, it can't use `fx.As`, which takes interfaces and `Extractor` is a func type, so the constructor must return `httpproblem.Extractor` itself (returning a func literal from it is fine). One declared to return a bare `func(context.Context) map[string]any` would be provided under that unnamed type and never reach the group, with no error; the godoc and README row say so. Collectors declare `[]httpproblem.Extractor` with the literal tag `group:"httpproblem:extractor"`, since struct tags can't reference the constant: httprouter's `ProviderParams.Extractors` does, and builds a writer per router, and an app's middleware does the same in its own `fx.In`.

The earlier library's `Module` provided a singleton writer needing a Config, a logger and a service name. With all three gone, there's nothing for a Module to own.

### 7. Dropped from the port

- `Debug` and the `chain` extension: an error chain never reaches a client, in any environment.
- Logging 5xx in the writer: httprouter's `report` records every error on the span, and its panic log stays.
- The request-id and Cloudflare-ray middleware and their context carriers: telemetry replaced request ids; an extractor can add either later.
- The `dd` sub-package: Datadog is out of scope.
- `problemtest` and its `SpyWriter`: the writer is stateless and tested through `httptest`, so no spy.

### 8. Encoding

The ordered `MarshalJSON` comes across from the earlier library: defined members in order, then extension members sorted by name, reserved names dropped. The body is encoded before anything is written. Before writing, the writer removes `Content-Encoding`, `Content-Length` and `Content-Disposition`, as Echo's handler does in `clearRepresentationHeaders`: they described the body the handler meant to send, and a download that fails would otherwise save the problem as a file or fail on the length. It's in the core writer, so routers and plain net/http middleware both get it. When an extension member can't be encoded, the problem is encoded again without extension members, so an error never leaves a response unwritten, which net/http would send as an empty 200.

### Dependencies

None new: the standard library and fx. RFC 9457 has nothing a library needs to solve, and the earlier library's code is the maintained source being ported.

### Review fixes (planning review, 2026-12-04)

1. The writer clears `Content-Encoding`, `Content-Length` and `Content-Disposition` before writing, matching Echo's `clearRepresentationHeaders` (Decision 8), with a new spec requirement and its scenarios.
2. `instance` defaults to the request's escaped path (`r.URL.EscapedPath()`), so it stays a URI reference: `/files/My%20Doc`, not `/files/My Doc`.
3. "Closest to the root" became "the outermost match winning (the first found unwrapping from the error itself)" in the spec and Decisions 3 and 5, with a spec scenario where an outer status beats a wrapped one.
4. `ProvideExtractor` uses `fx.ResultTags` alone, and its constructor must return `httpproblem.Extractor`; collectors use the literal group tag on a `[]httpproblem.Extractor` field (Decision 6).
5. Noted, not acted on: HEAD responses keep a body (net/http discards it), and an outer error wrapping an `*echo.HTTPError` loses its own interfaces to the adapter (no realistic caller). `problemtest` is listed as dropped (Decision 7).

### Review fixes (code review, 2026-12-04, at 2e33fcf)

1. An error whose `StatusCode()` returns 0 made the writer call `WriteHeader(0)`, which panics and drops the connection. `From` now treats 0 as no status and uses 500, without looking further down the chain, as Echo's `StatusCode` and `ResolveResponseStatus` do. New spec scenario "A zero status", with tests in `from_test.go` and `writer_test.go`; the StatusCoder godoc and README row say so.
2. The README's Exported Members gained rows for the interface methods and the Details fields, as the constitution requires.
3. The `docs/http.md` link to this design moves at archive; tasks.md's Workflow follow-up says to re-point it.
4. `details.go` spells the defined member names once, in `definedMembers`, which also drives the reserved-name check; `definedCount` is gone. Encoding is unchanged.
5. Noted, not acted on: a status outside 100 to 999 other than 0 still panics in `WriteHeader`; no realistic error carries one.

### Review fixes (code review, 2026-12-04, at f17867d)

1. httprouter's Provider godoc had a 177-column line; rewrapped at 120, wording unchanged.
2. The change was archived on pull request 2's branch, with this record, the `docs/http.md` link re-pointed at the archive and the remaining rationale rolled into its httpproblem section.

### For docs/http.md at archive

Decisions 1, 2, 3 and 5 are durable rationale: a new section, "httpproblem: one problem shape inside and outside the router", beside the httpnegotiation one, including why problem rendering lives in httprouter rather than a plug.

## Risks / Trade-offs

- [Response bodies change: every problem gains `code` and `instance`] → Additive JSON members. Clients that reject unknown members would notice; none are known. httprouter takes a minor bump and the change is called out in its README.
- [`instance` exposes the request path] → The client sent that path, and it's written escaped, as sent. An error that shouldn't echo it provides its own instance.
- [The span's status could drift from the response if the bridge and `report` resolve status differently] → One function serves both, and the span status scenarios in the httprouter spec test it.
- [An `HTTPError` without a message whose wrapped error has no detail renders without a detail] → Same as Echo's handler today.

## Migration Plan

Two release tiers: httpproblem merges and publishes 0.1.0 first; httprouter then requires the published version in its own PR. Handlers need no change. Apps that matched on response bodies see the two new members.

## Implementation notes

Pull request 1 (`http/httpproblem` 0.1.0, #58):

1. The status interface is named `StatusCoder`; the others keep the earlier library's names (`Titler`, `Detailer`, `Typer`, `Coder`, `Instancer`, `Extender`).
2. Extension members are an exported `Details.Extensions` map, not the earlier library's `SetExtension` and `Extension` methods: those mixed pointer and value receivers on one type, which the constitution forbids. `From` copies the error's map, so the writer's merge never changes the error's.
3. The signatures are `From(r, err)` and `Writer.WriteError(rw, r, err)`. `WriteError` returns nothing: the only error left at that point is the response write, which a handler can't act on.
4. The writer's response write carries a line-level `//nolint:gosec` for G705: the body is JSON written as `application/problem+json`, never HTML.
5. The module's go.mod raises the indirect `golang.org/x/sys`, `go.uber.org/zap` and `go.uber.org/multierr` to httpnegotiation's versions, clearing a module-level govulncheck finding, under `GOWORK=off`, against the 2022 `x/sys` that minimal version selection had picked.

Pull request 2 (httprouter 0.5.0):

6. Echo's problem errors render through `echoProblemError`, which carries a copy of the problem with Echo's defaults applied (500, `about:blank`, the status's text), so a shared sentinel stays untouched. It implements `Instancer` only through `instancedEchoProblemError`, for a problem with an instance of its own: an empty instance would otherwise replace httpproblem's request-path default with nothing.
7. Echo's HTTP errors render through `httpError`, and through `detailedHTTPError` only when the message is non-empty, for the same reason: an empty detail from the outermost match would hide the wrapped error's.
8. `NewProvider` builds one writer from the extractors and shares it across the routers it builds, rather than one per router; the writer holds no state, so they behave the same.
9. Echo's own sentinels (`ErrNotFound`, `ErrMethodNotAllowed`, the body limit's 413, the timeout's 503) are unexported `httpError` values carrying only a status, so they reach httpproblem as they are.
10. HEAD responses still carry a problem body, which net/http discards; Echo's handler sent none (noted at planning, not acted on).

## Follow-ups left open

- Decoding problems in httprestclient into typed errors (parked; Non-Goals).
- A trace-id extractor: the extractor group is the seam, and it can follow without touching the core.
- `add-httpvalidation`, starting from `origin/main` after pull request 2 merges, reporting field violations through httpproblem's `Extender` inside an `*echo.HTTPError`.
- The archived rationale lives in `docs/http.md`'s httpproblem section, which links here.
