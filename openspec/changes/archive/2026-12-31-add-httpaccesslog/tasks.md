# Tasks

Two tiers, one pull request each (design.md, Migration Plan). "Verify" on a module means `make fix`, `make lint`,
`make test` (race) and `make vulncheck` on it, all passing. Tests are written first, and each runs and fails before the
code it covers.

## 1. Tier 1: url/urlmask, a list of names to show

- [x] 1.1 Add `Masker` and `New` as design.md Decision 5 describes, with the package's functions calling the zero
  `Masker`. Test every scenario of the urlmask delta, that the functions and `New()` give the same result for each
  existing test input, and that `Value` masks only when handled. Done when they pass and the existing tests pass
  unchanged
- [x] 1.2 Add a fuzz test beside `FuzzRaw`: with a list, every entry of the result is one whose decoded name is listed,
  or is masked as without a list. Done when it and `FuzzRaw` each run clean for a minute under `go test -fuzz`
- [x] 1.3 `url/urlmask/README.md`: the `Masker` rows, a usage paragraph on listing names, and that names compare after
  unescaping; and reword Configuration, which says the module is plain functions with one masking policy. Leave the
  overview paragraph as it is. Done when every new export has a row and nothing says the policy can't vary
- [x] 1.4 Bump `url/urlmask/VERSION` from 0.2.0 to 0.3.0 (minor: new exports)
- [x] 1.5 Verify `url/urlmask`
- [x] 1.6 Mask a path parameter's value whole in a path that isn't validly escaped, as the urlmask delta's requirement on
  it says, masking what `String` prints for a URL whose `RawPath` disagrees with its `Path`. Extend `FuzzRaw` to catch a
  value holding `%2F` in such a path. Done when the scenario and the fuzz test pass, everything else comes out as on main,
  and 1.5 has passed again

## 2. Tier 1: http/httpserver, the request record

- [x] 2.1 Add the package `http/httpserver/requestinfo` as design.md Decision 1 describes, standard library only. Test
  the httpserver delta's scenarios through a real server's chain, with a middleware that copies the request in between,
  the unreported case, a later report replacing an earlier one, and a report racing a read under `-race`. Done when they
  pass
- [x] 2.2 `http/httpserver/README.md`: a `httpserver/requestinfo` table beside clientip's, and a usage section showing a
  middleware reading the record and a handler reporting to it. Done when every export has a row
- [x] 2.3 Bump `http/httpserver/VERSION` from 0.11.1 to 0.12.0 (minor: new exports)
- [x] 2.4 Verify `http/httpserver`
- [x] 2.5 Run `make sweep`. If it fails, fix, and repeat 1.5, 2.4 and the sweep until it passes

## 3. Tier 2: http/httprouter reports the route (waits for httpserver 0.12.0 to be published)

- [x] 3.1 Raise the httpserver requirement to v0.12.0. In `report`, when the context carries an `Info`, report the
  matched route and a copy of its path values before calling next. Test every scenario of the httprouter delta,
  including two requests in turn on one router with the first record read last, which fails without the copy. Done when
  they pass and the existing tests pass unchanged
- [x] 3.2 `http/httprouter/README.md`: say in the request-handling list and the Logging section that the route is
  reported to `requestinfo`, with a link to httpaccesslog. Done when both are there
- [x] 3.3 Bump `http/httprouter/VERSION` from 0.17.0 to 0.18.0 (minor: a raised requirement)
- [x] 3.4 Verify `http/httprouter`

## 4. Tier 2: grpc/grpcserver reports the call (waits for httpserver 0.12.0 to be published)

- [x] 4.1 Raise the httpserver requirement to v0.12.0. In `builtin.go`, add the table of codes' HTTP equivalents beside
  `grpcNames`, and have `instrument` report the procedure on entry and the code and status on return, whether or not the
  span records. Test every scenario of the grpcserver delta against a real server: gRPC and Connect clients, a panic, a
  drained stream, an app interceptor's refusal, an unknown method, no telemetry, and each code compared with the HTTP
  status of a Connect unary call. Done when they pass and the existing telemetry tests pass unchanged
- [x] 4.2 `grpc/grpcserver/README.md`: say in the Logging section what is reported to `requestinfo`, with a link to
  httpaccesslog. Done when it's there
- [x] 4.3 Bump `grpc/grpcserver/VERSION` from 0.3.1 to 0.4.0 (minor: a raised requirement)
- [x] 4.4 Verify `grpc/grpcserver`

