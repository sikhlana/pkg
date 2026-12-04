# Design

## Context

See proposal.md for why. go-modules' `http/negotiation` (read on its `origin/main`, with `docs/content-negotiation.md` and the archived `replace-http-binding-with-negotiation` change) is the prior art: binders claimed by `Content-Type`, encoders chosen from `Accept` through `github.com/elnormous/contenttype`, a JSON default pinned regardless of fx group order, and 400 and 406 errors that render through structural interfaces. It was wired per server, and the negotiation module imported the router so the router could own the interfaces.

Two framework facts shape this design, read from `github.com/labstack/echo/v5@v5.4.7` and `resty.dev/v3@v3.0.0-rc.4`:

- Echo binds through a replaceable `e.Binder`, whose `DefaultBinder` already binds JSON, XML, urlencoded and multipart, and returns 415 for anything else. Its problem handler (`ProblemDetailsHTTPErrorHandler`, `rfc9457.go`) takes an error's status from any `StatusCode() int` method through `errors.As`, without the error importing Echo. Echo has no response negotiation.
- resty encodes and decodes through codecs registered per media type, `func(io.Writer, any) error` and `func(io.Reader, any) error`, looked up by the request's or response's `Content-Type`. A request middleware added with `AddRequestMiddleware` runs before `MiddlewareRequestCreate`, which merges the client's headers into the request's and then encodes the body.

Both frameworks speak `io.Reader` and `io.Writer` at the seam, which is what lets one codec serve both.

## Goals / Non-Goals

**Goals:**

- One codec implementation per media type, used by httprouter and httprestclient alike.
- Protobuf for the whole app from one listed module, with no per-server or per-client wiring.
- No cost for an app that doesn't list a codec: routers and clients behave as today, apart from the built-in text binder.

**Non-Goals:**

- Negotiating `Accept-Charset`, `Accept-Encoding` or `Accept-Language`.
- Negotiated error bodies: problems stay `application/problem+json`, which resty's JSON decoder already reads.
- A different codec set per server or per client. An app needing that builds routers or clients through the Providers by hand with their own codecs.

## Decisions

### 1. The consumers import the core package, not the other way round

httprouter and httprestclient import `httpnegotiation`'s core package and take its codec group through their Providers. The core package imports neither Echo nor resty.

go-modules ran the other way: negotiation imported the router, which owned `BodyBinder` and `Responder`, so the router never depended on the encoders. That suited per-server wiring, where the app named a server for each binder. Here the codecs reach every router and client without naming one, which only works if the consumers collect them; and since the core package is framework-neutral, importing it costs httprouter and httprestclient nothing beyond the standard library and contenttype. The constitution's rule that a module doesn't import a sibling just to integrate with it isn't at stake: httpnegotiation is a primitive the two layers are built on, not a peer they integrate with.

### 2. Codecs on io.Reader and io.Writer, with Supports

A `Codec` reports its media types (the first is the one it writes), decodes from an `io.Reader` into a target, encodes a value to an `io.Writer`, and reports whether it `Supports` a Go value, as a decode target or an encode value. JSON supports anything; protobuf supports a `proto.Message`.

`Supports` is what makes global wiring work. go-modules treated a protobuf body bound into a non-proto target as a 500, because wiring the binder for a server meant its developer had declared that server took protobuf. Wired globally, nobody declared it, so the mismatch is the client's: a 415. The same check picks the response encoders able to encode a value (Decision 5) and the client's `Accept` and `Content-Type` (Decision 8).

go-modules' encoders took an `echo.Context` and wrote the response themselves; that would tie the core package to Echo and leave resty without a codec.

### 3. Built in: JSON and the text binder; plugged in: the codec group

JSON (`application/json`) and the text binder (`text/*`) are built into the core package and always present. Other codecs join through `group:"httpnegotiation:codec"`: the constant `CodecGroup`, a typed `ProvideCodec(constructor)` helper, and two collectors, the `Codecs` field on httprouter's and httprestclient's `ProviderParams`. `httpnegotiation/protobuf.Module` is `ProvideCodec` over the protobuf codec. A nil codec, or a nil pointer behind one, is left out.

