# Design

## Context

httpproblem builds a problem from an error by walking its chain for one opt-in interface per member (`StatusCoder`,
`Titler`, `Detailer`, `Typer`, `Coder`, `Instancer`, `Extender`), each embedding `error`, the outermost match winning.
`Writer.WriteError` clears `Content-Encoding`, `Content-Length` and `Content-Disposition`, sets `Content-Type`, writes
the status and the body. httprouter's error handler renders every error through it, after adapting Echo's
`*HTTPError` and `*ProblemError` in `renderable`, which unwraps an `*HTTPError` to the error it wraps but replaces a
chain holding an `*echo.ProblemError` or a `ProblemErrorer` with an adapter of that problem. httpratelimit's
middleware sets `Retry-After` on the response before returning `*LimitedError`. Because `renderable` replaces a chain
holding an `*echo.ProblemError` or `ProblemErrorer`, and unwraps an `*echo.HTTPError` to what it wraps rather than to
what wraps it, a header-carrying error around an Echo error would lose its headers there. See proposal.md for why.

## Goals / Non-Goals

**Goals:**

- An error carries response headers the same way it carries members: an opt-in interface, outermost wins.
- httpratelimit's `Retry-After` travels with its error.
- httprouter keeps an error's headers whatever Echo error its chain holds.

**Non-Goals:**

- Header extractors applied to every problem, mirroring the member extractors: middleware already sets app-wide
  headers, and nothing needs one.
- Merging headers across the chain.
- Changing how Echo's own errors carry headers (they carry none).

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
It's ignored by order: `WriteError` applies the error's headers first, under their canonical keys, then clears
`Content-Encoding`, `Content-Length` and `Content-Disposition` and sets `Content-Type`, so an error's value for any of
them, `content-type` included, is overwritten without a list of names to skip.

### 4. httpratelimit adopts it

`LimitedError.Header()` returns `Retry-After` from its `RetryAfter`, in whole seconds rounded up, the rounding the
middleware applies today, which moves onto the error. The middleware keeps setting `X-RateLimit-Limit` and
`X-RateLimit-Remaining` itself, on allowed and refused responses alike, and stops setting `Retry-After`. httpratelimit
implements the method without importing httpproblem; its go.mod requirement on httpproblem, today for tests, rises to
v0.4.0, so the module graph of any app using httpratelimit selects a writer that honours `Header()`. A test asserting
`var _ httpproblem.Headerer = (*httpratelimit.LimitedError)(nil)` holds that requirement against `go mod tidy` and
catches the method's signature drifting. `LimitedError`'s and `Middleware`'s godocs say the header comes from the
error.

### 5. httprouter attaches the original chain's headers

httprouter's error handler looks for the outermost `httpproblem.Headerer` in the error the handler returned, before
`renderable` adapts it, and, when there is one, writes an unexported adapter around what `renderable` returns: its
`Header()` returns that `Headerer`'s headers and its `Unwrap()` returns the rendered error, so every other member comes
from the rendered error as today and the headers follow the original chain's outermost-wins rule for plain chains,
`*echo.HTTPError` chains and problem-error chains alike. An error with no `Headerer` renders exactly as before.
`responseStatus` is untouched, since headers don't change the status. Teaching `renderable`'s adapters to carry
headers was the alternative; it spreads one rule over four adapter types and still misses a `Headerer` outside the
replaced chain. httprouter's requirement on httpproblem rises to v0.4.0, for `Headerer`.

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
2. Once httpproblem 0.4.0 is published: `http/httpratelimit` 0.2.0 (`LimitedError.Header`, the middleware change,
   the raised requirement, tests, README) and `http/httprouter` 0.12.0 (the error handler's header adapter, the raised
   requirement, tests, README).

The change archives on tier 2's branch.

## Rationale to roll up

At archive, add a sentence on `Headerer` to `docs/http.md` where it describes the headers the problem writer touches,
and say in `docs/rate-limiting.md` that a refusal's `Retry-After` comes from the error.

## Review fixes

Round 1 of the implementation review, on tier 1:

1. A `Headerer` around an Echo error lost its headers under httprouter, since `renderable` replaces or unwraps past
   it (an `AuthError` carrying `WWW-Authenticate` around `echo.ErrUnauthorized` rendered a 401 without it). Fixed in
   httprouter on tier 2: Decision 5, the httprouter spec delta, section 3 of tasks.md, and the proposal's What
   Changes, Capabilities and Impact; the Non-Goal accepting the loss is gone.
2. The README's `Retry-After` example truncated, so 500ms rendered as 0; it rounds up with `math.Ceil`, as Decision 4
   does.