## 5. Tier 2: http/httpaccesslog (waits for urlmask 0.3.0 and httpserver 0.12.0 to be published)

- [x] 5.1 Create the module at 0.1.0: go.mod, Makefile, VERSION, a README from `go run ./cmd/pkg readme new`, and
  `make gowork`. Done when `make -C http/httpaccesslog lint` runs
- [x] 5.2 `config.go` and `spec.go`: `Config.MinStatus` (`min_status`, zero or 100 to 599), `Config.Level` (`level`, an
  `slog.Level`), `Settings.Show` with no empty name, and `Spec`. Test each bound, that the errors name `min_status` and
  `Settings.Show`, and, through configloader, `level` unset, as `debug` in a file and from the environment, and as a
  word that isn't a level. Done when they pass
- [x] 5.3 `middleware.go` and `provider.go`: `Middleware` at order -2000, `Provider`, `ProviderParams`, `NewProvider`
  and `WithName`, as design.md Decisions 3, 4, 7 and 8 describe, copying `Pattern` and `MultipartForm` back to the
  original request. Test every scenario of the httpaccesslog delta except the startup ones, through a real httpserver
  server, with handlers reporting through `requestinfo`. Cover each way a status goes out: `WriteHeader`, `Write`,
  `WriteString`, `ReadFrom` and `Flush` alone, a return with none of them, an informational status before a final one,
  `WriteHeader(500)` after a flush, and `WriteHeader(502)` after a `ReadFrom` whose source fails at once; and an abort
  after nothing, after a write, after a flush and after that failed `ReadFrom`. For "A line holds nothing else from the
  request", search the encoded record for each planted secret. Done when they pass under `-race`
- [x] 5.4 In `middleware.go`, use the `Info` already on the request's context, and add one only when there's none
  (design.md Decision 1). Test that a middleware outside it that added its own still reads the route and the RPC the
  handler reports, and that the line carries them too. Done when they pass
- [x] 5.5 `errors.go`: `ErrInvalidName` and `ErrInvalidBuild`, fxwiring's. `module.go`: `Module` and `ProvideMiddleware`
  as design.md Decision 2 describes, checking the name first. Test under fxtest with the real modules: two servers with
  one logged, a misspelled server, an invalid name reported once, the same server twice, a constructor returning the
  Config, one taking annotations and one returning an error, and an app with no logger. Done when they pass
- [x] 5.6 Add benchmarks for a request below `min_status`, a logged one and the bare handler, and write their numbers
  into design.md Decision 9. Done when the numbers are there with the command that produced them
- [x] 5.7 `http/httpaccesslog/README.md`: Configuration and Exported Members, and a Usage section covering:
  - a server in fx with its config section, and a table of the keys a line holds;
  - staging at Info, and the two production set-ups of design.md Decision 7, with what each still leaves out:
    `level: debug`, which shows nothing until `--debug`, and the failures that then have no line at all; and
    `min_status: 500` at Info, which keeps a line for each logged 5xx and each aborted request;
  - `Show`: per server, for path and query names alike, never `message` on a gRPC server, and `*` being a mounted path's
    remainder rather than everything;
  - an RPC's status against the wire's 200, and the calls connect refuses before the interceptors;
  - why there's no path, a handler that reports no route (`http.ServeMux`), hijacked connections (a 101, or a
    200 when the library writes the handshake itself), streams, and the client IP being possible personal data.

  Done when `make lint`'s README check passes and every export has a row
- [x] 5.8 Add the root README's Modules row, in order. Done when it's there and the table's columns are even
- [x] 5.9 Verify `http/httpaccesslog`
- [x] 5.10 Resolve the client IP before the rest of the chain runs, and accept only slog's four named levels. Test a
  handler that changes `X-Forwarded-For`, one still running after its timeout under `-race`, and a number, a boolean and
  `info+2` as the level. Say in the README what a Connect 304 logs, and measure Decision 9's numbers again. Done when
  they pass and 5.9 has passed again

## 6. Tier 2: cmd/pkg

- [x] 6.1 Add httpaccesslog's placement for `pkg docs`: Module in InfrastructureModules(), ProvideMiddleware in the
  server's package, its Config a field of that server's. Add a case for it: `docs_test.go`'s one placement test runs
  against an httphealth workspace, so test `docs.Placement` directly. Done when it passes
- [x] 6.2 Run `make gowork`, and bump `cmd/pkg/VERSION` from 0.1.4 to 0.1.5 (patch: baked values and a placement note).
  Done when `make check-generated` passes