JSON uses `encoding/json`. `encoding/json/v2` was considered and dropped: in Go 1.27 it still builds only under `GOEXPERIMENT=jsonv2`, which every consuming app would have to set. protojson isn't needed: the app's generated messages implement `json.Marshaler` and `json.Unmarshaler`, which `encoding/json` calls. They do so on pointer receivers, and protobuf messages are always handled by pointer, so no realistic caller misses them.

The protobuf codec decodes with `proto.UnmarshalOptions{Merge: true}`. A plain `proto.Unmarshal` resets the message first (`proto/decode.go`), so it would wipe anything set on the target before the body, unlike `encoding/json`, which merges. Generated messages carry no `param` or `query` tags, so in practice nothing is bound into them first; handlers read path values with `c.Param`. Merging keeps the two codecs consistent and costs nothing.

The text binder copies a `text/*` body into the target's field tagged `body` (a `string`, a `[]byte` or an `io.ReadCloser`), the same contract as go-modules' text binder. It claims a body only when the target has such a field; otherwise it reports the body unclaimed, and the caller's own binding handles it. Built in, it changes one thing for every router: a `text/*` body reaching a handler whose target has a `body` field binds instead of failing with Echo's 415. A target without one is left to Echo's `DefaultBinder` as today: `text/plain` still gets a 415, and `text/xml` still binds into `xml`-tagged fields through `encoding/xml`. Claiming every `text/*` regardless of the target, as an earlier draft did, would have turned `text/xml` binds into 415s. Responses don't negotiate text.

Media types are claimed exactly, with the text binder catching any `text/*` no codec claims exactly, for targets with a `body` field. Two codecs claiming the same media type, a plugged-in codec and a built-in one included, fail the Provider's build with `ErrDuplicateMediaType`: dig shuffles groups, so letting either win would make the winner depend on registration order.

### 4. httprouter binds claimed bodies through the negotiator, and hands everything else to Echo

Every router replaces `e.Binder` with one that asks the negotiator first whether a codec, or the text binder for a target with a `body` field (Decision 3), claims the request's body.

- **Unclaimed:** the whole request goes to `(&echo.DefaultBinder{}).Bind(c, target)`. urlencoded, multipart, XML and every other unclaimed body bind byte for byte as today, `form` tags, files, Echo's query-method rule and its map-target handling included.
- **Claimed:** the Binder calls `echo.BindPathValues`, then `echo.BindQueryParams` only for GET, DELETE, HEAD and QUERY, the methods Echo's unexported `bindPathAndQuery` binds query values for, then decodes the body through the negotiator.

Copying Echo's path-and-query logic for every request, as an earlier draft did, would have duplicated unexported behaviour on the path that should stay untouched, and drifted as Echo changes. Only the claimed branch repeats it, through Echo's exported functions, and its one rule (which methods bind query values) is pinned by a test.

JSON is claimed by the built-in codec, so it takes the claimed branch: the same `encoding/json` call as Echo's serializer, but a malformed JSON body renders as the shared 400 (Decision 6) rather than Echo's message.

A request with no body (`Content-Length: 0`) binds path and query values only, as Echo does. `Content-Type` is matched with `mime.ParseMediaType` and a lookup, ignoring parameters such as `charset`; a request has one `Content-Type`, so there's nothing to negotiate and no need for the library.

### 5. Respond negotiates among the encoders that can encode the value

`httpnegotiation.Respond(x, code, v)` takes an `Exchange`, any value with `Request() *http.Request` and `Response() http.ResponseWriter`, which `*echo.Context` already satisfies, so the core package needn't import Echo and a plain net/http handler can call it too. It finds the negotiator on the request's context and falls back to the built-in codecs without one.

