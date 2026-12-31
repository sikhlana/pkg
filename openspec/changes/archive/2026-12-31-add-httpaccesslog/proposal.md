# Proposal

## Why

Nothing in the library writes a line per request, so an app whose platform keeps no access log, or whose traces are off
or sampled, can't say what it served. An access log needs the route, the path values and an RPC's real outcome, which
only the router and the gRPC server know, and it must not leak the tokens that travel in URLs.

## What Changes

- New module `http/httpaccesslog`: middleware for a named httpserver server that logs one line for each request the
  server handles. An app adds it to the servers it wants logged; no other server logs anything.
- `min_status`, operator config, keeps only the requests whose status is at least that, such as 500. Unset logs them all.
- `level`, operator config, is the level the lines are logged at, Info when unset. With `debug`, an environment whose app
  logs at Info shows none, until a run is started with `--debug`.
- A line carries the server, method, matched route, path params, query, status, duration, response size, client IP and
  user agent, and for an RPC its procedure and code. It never carries the raw path, other headers, bodies or an error's
  text.
- Path params and query values are logged as `***` unless the developer lists their names as safe to show: for a whole
  server in its settings, or for a handler's own routes where it registers them.
- An RPC's status is its code's HTTP equivalent, so `min_status` and a search on status treat a failed gRPC call, an
  HTTP 200 on the wire, as the failure it is. The few calls connect refuses before the server's interceptors run are
  logged as the response they got.
- httprouter and grpcserver report the route and the RPC through a small record on the request's context that httpserver
  owns. They fill it only when something put it there, and an app wires nothing for it.
- urlmask gains a masker with a list of names whose values are shown. It also stops showing part of a path parameter's
  value that holds an escaped `/`, when the path has a character that should have been escaped.
- `pkg docs httpaccesslog` says where the middleware goes in a scaffold. The scaffold itself doesn't list the module.

## Capabilities

### New Capabilities

- `httpaccesslog`: a line per request on the servers an app chooses, filtered by status, with values masked unless named.

### Modified Capabilities

- `urlmask`: a consumer can name the query and path parameters whose values are safe to show, and a path parameter's value
  is masked whole however the path is escaped.
- `httpserver`: layers inside a server can report a request's route and RPC to middleware outside them.
- `httprouter`: the matched route and its path values are reported.
- `grpcserver`: a call's procedure, code and the code's HTTP equivalent are reported.

## Impact

- `http/httpaccesslog`: new module at 0.1.0, a layer over httpserver. Exposure: a `Provider` that builds the middleware
  from a `Spec`, and a `ProvideMiddleware` that adds it to a named server. It has a `Module` and a `Config`, and no
  runner. Adds a root README row and a `go.work` registration.
- `url/urlmask`: exported API grows (`Masker`). Minor bump to 0.3.0.
- `http/httpserver`: exported API grows (the `requestinfo` package). Minor bump to 0.12.0.
- `http/httprouter`: internals only; its requirement on httpserver rises to 0.12.0. Minor bump to 0.18.0.
- `grpc/grpcserver`: internals only; its requirement on httpserver rises to 0.12.0. Minor bump to 0.4.0.
- `cmd/pkg`: internals only, its generated module index and a placement note. Patch bump to 0.1.5.
- `openspec/config.yaml`: one line of the constitution, on what a `Provider` is for, reworded so a module that builds
  middleware from a `Spec` plainly may have one.
- Dependencies: `github.com/felixge/httpsnoop` becomes a direct requirement of httpaccesslog; it's already in every
  httpserver app through otelhttp. `github.com/labstack/echo/v5`, httprouter's router, is one of the subpackage
  `httpaccesslog/route` alone, so an app that doesn't import it doesn't build Echo.
