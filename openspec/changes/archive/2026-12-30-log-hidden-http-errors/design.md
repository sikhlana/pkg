# Design

## Context

See proposal.md for why. What shapes the approach:

- `report` (`http/httprouter/report.go`) is the router's first middleware after routing. It sees every error the chain
  returns, a recovered panic included, knows the matched route, and holds the router's named logger. Today it logs only
  a `*middleware.PanicStackError`, and records any error on the span only when `span.IsRecording()`.
- telemetry/trace provides a no-op tracer provider when no endpoint is configured, so no span records then. A
  sampled-out span doesn't record either.
- `responseStatus` (`problem.go`) already works out the status the client gets: the one sent when the response is
  committed, otherwise the one `errorHandler` will render.
- `report` takes the request before Echo's `ContextTimeout` replaces it, so that request's context isn't ended by the
  router's own timeout.
- net/http cancels a request's context with `context.Canceled` when the client disconnects, and also when reading the
  body or writing the response fails on HTTP/1.1, a read past the server's `ReadTimeout` or a write past its
  `WriteTimeout` included. On HTTP/2 a write timeout resets the stream and cancels the context too.
- grpcserver's `logErrors` is the sibling: one Error record, `grpc call failed`, per failure the client can't see. Its
  panic record names the procedure.

## Goals / Non-Goals

**Goals:**

- No server error is lost because a request wasn't traced.
- One Error record per failed request, never two.
- A stray record is better than a lost one, wherever net/http can't say what happened.

**Non-Goals:**

- A record per request. That's an access log, a separate change.
- Changing what the span records. A client's disconnect still marks its span as a 500.
- Logging a 5xx a handler writes itself without returning an error: there's no error to report.
- Errors from httpserver middleware ahead of the router, which writes its own responses.

## Decisions

### 1. `report` logs, not the error handler

The record is written in `report`, beside the panic record, after `next` returns. `errorHandler` sees neither the
panic's stack nor an error returned after the response was committed (it returns early), and any middleware can call it,
so logging there would miss some failures and repeat others.

### 2. The rule is the status the error renders with

An error is logged when `httpproblem.From(req, renderable(err)).Status` is 500 or more, whether or not the response is
already committed. The record's `status` is what the client received, from `responseStatus`. The two differ only once
the response is committed: a handler that sent a 200 and then failed is logged with `status=200`.

Alternatives considered:

- **Log on the status sent.** Rejected: a failure after a 200 went out is the one the client can least detect, and it
  would be missed.
- **Log every error returned after a commit.** Rejected: Echo's own `RequestLogger` with `HandleError` renders a 404 and
  then returns the same error, so every 404 behind it would be logged as a failure.
- **Leave out errors a handler built on purpose, as grpcserver does.** Rejected: an `*echo.HTTPError` hides the error it
  wraps, so a deliberate 503 can still carry a cause nobody sees. A 5xx already marks the span as an error, and the log
  now agrees with it.

### 3. Only the errors a disconnect causes are skipped

With `req` taken before `next`, an error is skipped when all three hold:

1. `req.Context().Err()` is `context.Canceled`. A deadline an outer middleware set isn't a disconnect.
2. The error doesn't match `os.ErrDeadlineExceeded`. One that does is the server's own `ReadTimeout` or `WriteTimeout`
   cutting an HTTP/1.1 connection whose client may still be there.
3. The error matches `context.Canceled`, or the response is already committed. The second covers a stream's failed
   write, whose error is a broken pipe or a closed stream rather than a context error.

Everything else is logged, so a handler that fails for a reason of its own just after its client gave up leaves a
record. That matters most when a dependency is slow, which is when clients give up.

Alternatives considered:

- **Skip every error once the context is cancelled.** Rejected: it loses real failures, and a response the server's own
  timeout cut.
- **Skip only context errors, as grpcserver does.** Rejected: every stream whose client leaves would log a broken pipe.

### 4. The records

An error's record is `http request failed`, at Error, with `method`, `route` (left out when no route matched), `status`
and `error`. The router's logger adds `server`, and the request's context lets `telemetry.LogMiddleware` add the trace's
ids. The keys match the ones grpcserver uses where the two overlap (`error`). The route is the template, never the
path, which can hold a token.

The panic's record keeps its message, `error` and `stack`, and gains `method` and `route`, as grpcserver's names the
procedure. Neither Decision 2 nor Decision 3 applies to a panic: it's always logged, once. A panic skips only the new
record; it's still recorded on the span as today.

### 5. Cost

Nothing is added to a request that succeeds. A failed one resolves its rendered status once and writes a record:
`responseStatus` is reworked so the log and the span share that result.

## Risks / Trade-offs

- [An outage logs a line per failed request, deliberate 5xx answers included] → That's more than grpcserver logs, which
  leaves out errors a handler built. While a JWKS can't be fetched, for example, httpauth warns once per run of
  failures, and each request it answers 503 now adds an Error record. Each line names the route, a sampler belongs in
  the app's log middleware, and the README says deliberate 5xx answers are logged.
