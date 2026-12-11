# Design

## Context

httpproblem builds a problem from an error by walking its chain for one opt-in interface per member (`StatusCoder`,
`Titler`, `Detailer`, `Typer`, `Coder`, `Instancer`, `Extender`), each embedding `error`, the outermost match winning.
`Writer.WriteError` clears `Content-Encoding`, `Content-Length` and `Content-Disposition`, sets `Content-Type`, writes
the status and the body. httprouter's error handler renders every error through it, after adapting Echo's
`*HTTPError` and `*ProblemError` in `renderable`, which unwraps an `*HTTPError` to the error it wraps but replaces a
chain holding an `*echo.ProblemError` or a `ProblemErrorer` with an adapter of that problem. httpratelimit's
middleware sets `Retry-After` on the response before returning `*LimitedError`. See proposal.md for why.

## Goals / Non-Goals

**Goals:**

- An error carries response headers the same way it carries members: an opt-in interface, outermost wins.
- httpratelimit's `Retry-After` travels with its error.

**Non-Goals:**

- Header extractors applied to every problem, mirroring the member extractors: middleware already sets app-wide
  headers, and nothing needs one.
- Merging headers across the chain.
- Changing how Echo's own errors carry headers (they carry none). A `Headerer` in a chain httprouter renders from an
  `*echo.ProblemError` or `ProblemErrorer` loses its headers, since that chain is replaced by Echo's problem; plain
  chains and ones wrapped in `*echo.HTTPError` keep them.

## Decisions

### 1. `Headerer`, embedding `error`

```go
type Headerer interface {
	error
	Header() http.Header
}
```

It sits in `interfaces.go` beside the others and embeds `error` as they do: members are found with `errors.AsType`,
whose type parameter must be an error type. The name follows the member interfaces' `-er` form, and `Header()` is the
name net/http and Laravel's HTTP exceptions use for the same thing.

### 2. Outermost wins, each name replaced

`WriteError` takes the headers of the outermost `Headerer` in the chain, as every member is taken, and for each name
stores a clone of its values under `http.CanonicalHeaderKey(name)`, replacing what a handler set earlier, before
`WriteHeader`; storing under the canonical key keeps a literal `http.Header{"retry-after": ...}` from landing beside a
`Retry-After` instead of replacing it, and the clone keeps the response from sharing the error's slices. A name with no
values removes the header. Merging the chain
was the alternative; it makes precedence per name and has no caller, while one rule for every member is what the
README already teaches. The headers are read during writing, not stored on `Details`, which stays the body's shape.

### 3. The writer's headers stay the writer's

`Content-Type`, `Content-Encoding`, `Content-Length` and `Content-Disposition` describe the problem body the writer
writes, so an error naming one has that name ignored, as an extension member named after a defined member is dropped.
Names are compared canonically (`http.CanonicalHeaderKey`), so `content-type` is ignored too.

### 4. httpratelimit adopts it

`LimitedError.Header()` returns `Retry-After` from its `RetryAfter`, in whole seconds rounded up, the rounding the
middleware applies today, which moves onto the error. The middleware keeps setting `X-RateLimit-Limit` and
`X-RateLimit-Remaining` itself, on allowed and refused responses alike, and stops setting `Retry-After`. httpratelimit
implements the method without importing httpproblem; its go.mod requirement on httpproblem, today for tests, rises to
v0.4.0, so the module graph of any app using httpratelimit selects a writer that honours `Header()`. A test asserting
`var _ httpproblem.Headerer = (*httpratelimit.LimitedError)(nil)` holds that requirement against `go mod tidy` and
catches the method's signature drifting. `LimitedError`'s and `Middleware`'s godocs say the header comes from the
error.

## Risks / Trade-offs

- [An app rendering errors with something other than httpproblem's writer loses `Retry-After` on refusals] →
  httpratelimit targets httprouter, which renders through httpproblem; the README says the header comes from the
  error, for anyone rendering errors their own way.
- [An error can set any other header, `Set-Cookie` included] → It's the developer's own error type; the same trust
  as setting a header on the writer directly.
- [An error from a library whose `Header()` means the upstream response's headers, wrapped and returned, would replay
  them onto the response] → None of resty, Echo or this repo's modules has such an error type; the README warns that
  `Header()` on an error is taken as the problem's response headers, so a wrapper translating upstream errors should
  not pass one through unexamined.

## Migration Plan

Two tiers, one PR each:

1. `http/httpproblem` 0.4.0: `Headerer`, `WriteError`, tests, README.
2. `http/httpratelimit` 0.2.0, once httpproblem 0.4.0 is published: `LimitedError.Header`, the middleware change, the
   raised requirement, tests, README.

The change archives on tier 2's branch.

## Rationale to roll up

At archive, add a sentence on `Headerer` to `docs/http.md` where it describes the headers the problem writer touches,
and say in `docs/rate-limiting.md` that a refusal's `Retry-After` comes from the error.
