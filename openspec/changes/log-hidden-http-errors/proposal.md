# Proposal

## Why

When a handler returns an ordinary error, httprouter answers a 500 that hides its message, and the only place the
message survives is the request's span. With no OTLP endpoint set, or a trace sampled out, no span records, so the
error is lost: the client sees an empty 500 and the log says nothing. grpcserver already logs the failures its clients
can't see, and httpproblem's README promises the message "stays in your logs and spans".

## What Changes

- httprouter logs one Error record for each error the chain returns that renders as a 5xx, with the server's name, the
  method, the matched route, the status the client received and the error's text. It doesn't depend on telemetry.
- An error returned after the response was sent is logged too when it would have rendered as a 5xx, since the client got
  a cut or wrong answer that looks like a success.
- Nothing is logged for a 4xx, or for an error the client's own disconnect causes: a cancelled context, or a write that
  fails once the response has started. A failure with another cause is logged even when the client has gone, unless the
  response had already started.
- A recovered panic keeps its own record, with its stack, and gets no second one. That record gains the method and the
  matched route.
- The httprouter and httpproblem READMEs say what is logged, and where.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `httprouter`: errors that render as a 5xx are logged, whether or not the request is traced, and a panic's record names
  the method and route.

## Impact

- `http/httprouter`: internals only, no exported API change. Minor bump to 0.17.0 rather than a patch: an app that
  alerts on Error records can see new ones after upgrading. README updated.
- `http/httpproblem`: README only. Patch bump to 0.4.1.
- No new dependency, no config, and nothing for an app to wire.
