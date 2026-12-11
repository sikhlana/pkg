# Proposal

## Why

An error can choose every member of the problem it renders as, but not a response header. Code holding the
`ResponseWriter` sets headers before returning the error, as httpratelimit's middleware does for `Retry-After`; code
deeper down, in a service or a client wrapper, has no writer, so its error can't say when to retry or how to
authenticate. Laravel's HTTP exceptions carry their headers for the same reason.

## What Changes

- `httpproblem` gains `Headerer`, an error carrying `Header() http.Header`, opt-in like its other member interfaces.
  Writing a problem sets the headers of the outermost `Headerer` in the error's chain on the response before its status,
  each name, compared regardless of case, replacing any value already set; the headers the writer owns (`Content-Type`,
  and the `Content-Encoding`, `Content-Length` and `Content-Disposition` it clears) can't be set this way.
- `httprouter` takes the headers from the chain the handler returned, before adapting Echo's errors, so a `Headerer`
  wrapping or wrapped by an `*echo.HTTPError`, or wrapping an `*echo.ProblemError` or `ProblemErrorer`, keeps its
  headers; today the adapter replaces such a chain and they'd be lost.
- `httpratelimit`'s `LimitedError` carries its `Retry-After` through `Header()`, and the middleware no longer sets it
  by hand, so a `*LimitedError` returned from anywhere a router renders answers 429 with `Retry-After`. The
  `X-RateLimit-*` headers stay in the middleware, since allowed responses carry them too.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `httpproblem`: an error can carry response headers its problem is written with.
- `httpratelimit`: a refusal's `Retry-After` comes from the error, wherever it's rendered.
- `httprouter`: a rendered error's headers come from the error's own chain, Echo's errors included.

## Impact

- `http/httpproblem`: exported API grows (`Headerer`); `Writer.WriteError` sets its headers. Minor bump to 0.4.0.
  README updated.
- `http/httpratelimit`: exported API grows (`LimitedError.Header`); the middleware stops setting `Retry-After`. Its
  requirement on httpproblem rises to v0.4.0, so an app using it renders with a writer that honours `Header()`. Minor
  bump to 0.2.0, released after httpproblem. README updated.
- `http/httprouter`: its error handler attaches the original chain's headers to the error it renders. Its requirement
  on httpproblem rises to v0.4.0. Minor bump to 0.12.0, released with httpratelimit after httpproblem. README updated.
