# Tasks

Two tiers, one pull request each (design Migration Plan): `http/httpproblem`; then `http/httpratelimit` and
`http/httprouter` once httpproblem 0.4.0 is published.

## 1. http/httpproblem: Headerer

- [x] 1.1 `interfaces.go`, `writer.go`: add `Headerer` embedding `error` (design Decision 1), and have
  `Writer.WriteError` set the outermost `Headerer`'s headers on the response before `WriteHeader`, each name replacing
  earlier values, then clear and set its own `Content-Type`, `Content-Encoding`, `Content-Length` and
  `Content-Disposition`, so an error naming one, in any case, is overwritten (Decisions 2 and 3). Test "An error can carry response headers" through `Writer.WriteError` from a plain
  net/http handler, including each scenario, a lowercase `content-type` ignored, a lowercase `retry-after` replacing
  an earlier `Retry-After`, a name with no values removing the header, the response not sharing the error's slices,
  and an error carrying none leaving headers as they were. Done when the tests run and pass.
- [x] 1.2 `http/httpproblem/README.md`: the `Headerer` and `Headerer.Header` rows, `Writer.WriteError`'s row naming
  the headers, and a usage paragraph with a `Retry-After` example and a warning that an error's `Header()` is taken as
  the response's headers. Done when the rows are there and the tables have
  even columns.
- [x] 1.3 Bump `http/httpproblem/VERSION` from 0.3.0 to 0.4.0 (minor: a new export).
- [x] 1.4 Verification on `http/httpproblem`: `make fix`, `make lint`, `make test` (race), `make vulncheck`. Done when
  all four pass.
- [x] 1.5 `make sweep` across every module. If it fails, fix and repeat 1.4 and 1.5 until it passes.
- [x] 1.6 Review round 1 fixes on tier 1: the README's `Retry-After` example rounds up, `WriteError`'s and
  `Headerer`'s godocs link the symbols they mention, and the httpproblem spec delta covers a name with no values
  removing the header; then repeat 1.4 and 1.5.
- [x] 1.7 Review round 2 fixes on tier 1: `TestWriterErrorHeaders` asserts on the headers sent at `WriteHeader`; the
  godoc, README and a new requirement say each name replaces repeating headers such as `Set-Cookie` and `Vary` too,
  with a test; Decision
  3, task 1.1 and the README's `Writer.WriteError` row describe the ordering; then repeat 1.4 and 1.5.

## 2. http/httpratelimit: Retry-After from the error (waits for httpproblem 0.4.0 to be published)

- [ ] 2.1 Raise `http/httpratelimit/go.mod`'s httpproblem requirement to v0.4.0; add `LimitedError.Header()` returning
  `Retry-After` in whole seconds rounded up, and stop the middleware setting it (Decision 4). Rewrite `LimitedError`'s
  and `Middleware`'s godocs to say the header comes from the error. Add `var _ httpproblem.Headerer =
  (*httpratelimit.LimitedError)(nil)` to a test file. Test "A refusal carries its Retry-After wherever it's rendered" (a
  handler returning a `*LimitedError` through a real Echo router with httpproblem rendering), keep the existing
  middleware refusal tests passing unchanged on the wire, and assert the middleware itself no longer sets `Retry-After`
  before returning. Done when they run and pass.
- [ ] 2.2 `http/httpratelimit/README.md`: the `LimitedError.Header` row, the `LimitedError` and `Limiter.Middleware`
  rows saying `Retry-After` comes from the error, and a note that rendering errors without httpproblem's writer drops
  it. Done when the rows are there and the tables have even columns.
- [ ] 2.3 Bump `http/httpratelimit/VERSION` from 0.1.0 to 0.2.0 (minor: a new exported method and a raised
  requirement).
- [ ] 2.4 Verification on `http/httpratelimit`: `make fix`, `make lint`, `make test` (race), `make vulncheck`. Done
  when all four pass.
- [ ] 2.5 `make sweep` across every module. If it fails, fix and repeat 2.4 and 2.5 until it passes.

## 3. http/httprouter: headers from the original chain (waits for httpproblem 0.4.0 to be published)

- [ ] 3.1 Raise `http/httprouter/go.mod`'s httpproblem requirement to v0.4.0; in `problem.go`, have `errorHandler`
  take the outermost `httpproblem.Headerer` from the error the handler returned and, when there is one, write an
  unexported adapter around `renderable`'s result whose `Header()` returns its headers and whose `Unwrap()` returns
  the rendered error (Decision 5). Test "A rendered error's headers come from the error's own chain" through a real
  router, each scenario: a plain error carrying `Retry-After`, a `Headerer` wrapping `echo.ErrUnauthorized`, a
  `Headerer` around an `*echo.ProblemError`, a `Headerer` around a `ProblemErrorer` (one returning a problem, one
  returning nil), and an `*echo.HTTPError` wrapping a `Headerer`; keep the existing
  problem-rendering tests passing unchanged. Done when they run and pass.
- [ ] 3.2 `http/httprouter/README.md`: a sentence in the error-rendering paragraph saying an error's headers
  (httpproblem's `Headerer`) are written from the chain the handler returned, Echo's errors included.
- [ ] 3.3 Bump `http/httprouter/VERSION` from 0.11.0 to 0.12.0 (minor: new behaviour and a raised requirement).
- [ ] 3.4 Verification on `http/httprouter`: `make fix`, `make lint`, `make test` (race), `make vulncheck`. Done when
  all four pass.
- [ ] 3.5 `make sweep` across every module. If it fails, fix and repeat 3.4 and 3.5 until it passes.

## Workflow follow-up

- Archive the change on tier 2's branch, recording deviations and review fixes in design.md, adding the `Headerer`
  sentence to `docs/http.md` and the `Retry-After` source to `docs/rate-limiting.md`.