The negotiator offers the media types of the codecs whose `Supports(v)` holds, JSON first and the rest sorted, and asks contenttype for the best match to `Accept`, which handles q-values, wildcards and precedence. JSON first pins an absent `Accept`, or `*/*`, to JSON whatever order the group arrived in, as go-modules did. contenttype's `ErrNoAcceptableTypeFound` becomes `ErrNotAcceptable` (406). Offering only the codecs that can encode `v` is a change from go-modules, which picked the encoder first and failed with a 500 when it couldn't encode the value: a client sending `application/x-protobuf, application/json;q=0.9` to a handler returning a plain struct gets JSON, not a 500.

The value is encoded into a buffer before anything is written, so an encoding failure still renders as a 500 problem rather than a truncated 200. Writing goes through `x.Response()`, Echo's response wrapper, so the router still sees the status it committed.

**Dependency: `github.com/elnormous/contenttype`.** Accept negotiation is RFC 9110's algorithm, with q-values, `type/*` and `*/*` ranges and parameter precedence, a solved and fiddly problem. contenttype has no dependencies of its own, its sentinels map directly onto 406 and a wiring fault, and go-modules has run it in production. It's small enough to sit in the core package, which every consumer needs anyway; the rule that third-party code lives in its own package is for optional codecs, and Accept parsing isn't optional.

### 6. Errors carry their own status

The core package's sentinels, `ErrMalformedBody`, `ErrUnsupportedMediaType`, `ErrNotAcceptable` and `ErrDuplicateMediaType`, are exported `Err*` variables checked with `errors.Is`. The three a request can trigger carry a `StatusCode() int` (400, 415 and 406), so Echo's problem handler renders them with that status and httprouter's span reporting reads it, without httprouter mapping them. A decode failure wraps its cause after the sentinel; Echo's handler doesn't expose a non-`HTTPError`'s message, so the cause reaches logs and spans, never the client.

go-modules' errors implemented http/problem's methods structurally for the same reason; Echo's own `HTTPStatusCoder` is the equivalent here.

### 7. The negotiator travels on the request context, only when needed

httprouter's Provider builds a negotiator from its codecs and, only when at least one codec was plugged in, installs a middleware that puts it on the request's context through `httpnegotiation.NewContext`. Without plugged-in codecs, `Respond`'s fallback to the built-in codecs gives the same answers, so the middleware would only cost a request copy and a context value per request. With it, that's two allocations per request, on par with the context-timeout middleware already in the stack. httpserver's client IP reaches httprouter the same way (`clientip.FromRequest`).

A Binder doesn't need the context: the router builds it with the negotiator directly.

### 8. httprestclient picks Accept and Content-Type per request

Every REST client registers each plugged-in codec as resty's encoder and decoder for each of its media types. resty's own JSON codec stays: it's the same `encoding/json`, with resty's HTML-escaping options intact.

A request middleware, added with `AddRequestMiddleware` so it runs before resty merges the client's headers and encodes the body, then sets:

- `Accept`, unless the request or the client sets one, and only when a plugged-in codec supports the request's result: the media types of those codecs, sorted, followed by `application/json;q=0.9`. Otherwise none: resty sends no `Accept` by default, and the Goals promise no change without a codec, so a download or an XML call isn't asked for JSON.
- `Content-Type`, unless the request or the client sets one: the first media type of the first plugged-in codec, by media type, that supports the request's body. Otherwise resty detects it as before.

A fixed protobuf `Accept` for every request was considered and rejected: a server able to answer in protobuf would do so for a handler returning a protobuf message, and resty couldn't decode that into a plain-struct result. Deciding from the result's type keeps every response decodable.

`NewProvider()` becomes `NewProvider(ProviderParams)` (**BREAKING**) to take the codec group, under the constitution's single-Params rule for fx constructors; a second constructor beside it would be a pass-through wrapper. httprestclient is at 0.1.0 with no known callers, so the break costs a minor bump and a `!`.

### 9. Release order

httpnegotiation publishes first, on its own pull request. httprouter (0.3.0 to 0.4.0) and httprestclient (0.1.0 to 0.2.0) then require its published version, in a second pull request that archives this change. The constitution forbids replace directives, so the second tier waits for the first to publish.

