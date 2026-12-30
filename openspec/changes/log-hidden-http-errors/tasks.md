# Tasks

One pull request. "Verify" on a module means `make fix`, `make lint`, `make test` (race) and `make vulncheck` on it, all
passing.

## 1. http/httprouter: log the errors that render as a 5xx

- [ ] 1.1 In `report_test.go`, write failing tests for "Errors that render as a 5xx are logged" and "A panic's record
  names the request", one per scenario, through a real router with the recorder logger and no span in the context.
  Assert the record's level, message and every attribute, `route` missing for the not-found handler, and that a panic
  logs exactly one Error record. Done when each runs and those expecting something new fail for want of it
- [ ] 1.2 In the same file, write failing tests for "Errors after the response was sent are logged", and for the
  scenarios of "Errors a disconnect causes aren't logged" that need no connection: a cancelled context with a returned
  `context.Canceled`, `disk full` under a cancelled context with nothing written, a deadline set ahead of the router,
  and, with a recording span, that a skipped error is still recorded. Done when they run
- [ ] 1.3 In `server_test.go`, write the scenarios that depend on net/http over a real server on 127.0.0.1:0, built as
  `TestProvideServerServesWithTheServersSettings` builds its own: a client that disconnects part-way through a flushed
  stream logs nothing, and an HTTP/1.1 stream cut by a short `WriteTimeout`, its client still reading, logs one record
  with `status=200`. Before reading the records, end the serve context and wait for `Serve` to return, as that test
  does: the record is written after the handler returns, and a clean drain waits for it. Done when they run, and the
  second fails for want of a record
- [ ] 1.4 `report.go`, and `responseStatus` in `problem.go`: log `http request failed`, and add the method and route to
  the panic's record, as design.md Decisions 1 to 5 describe, resolving the rendered status once for the log and the
  span. Rewrite both godocs to say what they do now. Done when the tests above pass, and the existing span and panic
  tests pass unchanged
- [ ] 1.5 `http/httprouter/README.md`. Done when no sentence says only panics are logged, and it has:
  - a rewritten Logging section: both records and their attributes, deliberate 5xx answers being logged, what a
    disconnect leaves out, that a stream should return its failed write's error rather than its context's, so a cut by
    the write timeout is logged, and that the error's text is logged, so one wrapping an upstream URL should mask it;
  - the request-handling list's step on errors saying they're logged too;
  - an "Upgrading to 0.17.0" paragraph beside the others, naming the new Error records for apps that alert on them
- [ ] 1.6 Bump `http/httprouter/VERSION` from 0.16.1 to 0.17.0 (minor: new Error records behind an unchanged API)
- [ ] 1.7 Verify `http/httprouter`

## 2. http/httpproblem: say where the message goes

- [ ] 2.1 `http/httpproblem/README.md`: replace "its message stays in your logs and spans" with what is true: the
  message never reaches the client, httprouter logs it and records it on the span, and a caller using the writer outside
  httprouter logs it itself. Done when the sentence holds for both callers
- [ ] 2.2 Bump `http/httpproblem/VERSION` from 0.4.0 to 0.4.1 (patch: README only)
- [ ] 2.3 Verify `http/httpproblem`

## 3. Sweep

- [ ] 3.1 Run `make sweep` across every module in go.work. If it fails, fix, and repeat 1.7, 2.3 and the sweep until it
  passes

## Workflow follow-up

- Archive the change on its branch, recording deviations and review fixes in design.md and rolling the rationale into
  `docs/http.md` as the Migration Plan lists.
