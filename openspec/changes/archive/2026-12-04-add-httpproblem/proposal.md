## Why

httprouter renders errors through Echo's `ProblemDetailsHTTPErrorHandler`, whose `ProblemError` holds only the five RFC 9457 members: an error can't carry a stable `code` for clients to switch on, its own `type`, or extension members such as a validation failure's per-field errors. Middleware wrapped around a router through httpserver, such as auth, runs outside Echo and can't render a problem at all. The earlier library's `http/problem` solved both with small opt-in error interfaces and a net/http writer. This change ports it as `http/httpproblem`, so the planned httpvalidation can report field violations through it, and makes it how every router renders errors.

## What Changes

- New module `http/httpproblem` (`github.com/sikhlana/pkg/http/httpproblem`), starting at 0.1.0, on the standard library and fx alone:
  - Opt-in interfaces an error implements to shape its problem: its status (Echo's `StatusCode() int`, which Echo's errors and httpnegotiation's already implement), title, detail, `type`, `code`, instance and extension members. An error implementing none renders as a bare 500 that never reveals its message.
  - The problem itself: the RFC 9457 members plus `code`, with extension members flattened beside them, in a fixed order. `type` is the error's own URI, `about:blank` without one; `code` is the error's own, or the status text in snake_case. Instance defaults to the request's escaped path.
  - A writer over `http.ResponseWriter` and `*http.Request`, for routers and for plain net/http middleware alike, writing `application/problem+json`.
  - Extractors: functions of the request's context that add extension members to every problem, plugged in through an fx group with its `ProvideExtractor` helper.
- `http/httprouter`: every router renders errors through httpproblem instead of Echo's handler, with a bridge in its own `problem.go`. Echo's `ProblemError` and `ProblemErrorer` render with their members as today, and an `HTTPError`'s message stays its detail, while the error it wraps contributes the rest. Every problem gains `code` and `instance`. The Provider takes the extractor group. The span's status keeps following the status the client receives, resolved by the same code that renders it.
- Left out of the port: the earlier library's service-name URN composition (each error owns its full `type`), `Debug` mode (an error chain never reaches a client), the request-id and Cloudflare-ray middleware (telemetry replaced request ids), the `dd` Datadog extractor (out of scope), logging 5xx in the writer (httprouter's span reporting owns that), and decoding problems on the client side in httprestclient (parked).

## Capabilities

### New Capabilities

- `httpproblem`: errors rendered as RFC 9457 problem details with `code`; only text an error opts in to reaching the client; the error's own `type`, `about:blank` by default; `code` from the error or its status; instance from the error or the request's escaped path; extension members from the error and from extractors, never shadowing the defined members; extractors plugged in once for the whole app.

### Modified Capabilities

- `httprouter`: errors render through httpproblem, so problems carry `code`, `instance` and the error's own members, with Echo's problem errors and HTTP errors rendering as before; the Provider takes the app's extractors.

## Impact

- **`http/httpproblem` (new module):** all of its exported API is new. Exposure shape: plain functions, interfaces and a stateless writer, plus an fx group (`httpproblem:extractor`) with its `ProvideExtractor` helper, as httpnegotiation's codecs are exposed. No `Module`, no `Config`, no runner.
- **`http/httprouter`:** exported API grows: `ProviderParams` gains an `Extractors` field. Internals: the error handler becomes httpproblem's, through a bridge in `problem.go`, and the span reporting resolves its status through the same bridge. Response bodies gain `code` and `instance`. Requires `http/httpproblem`.
- **New dependencies:** none. httpproblem uses the standard library and fx.
- **Docs and repo files:** `docs/http.md` (problem rendering), `README.md` (a Modules row), `go.work` (`use ./http/httpproblem`).
- **Release:** two tiers. httpproblem publishes first; httprouter then requires its published version.
