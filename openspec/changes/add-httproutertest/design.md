# Design

## Context

See proposal.md for why. The constraints that shape the approach:

- **httpserver hands its Provider the whole production handler.** `httpserver.ProvideServer` builds each server by calling the app's `httpserver.Provider` with `Chain(spec.Handler, middleware...)`: the router httprouter built, wrapped in the server's httpserver middleware (`http/httpserver/server.go`). Building a `*httpserver.Server` opens no socket; only `Listen`, which `httpserver.ProvideRunner` calls, does.
- **Serving adds one thing on top of the handler.** `Server` gives every request's context the server's client IP resolver (`clientip.NewContext`, from `TrustedProxies`) through its base context, which `clientip.FromRequest` and httprouter's `c.RealIP()` read.
- **`httpserver.Server` doesn't expose its handler,** and httprouter keeps its `*echo.Echo` to itself, so nothing hands a test the handler a server serves.
- **fx builds only what's asked for.** A test's fx app constructs a server only when something depends on its `*httpserver.Server` (`httpserver.NameTag(name)`), so asking for one server builds that one and its dependencies, and nothing else.
- **Plug-ins live in groups the Provider collects:** codecs (`httpnegotiation.CodecGroup`), validators and extractors. So the same modules give a test the same boundary as the app.
- **Mercator's `apitest`** assembled a fixed boundary per handler constructor and wrapped it in a per-service `Env` with `Do` and `Decode`. Its 62 test files call `Do` 401 times, check `rec.Code` 370 times and `Decode` 171 times, write 54 problem checks by hand, and set headers or cookies 14 times. This sized the helper set.
- **The constitution places consumer-facing test helpers at `testing/<module>test`,** each a module of its own, never imported by its module's own tests.

## Goals / Non-Goals

**Goals:**
- A handler test gets the boundary production runs, from the modules production lists, without the harness knowing which plug-ins exist.
- No requirement on httpopenapi or any protobuf subpackage, in code or in the harness's own tests: Go has no test-only requirements, so a test import would land in go.mod.

**Non-Goals:**
- Binding a real server, or network round trips.
- Auth stubs, which differ per service.
- Checking an httpopenapi document against what handlers bind.
- Changing the create-go-project scaffold's `hello` test, which is a follow-up once the harness is published.

## Decisions

### 1. The handler is captured by decorating `httpserver.Provider`

`New(t, name, opts...)` builds `fxtest.New(t, opts..., capture, fx.Populate(&server))`:
- `capture` is an `fx.Decorate` of `httpserver.Provider` that calls the real Provider, so the config is validated as in production, and records the handler and the `Config` it was given against the `*httpserver.Server` it returned;
- `server` is populated by `httpserver.NameTag(name)`, which makes fx build that server and only that one.

The `Env` serves the handler recorded for that exact `*Server`, looked up by pointer, and builds the server's client IP resolver from the recorded config's `TrustedProxies` with `clientip.New`. That call already succeeded inside the real Provider. `Do` puts the resolver on each request's context with `clientip.NewContext`, as the server's base context does, so `c.RealIP()` resolves through trusted proxies exactly as in production. The decorator never has to read httpserver's opaque `Option` values to learn a server's name. The app is started with `RequireStart`, so start hooks run as in production, and stopped through `t.Cleanup(RequireStop)`. Nothing binds a socket, because only `httpserver.ProvideRunner`, which a test doesn't list, calls `Listen`.

The harness adds no module of its own. A test lists `httpserver.Module`, `httprouter.Module` and the app's plug-in modules as `main` does. If the harness added any, a test listing it too would fail on a duplicate provide, and "the modules production lists" would stop being literally true. `New` takes `testing.TB`, so its failures can be observed in the harness's own tests through a stub that embeds a real `testing.TB` and overrides `Errorf` and `FailNow`.

Alternatives:
- **Mercator's assembly per handler constructor.** It fixes the plug-in set inside the harness, so it drifts from the app's, and it can't serve a documented server, whose handlers need the `*Document` that `httpopenapi.ProvideServer` provides.
- **Binding the server on `127.0.0.1:0`.** It's faithful too, but slower, needs `httpserver.ProvideRunner` and a runner, and turns handler tests into network tests.
- **An exported handler on `httpserver.Server`.** It would widen httpserver's API for tests alone.

### 2. The harness never requires httpopenapi or protobuf

Because the test passes the server's own module, a documented server's `httpopenapi.ProvideServer`, its schema sources and its protobuf codecs all arrive through the consuming test's options. The harness imports only the core packages its helpers name: httpserver with its clientip package, httprouter, httpnegotiation, httpproblem and httpvalidation, plus fx and testify. No signature names an Echo type, so Echo isn't a direct requirement.