- [An error's text can hold a secret, such as a `*url.Error` with a token in its query] → It already reaches spans and
  grpcserver's records. The README says the text is logged, so an error wrapping an upstream URL should mask it.
- [A real failure returned after the response started and the client left is skipped] → Nothing tells it from a failed
  write. The span still records it.
- [On HTTP/2, a stream cut by the write timeout is skipped: the write fails with an unexported "stream closed" error,
  as it does when the client leaves] → The same span, and a streaming handler extends its own deadline.
- [On HTTP/1.1, a stream cut by the write timeout, or an upload cut by the read timeout, is skipped when its handler
  returns its context's error rather than the failed write's or read's] → The failed write or read cancelled the
  context, so nothing tells it from a disconnect. An upstream call made with the request's context can return the
  context's error in the read's place. The span still records it, and the README's Logging section says to return the
  write's or the read's error.
- [Requests the server cuts when `shutdown_timeout` passes are skipped] → Closing their connections cancels their
  contexts, as a disconnect does. httpserver's `ErrShutdownTimeout` reports the cut, once for all of them, and the
  README says so.
- [net/http notices a disconnect on HTTP/1.1 only once the request's body has been read, and a client that aborts an
  upload can surface as a plain read error] → Either can log a record for a client that has gone. That's a stray record,
  not a lost one.
- [A handler that hijacks its connection, as a WebSocket's does, and then returns an error is logged with `status=500`,
  whatever the client received] → Echo doesn't mark a hijacked response as committed and net/http stops watching the
  connection, so the router can't see the hijack or the disconnect that follows. The README says such a handler should
  return nil once it has hijacked.
- [Upgrading adds Error records where there were none] → A minor bump, with a note in the README's upgrade paragraphs.

## Migration Plan

One pull request, releasing `http/httprouter` 0.17.0 and `http/httpproblem` 0.4.1 together; neither needs the other's new
version. Nothing for an app to change. Reverting the pull request restores today's behaviour.

At archive, `docs/http.md`'s "Tracing is split between the two" gains why the error is logged as well as recorded on the
span, and the rules in Decisions 2 and 3.

## Review record

### Round 1

1. **A nil pointer returned as an error panicked out of the router** (Decision 4). A handler returning a `*checkError`
   that is nil returns an error that isn't, and the record's `err.Error()` ran on it in `report`, outside Recover, so an
   untraced client that used to get a 500 got a closed connection, and the log nothing above Debug. The text now goes
   through `fmt.Sprint`, which prints a nil pointer whose `Error` panics as `<nil>`. `slog.Any` survives it too, but the
   JSON handler writes an error that implements `json.Marshaler` as JSON rather than as its text. `recordError` keeps its
   own call: a traced request already behaved this way before this change.
2. **Nothing said what a hijacked connection logs** (Decision 2). A WebSocket handler that returns its failed read's error
   when the client leaves logs `status=500`. The router can't see a hijack, so no code changed: the README's Logging
   section says to return nil once the connection is hijacked, and Risks lists the limit.

### Round 2

Text only: the README's Logging section and Risks.

1. **The advice to return the failed write's error left out uploads** (Decision 3). A read past the server's read timeout
   cancels the context too, so a handler that then returns its context's error answers a 500 with nothing logged. Both
   now cover the read, and an upstream call that returns the context's error in its place.
2. **Nothing said what a shutdown that runs out of time logs** (Decision 3). Requests cut at `shutdown_timeout` look like
   disconnects, so none is logged. Both now say so, and that httpserver's `ErrShutdownTimeout` reports the cut.

Left as it is: resolving the rendered status in `report` calls the error's `StatusCode`, so a nil pointer whose
`StatusCode` panics on it, returned after the response was sent, now drops an untraced connection that used to survive.
The same error returned before anything was sent already dropped it before this change, in the error handler.

## Outcome

Built as designed, in one pull request: `http/httprouter` 0.17.0 and `http/httpproblem` 0.4.1. Two details differ from the
decisions above:

- The record's error text goes through `fmt.Sprint` rather than the error's own `Error` (review round 1).
- Naming the span and adding the route to the labeler moved, unchanged, into a function of their own, since `report` had
  grown past the linter's complexity limit.

The rationale is in `docs/http.md`, under a heading of its own after "Tracing is split between the two" rather than
inside it.

Open follow-ups:

- A nil pointer returned as an error still drops a traced request's connection, since the span's recording calls its
  `Error`. It did so before this change.
- A client's disconnect still marks its span as a 500 and counts as one in the server metrics (Non-Goals).
- The HTTP/2 limits in Risks come from reading net/http's source. No test covers them.
- A real failure isn't logged when the client has gone and a middleware had already rendered the error's own 500, since
  the response was sent.