## Risks / Trade-offs

- [A handler replaces its request's context with one not derived from it, losing the negotiator] → `Respond` falls back to the built-in codecs and answers JSON; a protobuf-only `Accept` then gets a 406. Documented in the README; derived contexts, the norm, keep it.
- [resty looks a decoder up by the response's whole `Content-Type`, parameters included, so `application/x-protobuf; charset=binary` finds no decoder and the body is read raw] → the router writes the bare media type. Note it in the README for servers outside this repo; registering parameterised variants would be guesswork.
- [Built-in JSON binding changes the detail of a malformed-JSON 400 from Echo's message to the shared one] → intended: one failure shape across codecs. The status is unchanged.
- [The text binder turns some 415s into successful binds] → only for targets that opted in with a `body` field; every other `text/*` body, `text/xml` included, binds through Echo as before.
- [The claimed branch doesn't copy Echo's leniency for a map target whose path or query values its map can't hold, which Echo skips for non-form bodies] → a map target with an unsupported value type on a route with path values is not a realistic handler; noted, not acted on.
- [Once an app lists `protobuf.Module`, a protobuf message body sent without a `Content-Type` goes out as protobuf to every server, a third-party JSON-only API included] → unlikely, since such APIs don't take generated messages; the README says so, and a caller-set `Content-Type` wins. No behaviour change.
- [Each negotiated response allocates] → the `charset=utf-8` parameters map on JSON's offer escapes to the heap, beside the response buffer and the per-range maps contenttype allocates parsing `Accept`. Hoisting it would need a package-level map or dropping the zero-Negotiator fallback; noted, not acted on.
- [Response encoding buffers the whole body] → one buffer per negotiated response. Streaming handlers keep writing to `c.Response()` directly, as today.

## Migration Plan

1. Pull request 1: `http/httpnegotiation` at 0.1.0, with its README, the root README row, `go.work` and `docs/http.md`. Merging publishes `http/httpnegotiation/v0.1.0`.
2. Pull request 2, after that tag exists: httprouter and httprestclient require it, with their VERSION bumps, READMEs and this change archived on the branch. Its title carries `!` for httprestclient's break.

Rollback is per module: an app pins the previous httprouter or httprestclient. Nothing is stored, so nothing needs migrating.

## Docs rollup at archive

Roll into `docs/http.md`: why the consumers import the core package (Decision 1), why a mismatch is a 415 under global wiring (Decision 2), why codecs claim media types exactly and duplicates fail, and why the text binder claims only targets with a `body` field (Decision 3), why unclaimed requests go to Echo whole (Decision 4), why `Respond` offers only encoders that can encode the value (Decision 5), and why the client decides `Accept` per request (Decision 8).

## Review fixes

Before implementation, a review of these artifacts against echo v5.4.7, resty v3.0.0-rc.4 and protobuf v1.36.11 changed three things:

1. The text binder claims a `text/*` body only for a target with a `body` field, so `text/xml` still binds through Echo (Decision 3; the httpnegotiation and httprouter specs).
2. The protobuf codec merges into the target rather than resetting it (Decision 3; "The protobuf codec").
3. httprouter's Binder delegates unclaimed requests whole to Echo's `DefaultBinder`, and repeats Echo's path-and-query rule only for claimed bodies (Decision 4).

A fourth finding, protobuf bodies reaching JSON-only third-party APIs, went into Risks with no behaviour change.

## Implementation notes

Pull request 1 (`http/httpnegotiation`), recorded as it was built; groups 7 to 9 add theirs.

1. The context setter is `NewContext(ctx, n)`, not `WithNegotiator`: the sibling `clientip.NewContext` uses that name, and the constitution keeps `WithX` for helpers that wrap `fx.Supply`.
2. `Negotiator.Codecs()` is exported, returning the plugged-in codecs sorted by the media type each writes, so httprestclient (Decision 8) can register them with resty and build `Accept` without repeating the nil filtering. It has to ship in 0.1.0 for pull request 2 to use it.
3. The zero `Negotiator` has the built-in codecs alone, so `Respond`'s fallback needs no package-level negotiator.
4. JSON is offered to contenttype as `application/json; charset=utf-8`. contenttype follows RFC 9110, so an `Accept: application/json; charset=utf-8` matched no bare offer and was a 406; `encoding/json` always writes UTF-8. The response still carries the bare `application/json`.
5. An `Accept` contenttype can't parse is a 406 wrapping its error, the client's fault, rather than the 500 go-modules returned.
6. A read or decode failure that already carries a status (Echo's body limit returns a 413 from the body's reader) keeps it instead of becoming `ErrMalformedBody`, as Echo's own `wrapBindBodyError` does.
7. The text binder counts a `body` field only when it's exported and a `string`, `[]byte` or `io.ReadCloser`; any other is "without such a field", so the body is left unclaimed rather than failing with a new sentinel.
8. `protobuf.ErrNotMessage`, in `protobuf/errors.go`, is returned when `Codec.Decode` or `Encode` gets a value that isn't a `proto.Message`. A Negotiator never passes one, since it checks `Supports`; resty can, when a protobuf response meets a plain-struct result.
9. A codec claiming no media type is left out like a nil one.
10. `+json` types such as `application/problem+json` aren't claimed by JSON, matching Echo, which matches media types exactly. Tests cover the standard content types on both sides: binding (JSON with and without charset or case, `text/*`, XML, urlencoded, multipart, octet-stream, `+json`, protobuf and an image type) and `Accept`.
11. `docs/http.md`'s negotiation section links to this change in `openspec/changes/`; fix the link to the archive path when archiving.

Review fixes at e6949d2 (task 6.3):

12. `isNil` listed `reflect.Interface`, a kind `reflect.ValueOf` never returns for an interface's dynamic value; dropped, so the list matches the constitution's nil pointer, func, map, slice or channel.
13. `NewNegotiator`'s godoc had a 144-column line; rewrapped at 120, wording unchanged.
14. The per-response allocation of JSON's offer parameters is recorded under Risks, not changed.

Pull request 2 (httprouter 0.4.0, httprestclient 0.2.0):

15. httprestclient's round trip runs against a net/http server binding and answering through a `Negotiator` with the protobuf codec, not a router built by httprouter: requiring httprouter 0.4.0, released in the same pull request, would break the constitution's release order. httprouter's own tests cover its side end to end.
16. Both Providers build their negotiator on every build, so a duplicate media type fails each router or client build, wrapped as `building negotiator: ...`, beside the name `ProvideServer` and `ProvideClient` add.
17. httprouter's `NewProvider` moved the router's construction into `newRouter`, to keep gocognit under its limit once the negotiator joined it.
18. ~~httprestclient now sends an `Accept` on every request it didn't set one on, `application/json` when no codec supports the result.~~ Superseded by review fix 19.

Review fixes at 295d3e4 (task 9.4):

19. httprestclient sent `Accept: application/json` on every request with no codec-supported result, where resty sends none, so a download or an XML call to a strictly negotiating server could get a 406. It now sets `Accept` only when a plugged-in codec supports the result, and none otherwise. The httprestclient spec's "Accept follows the request's result" changed with it (Saif confirmed), gaining a "No result" scenario; `TestNegotiationAccept` asserts no header for a plain result, no result, a download and no codecs.
20. httprouter's Provider godoc broke its last paragraph mid-sentence; rewrapped at 120 columns, wording unchanged.
21. A claimed JSON body decodes through httpnegotiation's built-in codec, not `e.JSONSerializer`, so a decoration swapping the serializer changes `c.JSON` but not binding. Noted in httprouter's README Binding section; no code change.

## Follow-ups left open

- httprestclient's tests can round-trip against a router built by httprouter once httprouter 0.4.0 is published; the current round trip uses a plain net/http server with a `Negotiator` (note 15).
- The archived rationale lives in `docs/http.md`'s httpnegotiation section, which links here.