The harness's own tests keep to that too. Go has no test-only requirements, so a test import of httpopenapi or `httpnegotiation/protobuf` would put them in go.mod, enter every consumer's version selection, and stop httpopenapi's tests from ever using the harness, since each module would require the other. So codec behaviour is tested with a small test codec claiming `application/x-test` for one type, and no harness test uses httpopenapi. A documented server is an ordinary httpserver-built server to the harness. httpopenapi's tests can adopt the harness later: httpopenapi requiring httproutertest makes no cycle.

### 3. A throwaway server for one handler

`NewHandler(t, handler, opts...)` is `New` around `httprouter.ProvideServer("httproutertest", func() httprouter.Config { return httprouter.Config{} }, handler)`, with the test listing httpserver's, httprouter's and plug-in modules as for `New`. The zero config validates; the scaffold's `hello` test already builds a router from it. The fixed name is an ordinary instance name, so an option declaring a server of the same name fails startup with httpserver's duplicate-name error, which names it. A test of a documented handler uses `New` with its module instead.

### 4. Bodies go through the app's codecs

The `Env` collects `httpnegotiation.CodecGroup` from the same app, the same set the router decodes with. It builds an `httpnegotiation.Negotiator` from them only for its validation and its chain order (`Codecs()`). The Negotiator exports no encoder lookup by value and no decoder lookup by content type, so the harness re-derives the exact-plus-range chain walk as httprestclient's does. An exported chain lookup is a parked follow-up.
- **Request:**
  - a `string`, `[]byte` or `io.Reader` body is sent unchanged, with the test's content type, as httprestclient sends them. A test can then send a malformed body or a form;
  - any other body takes the test's content type (`WithContentType`), or the first codec in chain order that can encode it, and is encoded by the first codec claiming that type that can encode it. That matches httprestclient's rule for requests.
- **Response:** decoded by the first codec claiming its content type, parameters stripped, that can decode into the target. An unclaimed type, a type no claiming codec can decode into the target, and a decode error each fail the test.
- **Accept:** left unset by default, so the server's own default applies: binary protobuf for a proto message, JSON for a plain struct. Mercator forced binary protobuf, which hid what a client without an `Accept` header gets.
- **Failures:** every failure goes through testify's `require`, with the status and body in the message, as the constitution's testing rules ask.
- **Per call:** `Do` takes `testing.TB` per call and builds its request with `httptest.NewRequestWithContext(t.Context(), ...)`, which marks a body of unknown length with `ContentLength` -1 so the binder doesn't take a raw `io.Reader` for no body, so one `Env` serves `t.Run` subtests and each request belongs to the calling test.

### 5. Problems decode through httpproblem

`Env.Problem` decodes into `httpproblem.Details`, through a new `Details.UnmarshalJSON`. That keeps one definition of the problem shape: encoding and decoding live together, and a round-trip test pins them to each other. `Env.ValidationErrors` re-decodes the `errors` extension into `[]httpvalidation.FieldError` through its `json` tags, after checking the code is `validation_failed`.

`Details.UnmarshalJSON` reads the body as a JSON object of raw members (shaped by review, see Review fixes):
- an object replaces every field of the receiver. The six defined names fill their fields, each decoded into its Go type. A null one counts as absent, and one of the wrong JSON type is ignored, as RFC 9457 section 3.1 asks: dropped, left at its zero value, not moved into `Extensions`. Status takes any JSON number holding an integer that fits an int (409.0 included);
- an absent, empty, null or ignored type is about:blank, as RFC 9457 section 3.1.1 defines it;
- every other name goes into `Extensions`, decoded as `any`, as encoding/json does, so numbers are float64. The godoc says so. With no other names, `Extensions` is nil;
- a null body leaves the receiver unchanged, as encoding/json does for its own types;
- well-formed JSON that isn't an object or null fails with a `*json.UnmarshalTypeError` whose Type is `Details`, leaving the receiver unchanged.

It's the inverse of `MarshalJSON`, which writes the defined members and then the extensions at the top level. Its second consumer is an httprestclient caller wanting a problem as an error result without a struct of its own.

Alternative: a problem struct local to the harness. That's a second definition of the shape, against the constitution's one-source-of-truth rule.

### 6. Request options

`WithHeader`, `WithCookie`, `WithAccept`, `WithContentType` and `WithRemoteAddr` are functions that adjust the `*http.Request` after the harness has set its own headers, so a test's value wins. `WithRemoteAddr` drives the trusted-proxy path (Decision 1). Auth is left to each service, which passes its fake gate or middleware as fx options. Mercator's services each stubbed auth their own way.

## Risks / Trade-offs