- [x] 6.3 Verify `cmd/pkg`

## 7. Tier 2: the constitution

- [x] 7.1 `openspec/config.yaml`, "Choosing how to expose a type", point 2: replace "Not for middleware or decorator
  shapes (func(http.Handler) http.Handler); those are named for what they wrap." with "Not for functions that wrap a
  handler or a round tripper (func(http.Handler) http.Handler); those are named for what they wrap. One that builds a
  middleware value from a Spec is a Provider like any other." Done when the file still parses (`openspec instructions
  proposal --change add-httpaccesslog --json` prints the new text)

## 8. Tier 2: the three together

- [x] 8.1 In `.scratch/`, run a program in workspace mode with an httprouter server and a grpcserver server, both with
  the middleware, telemetry's log middleware and `min_status` unset, then 500. Send a matched route, an unmatched path,
  a 413, a 500, a panic, a gRPC success, a gRPC `Internal` and a cancelled stream. Done when the saved output shows the
  lines the specs describe and each planted token appears nowhere in it
- [x] 8.2 Run `make sweep`, `make check-readmes` and `make check-generated`. If one fails, fix, and repeat the touched
  modules' verification and these until they pass

## 9. Tier 2: names a handler lists, and hijacked connections

- [x] 9.1 `http/httpaccesslog/response.go`: a `Hijack` hook that, once one succeeds, keeps the other hooks from changing
  the status and the size (design.md Decision 8). Test "An error after a hijack" over a real connection, and a hijack
  that fails, after which a status still counts. Done when they pass, the first failing on the code before it
- [x] 9.2 `http/httpaccesslog/show.go`: `Show(ctx, names...)`, with the middleware putting the request's list on the
  context and building the masker from both lists only for a line whose request has names of its own (design.md Decision
  5, "A handler lists its own names"), and keeping the names for the route they were listed on alone. Its godoc says that
  names listed before routing don't count once a route is reported. Test the scenarios of "A handler lists safe names
  for its own routes" that need no Echo, "A router inside another" by reporting two routes through `requestinfo`, those
  of "Listing names never affects a request", the last under `-race`, several calls adding up, and an empty name. Done
  when they pass
- [x] 9.3 `http/httpaccesslog/route`: `Show(names...)`, Echo middleware over it. Test the Echo scenarios through an Echo
  router with a group per handler; under `-race`, one `Show` built from a slice with spare capacity on concurrent
  requests that each list a name more, none showing on another's line; and that `go list -deps` of
  `http/httpaccesslog`'s root package names no Echo package. Done when they pass
- [x] 9.4 `http/httpaccesslog/README.md`: rewrite "Showing values" around the two lists, `Settings.Show` for what's safe on
  every route and `route.Show` for the rest, with an example of each and of `Show` in a net/http handler, that a name
  goes ahead of a guard to count for the requests it refuses, and that `g.Use` covers only the routes added after it;
  add the exported members, the subpackage's in a table of its own. The Standalone and With fx examples list `page` alone
  in `Settings.Show`. Done when no sentence says one list serves every route, no example lists `id` for a whole server,
  and `make lint`'s README check passes
- [x] 9.5 `cmd/pkg`'s placement for httpaccesslog: a handler lists its own names in its Register. Done when its test
  passes
- [x] 9.6 Measure Decision 9's numbers again, with rows for a request that has names of its own, below `min_status` and
  logged. Done when the table has them
- [x] 9.7 Verify `http/httpaccesslog` and `cmd/pkg`, and run 8.1's program again with a handler listing `id` through
  `route.Show`, another route holding a planted token under the same name, and an httprouter handler that hijacks,
  writes a WebSocket handshake to the connection itself and returns its read's error once the client leaves. Done when
  the first value shows, no planted token does, and that handler's access line isn't a 500
- [x] 9.8 Run 8.2's checks again
- [x] 9.9 Compare a route's path values as well as its template in `Show`, and have `route.Show` list nothing for a
  request that matched no route, saying so in its godoc and the README. Test a router inside another with the same
  template, one with the same values, an Echo group's not-found routes and the router's own 404 and 405, and a not-found
  handler calling `httpaccesslog.Show`. Done when they pass, Decision 9's numbers are measured again, and 9.7's gates
  and 9.8 have passed again

## Workflow follow-up

- Tier 2's pull request waits for tier 1's releases.
- Archive the change on tier 2's branch, recording deviations and review fixes in design.md and rolling its rationale
  into `docs/http.md` and `docs/grpc.md` as the Migration Plan lists.
