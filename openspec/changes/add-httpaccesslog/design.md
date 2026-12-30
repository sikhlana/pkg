# Design

## Context

See proposal.md for why, and specs/ for the behaviour. What shapes the approach:

- httpserver wraps a server's whole middleware chain in otelhttp, so any middleware runs inside the request's span. The
  chain is ordered by `Order()`, lowest outermost, and httpserver's README places a recovery middleware at -1000.
- The route is known only inside httprouter. `report`, its first middleware after routing, already hands the route to
  otelhttp through a `Labeler` on the context, because a middleware that copies the request hides anything set on it.
- A gRPC call's failure is an HTTP 200 with the code in the trailers. Only grpcserver's outermost built-in interceptor,
  `instrument`, knows the code the client receives: an app's interceptors run inside the ones that turn a panic into
  `Internal` and a shutdown into `Unavailable`.
- httprouter and grpcserver both already require httpserver.
- urlmask masks every query value with `***`, and its design left a list of safe names for the first consumer to need
  one. It passes path segments through, so it can't make a path such as `/reset/8F3A1C` safe.
- Echo reuses a context's path values for the next request.
- otelhttp's request reads `Pattern`, and net/http removes an upload's temporary files only through the request it
  handed out, so a middleware that copies the request has to copy both back, as httpserver's `untrusted` does.

## Goals / Non-Goals

**Goals:**

- One line per request on a chosen server, whichever layer answered it, HTTP or gRPC.
- Forgetting to list a parameter costs a `***`, never a leaked token.
- No cost beyond a context lookup on servers without it.

**Non-Goals:**

- Adding the route to every line logged during a request. A log middleware reading the same record can do it later.
- Sampling, a slow-request threshold, a list of headers to log, and a cap on a line's length. Each is additive.
- An on/off switch beside `level`. An app that wants no access log doesn't add it, and `level: debug` hides it wherever
  the app logs at Info (Decision 7).
- A gRPC message's fields, which are the request's body.
- The scaffold listing the module, and logging httpclient's outbound requests.

## Decisions

### 1. The layers report outwards, through a record httpserver owns

`http/httpserver/requestinfo` holds an `Info` that a middleware puts on the context and the layers inside fill:

```go
type Route struct {
	Template string
	Values   []Value // path values, in the route's order
}

type RPC struct {
	Procedure string // no leading slash
	Code      string // gRPC's name; empty until the call returns
	Status    int    // the code's HTTP equivalent
}

func NewContext(ctx context.Context, i *Info) context.Context
func FromContext(ctx context.Context) (*Info, bool)
```

`Info` has a setter and a getter for each, behind a mutex, since a timeout middleware can answer while the handler still
runs. The package imports only the standard library and sits beside `clientip`, which is carried the same way. httpserver
itself never creates an `Info`.

A middleware uses the `Info` it finds on the context, and adds one only when there's none. A context carries one `Info`,
so a second hides the first from the layers inside: two middleware that each added their own would leave the outer one
with no route and no RPC. httpaccesslog runs outermost, but an app's own middleware can still sit outside it, and the
layers inside report the same either way.

Alternatives considered:

- **An Echo middleware and an interceptor the app adds.** Rejected. An app's interceptor can't see the final code, as
  Context says. Echo middleware an app adds to a router runs after CORS, CSRF and the body limit, so a request rejected
  there would have no route. It would also be two more things to wire, and to forget.
- **httprouter and grpcserver import httpaccesslog.** Rejected: every router would depend on a module most apps don't
  list. Both already depend on httpserver.
- **Read them from otelhttp's `Labeler`.** Rejected: it exists only when the app has telemetry, and path values must
  never reach metric attributes.
- **Read `r.Pattern` and `r.PathValue`.** Rejected: middleware in between that copies the request hides the pattern Echo
  sets, Echo sets it for a 405 too, which matched no route, it deliberately sets no path values, and neither exists for
  an RPC. So a server whose handler is an `http.ServeMux` logs no route, which the README says, unless the handler
  reports one itself.

### 2. A middleware of its own, not part of httpserver

It's added per server through `httpaccesslog.ProvideMiddleware(server, constructor, anns...)`, whose constructor returns
a `Spec`, as httpserver's and httprouter's helpers take one. `Module` provides the `Provider` that builds every
middleware from its `Spec`, over the app's optional logger; `WithName` puts `server` on its records.