- **A test must supply the server's Config,** since the real module's config constructor takes the app's config type (`fx.Supply(public.Config{})`) → The README shows it. A zero config validates for httprouter.
- **Server middleware needing infrastructure** (a tracer provider for otelhttp) needs it supplied too → that's the price of faithfulness. A test can supply a no-op, or use `NewHandler` to skip the server's middleware.
- **Another server in the options built as a dependency of the named one** would also go through the decorator → the lookup by `*Server` pointer still serves the named one.
- **fx's error messages are long** → they're fx's own, and they name the missing type or tag. The harness adds the server's name to its own failures.
- **The harness re-derives codec chains** that httprestclient also derives (Decision 4) → it's a second copy until an exported chain lookup lands. Tests pin both to the same order.
- **No harness test exercises a documented server** (Decision 2) → to the harness it's an httpserver-built server like any other, and httpopenapi's tests can adopt the harness later.

## Migration Plan

New module plus an additive httpproblem export, so nothing to migrate.
1. A pull request adds `Details.UnmarshalJSON` with its spec delta. httpproblem goes from 0.2.0 to 0.3.0, and merging publishes it.
2. A pull request adds `testing/httproutertest` at 0.1.0, requiring httpproblem 0.3.0, adds httprouter's Test Helpers README section (a patch bump of httprouter), and archives this change.

## Docs rollup at archive

Decision 1, capturing a server's handler by decorating `httpserver.Provider`, is cross-module rationale. At archive it moves into `docs/http.md`, under a testing heading, linked from httprouter's Test Helpers section.

## Review fixes

Round 1, on the httpproblem pull request:
1. `Details.UnmarshalJSON` rejected a JSON null body, but encoding/json calls a non-pointer field's `UnmarshalJSON` with null, so a struct with an `Error httpproblem.Details` field failed to decode whenever `error` was null. It was decided in review that null is a no-op leaving the problem unchanged, as stdlib types do. The spec's failure clause now reads "a body that isn't a JSON object or null", with a Null error field scenario. Tests cover a null body and the envelope case.
2. The godoc and README row now say that a defined member that's JSON null counts as absent; that any JSON object decodes, even one without title or status, so a caller checks Status; and that embedding Details in a struct takes over that struct's JSON encoding and decoding, so a problem goes in a named field. Tests pin the first two.

Round 2:
1. A defined member of the wrong JSON type failed the whole decode, losing the other members, but RFC 9457 section 3.1 says such a member must be ignored. Decided in review to follow the RFC: it's ignored, left at its zero value, and decoding carries on. The spec's Wrong type scenario now expects the other members to decode; to stay under the requirement length limit, the requirement is split into three (decoding members, only an object or null decodes, and defined members decoding as RFC 9457 asks).
2. An absent type decoded as "", but RFC 9457 section 3.1.1 says it means about:blank. Decided in review: an absent, null or ignored type decodes as about:blank, using the package's existing constant. The round-trip clause now says an empty type comes back as about:blank, since MarshalJSON leaves an empty type out. An Absent type scenario and tests cover it.
3. The only failure left is a body that isn't a JSON object or null. It's returned as a *json.UnmarshalTypeError whose Type is Details, so the error names the problem type and no sentinel is needed. Deviation from the review's expectation: encoding/json (Go 1.27's v2-backed implementation under v1 semantics) returns an Unmarshaler's error as it is, so inside an enclosing struct the error names Details but its Struct and Field stay empty; the method can't know its position. The enclosing-struct test asserts the type only.

Round 3:
1. A status written with a fraction or exponent (409.0, 4.09e2) is the right JSON type but failed to decode into an int, so it was ignored and the status came back 0. Status is now decoded as a JSON number and taken when it holds an integer that fits an int; a non-number or a fraction such as 409.5 is still ignored. A scenario under the RFC 9457 requirement and a test pin it.
2. An explicit empty type decoded as "", while an absent one gave about:blank and the encoder leaves an empty type out. An empty type after decoding is now about:blank too.
3. The godoc and README now limit the *json.UnmarshalTypeError claim to well-formed JSON that isn't an object or null (malformed JSON is a *json.SyntaxError), and say a wrong-typed defined member is dropped rather than moved into Extensions, a non-string code included. The wrong-type test checks the code is dropped.
4. Decision 5's bullets now describe the code as it is, and task 1.2 points at this record.

Round 4:
1. Task 1.2's instruction still said a wrong type fails; it now describes the implemented behaviour and points at this record.
2. The spec's round-trip sentence over-promised: MarshalJSON drops an extension named after a defined member, and extension values come back as encoding/json decodes them into any. It's now limited to a problem whose extensions use no defined member's name and hold such values, besides the about:blank exception.