3. `WriteError`'s and `Headerer`'s godocs link the symbols they mention (`[From]`, `[Extractor]`, `[Headerer]`,
   `[ContentType]`, `[Writer]`, `[Writer.WriteError]`, `[http.CanonicalHeaderKey]`).
4. The httpproblem delta adds the requirement "An error can remove a response header", with the scenario "A name with
   no values removes the header", which the existing subtest of the same name covers.
5. Decision 3 is met by order, not by a skip list: `WriteError` applies the error's headers first, then clears
   `Content-Encoding`, `Content-Length` and `Content-Disposition` and sets `Content-Type`, so an error naming one of
   them, in any case, is overwritten. Accepted by the review.

Round 2 of the implementation review, on tier 1:

6. `TestWriterErrorHeaders` read the recorder's live header map, so it would pass with the headers set after
   `WriteHeader`, which a real server doesn't send. It now asserts on the headers snapshotted at `WriteHeader`
   (`rec.Result().Header`); moving the headers after `WriteHeader` failed six subtests before it was restored. The
   sharing subtest still mutates the live map, which is the one a handler keeps.
7. Replacing each name outright replaces repeating headers too, so an error carrying `Set-Cookie` or `Vary` wipes what
   CSRF or CORS middleware set. Replacing stays (Decision 2); the `Headerer` godoc, the README's `Headerer.Header` row
   and usage paragraph say so, and that an error should carry only headers it means to own. The rule is its own
   requirement, "Repeating headers are replaced too", since adding it to "An error can carry response headers" took
   that past the strict length limit, with the scenario "An error carrying Set-Cookie" and a subtest of that name.
8. The httprouter requirement promised `ProblemErrorer` chains keep their headers with no scenario: added "Headers
   around Echo's problem-error interface" and "Headers around a problem-error interface returning no problem", and
   both cases to task 3.1.
9. Decision 3 and task 1.1 described a canonical-name skip; they now describe the ordering, and the README's
   `Writer.WriteError` row says the error's headers are applied first, then the writer clears and sets its own. The
   ordering note above the numbered list became item 5.

Implementing tier 2:

10. Finding 1's example was off: `echo.ErrUnauthorized` is Echo's unexported `*httpError`, not an `*echo.HTTPError`,
    so `renderable` passes it through and a `Headerer` around it kept its headers already. The `*echo.HTTPError`
    branch loses them only for an error built with `echo.NewHTTPError`. The httprouter delta gained the scenario
    "Headers around an Echo HTTP error with a message" and the test the matching case; the `echo.ErrUnauthorized` case
    stays. Without the adapter, the `*echo.HTTPError`, `*echo.ProblemError` and both `ProblemErrorer` cases fail.

Round 1 of the implementation review, on tier 2:

11. httprouter's README claimed every Echo case keeps its headers from 0.12.0, including ones that already did (a
    `Headerer` inside an `*echo.HTTPError`, or around `echo.ErrUnauthorized`). It now names only a `Headerer` around
    an `*echo.HTTPError` built with a message, an `*echo.ProblemError` or a `ProblemErrorer`.
12. `headeredError` takes pointer receivers and is wrapped as `&headeredError{...}`, as the constitution asks of error
    types.
13. A `LimitedError` built with a zero `RetryAfter` sent `Retry-After: 0`, telling clients to retry at once.
    `Header()` floors at 1 second; its godoc, the README row and the requirement "A refusal carries its Retry-After
    wherever it's rendered" say so, and `TestLimitedErrorCarriesRetryAfter` covers a zero and a negative
    `RetryAfter`.
14. `TestErrorWithoutHeadersRendersAsBefore` couldn't fail. It now renders an `*echo.HTTPError` with a message
    wrapping a shaped error and compares the status, the headers as sent and the whole problem body to a fixed
    expectation.
15. `headerRetryAfter` moved beside `LimitedError.Header` in `errors.go`; the middleware's const block names only the
    X-RateLimit headers again.
16. `TestLimitedErrorCarriesRetryAfter` and the `httpproblem.Headerer` check moved to a new `errors_test.go`.

## Outcome

Shipped in two pull requests: #135 (http/httpproblem 0.4.0, `Headerer`) and the tier 2 pull request
(http/httpratelimit 0.2.0, http/httprouter 0.12.0) carrying this archive. httprouter joined the change in tier 1's
review, by Saif's choice, to keep a `Headerer`'s headers around Echo errors. The rationale is rolled into
`docs/http.md` (the `Headerer` paragraph) and `docs/rate-limiting.md` ("Retry-After travels with the refusal").