```go
httpaccesslog.Module,
httpaccesslog.ProvideMiddleware("public", func(c Config) httpaccesslog.Spec {
	return httpaccesslog.Spec{
		Config:   c.Public.AccessLog,
		Settings: httpaccesslog.Settings{Show: []string{"id", "page"}},
	}
})
```

The helper wires the instance through fxwiring under a tag of its own, which is what makes adding it twice fail, then
registers it with `httpserver.ProvideMiddleware`, which checks the server's name. Registering into httpserver's group
directly would skip that check.

The helper checks the server's name before either, as httprouter's does, so an invalid one fails once. The module
re-exports the fxwiring sentinels its errors can carry, `ErrInvalidName` and `ErrInvalidBuild`; an unknown server is
httpserver's `ErrUnknownServer`. An empty name in `Show` is a validate tag's problem, reported by configvalidator under
its field path like every other module's settings, so it has no sentinel.

A `Provider` that returns middleware needs a word, since the constitution says the shape isn't for middleware or
decorators. That line is about functions that wrap a handler, `func(http.Handler) http.Handler`. This one takes a `Spec`
and builds a value per server, which is what the rule for named instances asks to go through a Provider. The line is
reworded in this change to say so.

httpserver could write the line itself behind a setting. Rejected: it settled on a general chain over fixed slots for
one concern each, and an access log needs urlmask, which a server doesn't.

### 3. It runs outermost, at order -2000

Outside a recovery at -1000, so a recovered panic is logged as the 500 the client got, and outside auth, so refusals are
logged. It's still inside otelhttp, so the line carries the trace's ids. The line is written with the original request's
context, after the handler returns, in a defer, so a panic passing through is logged too. Nothing recovers it.

### 4. The status is the one the caller understands

For an RPC with a code, the status is the code's HTTP equivalent; otherwise it's the response's. `min_status` compares
that value, and the line shows it.

grpcserver maps codes with the table the Connect protocol defines, beside its table of gRPC names, because connect-go
doesn't export its own. A test calls a real server over Connect once per code and compares the mapping with the HTTP
status it answers with, so a change in connect-go fails the build.

Alternative: log the 200 that was sent beside the code. Rejected: `min_status` would then drop or keep lines by a number
the line doesn't show, and a search for `status>=500` would miss every failed gRPC call. The code beside it says which
kind of request it was. It does differ from a load balancer's log, which records the 200, and the README says so.

### 5. Names are listed as safe, not as sensitive

`Settings.Show` lists the names whose values are logged as they are, one list for path values and query values.
Everything else is `***`, urlmask's placeholder. It's developer wiring, since code owns its parameters' names.

A list of sensitive names was considered. Rejected: it fails open. The first `reset_token` nobody lists is in the logs
for as long as they're kept, while a name missing from this list shows up as a `***` the first time someone needs it.

urlmask gains the list as a type, so one implementation splits and masks entries:

```go
func New(show ...string) Masker

func (m Masker) URL(u *url.URL) string
func (m Masker) Raw(s string) string
func (m Masker) Query(rawQuery string) string
func (m Masker) Value(u *url.URL) slog.LogValuer
func (m Masker) Param(name, value string) string
```

The package's functions become the zero `Masker`'s methods, so they can't drift. A listed entry is kept whole and as
written, even with an empty value: the rule that masks a bare entry exists because it might be a token, and one that
equals a listed name isn't. Names compare after unescaping, as a server reads them. `Param` serves path values, which
arrive as a name and a value.

Entries end at `&` and `;`, in a path as in a query, as they did before there was a list. In a path only `;` separates
parameters, so a server reads what follows an `&` as part of the value. A listed name therefore counts only up to its
parameter's first `&`, and what follows is masked as without a list: `;id=1&token=SECRET` is more likely a query written
in the wrong place than an id with an `&` in it.

Two names shouldn't be listed, and the README says so. A Connect GET request carries its message in the `message` query
parameter, so listing it would log a body. `*` isn't "everything": it's the name of a wildcard's value, the rest of a
mounted path, which can hold a token.

### 6. The path is never logged

The route's template and its masked values say everything the path does when a route matched. When none did, nothing
knows which segment is a secret, so the line has no path: `/reste/8F3A1C` is a mistyped reset link. otelhttp records the
path on the span, which is where to look for one.

### 7. The level is the operator's, and what a line holds

`Config.Level` (`level`) is an `slog.Level`, which configloader decodes from its text, and whose zero value is Info, so
unset means Info with no constant or resolver. It's operator config because it differs between environments: staging
logs every request at Info, while production, whose app logs at Info too, sets `debug` and shows none until a run is
started with `--debug`. The app's own level stays a flag of the run, as `docs/log.md` has it. This sets the level of one
kind of record, not what the app shows.

Every line has the one level, whatever the status. Most failures have an Error record of their own, from httprouter or
grpcserver, so raising the line for a 5xx would alert twice for one request.

Not every failure has one, so `level: debug` can hide the only line about it: a Connect error a gRPC handler built, such
as its own `Internal`, a stream drained at shutdown, or a 5xx a handler, or middleware ahead of the router, wrote itself.
The README therefore gives two production set-ups: `level: debug`, which shows nothing until `--debug`, and
`min_status: 500` at Info, which keeps a line for every request whose logged status is a 5xx and every aborted one. The
second still drops the calls connect refuses before the interceptors (Risks), and a request that failed after its 200
went out, whose error httprouter logs when the handler returns it.

Alternatives considered:

- **An `enabled` key.** Rejected: it's a second way to say what `level` says, and turning it back on means a config
  change, where a level needs only the flag.
- **Accept only `debug` and `info`.** Rejected: it's a rule of our own on top of slog's, and an operator who wants the
  lines at Warn, so that `--quiet` keeps them, has a use for it.

The message is `http request`, with these attributes:

| Key | Value | Present |
|-----|-------|---------|
| server | The server's name | with a name |
| method | The HTTP method | always |
| route | The route's template | when a route was reported |
| params | A group of the route's path values, masked | when the route has any |
| query | The query, masked | when there is one |
| procedure | The RPC's procedure | for an RPC |
| code | The code, by its gRPC name | for an RPC that returned |
| status | Decision 4's status | unless the request was aborted with none sent |
| duration | From the middleware's start to the handler's return | always |
| response_size | Bytes of body written | always |
| client_ip | clientip.FromRequest's answer | always |
| user_agent | The User-Agent header | when sent |
| aborted | true | for a panic that left the middleware |

`procedure` and `code` are the keys grpcserver's records use, and `method`, `route` and `status` the ones httprouter's
use. `params` is a group because its names come from the routes, a fixed set; the query is one string because a client
chooses its names, and each would become a field in a log index. The client IP is what the spans carry already. It can
be personal data, so the README names it.

### 8. The response is watched through httpsnoop's hooks

`httpsnoop.Wrap` returns a writer with exactly the optional interfaces the wrapped one has, plus `Unwrap`. grpcserver's
call deadlines, flushing and `http.ResponseController` all depend on that, and a hand-written wrapper is the classic way
to lose one. It's already in the build through otelhttp. The middleware gives it hooks of its own, which follow what
net/http sends:

- The first `WriteHeader` with a final status, any but a 1xx other than 101, sets the status.
- A `Write`, `WriteString` or `Flush` before one sets it to 200, even with no bytes. A `ReadFrom` does only once it has
  copied a byte: net/http sends nothing for an empty source or one that fails at once, so a proxying handler whose copy
  fails can still answer 502. httpsnoop runs the `Flush` hook for `FlushError` too. The three that write add up the
  bytes.
- With none of these, the status is 200 when the handler returned, since net/http then sends one, and absent when it
  aborted.

httpsnoop's ready-made `Metrics` was the first choice. Rejected: it takes the status from `WriteHeader` alone and assumes
200 otherwise, so an aborted request that sent nothing looks like a 200, and starting it at zero instead leaves every
handler that only writes with no status. It also has no flush hook, so a `WriteHeader(500)` after a flush would be
recorded though the client got a 200.

### 9. Cost per request

On a server without the middleware: one context lookup in httprouter or grpcserver. On one with it, every request pays
for an `Info`, a context value, a copy of the request, httpsnoop's wrapper and a copy of the path values. Attributes,
masking and the client IP are worked out only for a request that passes `min_status`. When the logger doesn't handle
the configured level, the request passes straight through. A benchmark covers a dropped and a logged request, and its
numbers go in this document at archive.

## Risks / Trade-offs

- [A long query or user agent makes a long line, which a container runtime may split] → net/http's header limit bounds
  it. A cap is additive if it happens.
- [A name listed as safe for one route is shown on every route of that server] → `Show` is per server, and the README
  says to list only names that are safe wherever they appear.
- [A secret used as a query name is logged] → urlmask's documented limit. The README repeats it.
- [A hijacked connection, such as a WebSocket, is logged when it closes, as a 101, or as a 200 when its library writes the
  handshake to the connection itself] → otelhttp's span says the same. The README notes it.
- [An RPC's status differs from the HTTP status on the wire] → Decision 4; the code beside it marks the line as an RPC.
- [connect refuses some calls before any interceptor runs: an unsupported compression, a malformed timeout, a deadline
  that has already passed] → Over gRPC they go out as an HTTP 200, so they're logged as one, with no procedure or code,
  and `min_status: 500` drops them. Only connect sees them, their spans have the same gap, and the README says so.
- [A Connect GET answered with connect's not-modified error, a 304, is logged as `code=UNKNOWN status=500`] → The call's
  span already says the same. A follow-up would fix both in grpcserver, and it only affects services that use ETags.
- [httpaccesslog's own tests can't use httprouter or grpcserver, which release in the same tier] → Its tests report
  through `requestinfo` directly, theirs check what they report, and a workspace run checks all three together.

## Migration Plan

It builds on httprouter 0.17.0, which logs the errors this module leaves out.

1. Tier 1, one pull request: `url/urlmask` 0.3.0 and `http/httpserver` 0.12.0.
2. Tier 2, one pull request, once tier 1 is published: `http/httprouter` 0.18.0, `grpc/grpcserver` 0.4.0,
   `http/httpaccesslog` 0.1.0 and `cmd/pkg` 0.1.5.

Nothing changes for an app that doesn't add the middleware. An app that does and wants it gone removes one line.

At archive: `docs/http.md` gains a section on httpaccesslog from Decisions 1, 5 and 6, and `docs/grpc.md` the status
mapping from Decision 4.

## Review record

### Tier 1, round 1

1. **Comparing two `urlmask.Value` attributes panicked** (Decision 5). The log value holds a `Masker`, whose map made it
   uncomparable, so `slog.Value.Equal` panicked, for the package's `Value` too, which used to compare. A `Masker` now
   keeps its names behind a pointer, nil when none is listed, so two values of one URL from one `Masker`, or from the
   package, are equal.
2. **A listed name uncovered part of an unlisted path parameter** (Decision 5). `;token=ab&id=cd`, with `id` listed, came
   out as `;token=***&id=cd`, because path parameters were split on `&` as queries are. They were then split on `;` alone,
   which round 2 replaced.
3. **The httpserver README's middleware lost an upload's temporary files after a panic** (Decision 1). It copied `Pattern`
   and `MultipartForm` back after the handler returned, so a panic recovered further out left the files behind. The copy
   is now deferred. A panic nothing recovers leaves them with or without the middleware: net/http removes them only for
   a request that finishes.
4. **Nothing said a middleware reuses the `Info` it finds.** Decision 1 now does, and task 5.4 covers it.

### Tier 1, round 2

1. **Splitting path parameters on `;` alone showed a secret after an `&` in a listed one** (Decision 5).
   `;id=1&token=SECRET`, with `id` listed, came out unchanged. They are split on both characters again, as before this
   change, and a listed name counts only up to its parameter's first `&`. Round 1's rule for a bare token ahead of an
   `&` went with it.
2. **An escaped `/` in a value showed the rest of it when the path wasn't validly escaped.** This is older than this
   change. `/café;token=ab%2FSECRET` came out as `/caf%C3%A9;token=***/SECRET`: net/url prints such a path by escaping
   its decoded form, where the `%2F` is already a separator, and that form was what got masked. The path is now masked
   as it was written first, and then as it's printed. The second pass is still needed, because an escaped `;` is printed
   as a real one, so `/café%3Btoken=SECRET` prints a parameter that wasn't there. A URL built by hand whose `RawPath`
   disagrees with its `Path` is masked only as it's printed. FuzzRaw now checks that what path parameters hold never
   changes the result.

Over every string of up to 7 tokens drawn from a letter, `"`, `%2F`, `%3B`, `%26`, `%3D`, `/`, `;`, `&` and `=`, 11.1
million of them, the functions give what they gave before this change for a query, a validly escaped path and a URL
built by hand. For a path that isn't validly escaped, nothing a parameter holds is shown, and nothing that used to be
masked is either, except the name of a parameter whose value starts with an escaped separator or is only escaped `=`s,
such as `;name=%2F`: a validly escaped path already showed it. A listed value there comes out as net/url re-escapes it,
its `%2F` as a `/`.
