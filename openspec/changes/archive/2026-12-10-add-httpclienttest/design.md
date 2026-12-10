# Design

## Context

See proposal.md for why. The constraints that shape the approach:

- **The Provider builds the transport; `ProvideClient` adds the middleware after it.** `httpclient.ProvideClient` calls the app's `Provider` with `WithName(name)`, then sets `c.Transport = Chain(c.Transport, mws...)` (`http/httpclient/client.go`). Whatever a Provider decoration puts in `c.Transport` therefore sits beneath every middleware of that client.
- **The Provider's instrumentation wraps the real `*http.Transport` inside the Provider** (`provider.go`, `instr.wrap`). A decoration only sees the finished round tripper, spans included.
- **A Provider decoration can't read the client's name.** It gets the build options, but `options` is unexported and `WithName` is a closure (`options.go`).
- **httprestclient builds every REST client over the httpclient client of the same name** and its spec guarantees that client's middleware runs on every attempt. Anything beneath that middleware sees each retry.
- **httpnegotiation already exports both halves a fake needs:**
  - `Respond(x, code, v)` negotiates against the request's `Accept` through the `Negotiator` on the request's context. It fails with an `*Error` matching `ErrNotAcceptable` and writes nothing (`respond.go`, `negotiator.go`);
  - `Negotiator.Bind(r, target)` decodes a request body by its `Content-Type`.

  httproutertest had to re-derive the chain walk for responses (its design, decision 4). A fake decodes *requests* and encodes *responses*, which are exactly the directions these exports cover.
- **httproutertest decorates `httpserver.Provider`** and nests the test's options in a child module, so an app's own decoration of the Provider stacks rather than clashing. fx rejects two decorations of one type in one scope.
- **Laravel Go's `httpclienttest`** (`go.laravel.com/httpclienttest`, read for reference at `.scratch/2026-12-09-laravel-go/`) answers unmatched requests with an empty 200 by default. Its `PreventStrayRequests` returns `ErrNotFaked`, which a caller can swallow. Its patterns are `*` globs compiled to regexes by hand.

## Goals / Non-Goals

**Goals:**
- A client test exercises the app's real client, middleware and codecs, with only the network replaced.
- A request nobody stubbed can't pass unnoticed.
- No requirement on `httpnegotiation/protobuf`, httprestclient or resty, in code or in the module's own tests.

**Non-Goals:**
- Recording which named client sent a request.
- Spans for faked requests.
- Controlling time: retry waits and delays are real.
- Faking servers; httproutertest covers the inbound side.

## Decisions

### 1. The fake goes in by decorating `httpclient.Provider`

`Fake.Option()` returns an `fx.Decorate` of `httpclient.Provider`. The decorated Provider calls the real one, so config validation, TLS loading and proxy checks run as in production. It then replaces the client's transport with the fake wrapping it (`Fake.Transport(c.Transport)`), and `ProvideClient` chains the middleware around that. The same decorator takes the codec group (`httpnegotiation.CodecGroup`), so the fake negotiates with the app's codecs, decorations of the group included.

Alternatives:
- **An exported base-transport seam in httpclient** (an optional `ProviderParams` field). It would keep client spans and could pass the name, but it widens httpclient's production API for tests alone, the reason httproutertest didn't add a handler accessor to httpserver.
- **Decorating each named `*http.Client`.** By then `c.Transport` already holds the middleware chain, so the fake would sit outside it, and middleware wouldn't run on faked requests.

The fake wraps `c.Transport` rather than discarding it, so allowed strays still go out through the real, instrumented transport.

### 2. Patterns are ServeMux patterns, matched by a ServeMux

Each `Handle(pattern, answer)` registers an internal handler on an `http.ServeMux` owned by the fake. A request is matched by serving a copy of it through the mux, into a recorder:
- **Host and path:** the copy mirrors what goes on the wire. The mux matches on `r.Host`. The copy keeps the request's `Host` and falls back to `URL.Host` when it's empty, the same choice net/http's transport makes for the wire. An empty `URL.Path` becomes `/` on the copy, as the transport sends it, since ServeMux would otherwise redirect it and no pattern, `/{$}` included, could answer a bare-host request. A caller dialling an IP with a virtual-host header is therefore matched by that header. The mux strips the port, so `api.test/...` matches `api.test:8443` too; the README says so.
- **Body:** the copy carries a fresh reader over the recorded body (decision 5), so a `Func` answer can branch on it.
- **HEAD:** ServeMux matches a `HEAD` request with a `GET` pattern. The fake answers it with the answer's status and headers and an empty body, as a server would.
- **Matched:** the internal handler runs. It sets the answer on a per-request slot carried in the copy's context, and `r.PathValue` already works for `Func` answers.
- **Not matched:** the handler never runs. That covers a 404 and the mux's own redirects for path cleaning and trailing slashes, so all of them count as strays (no reliance on `Handler`'s returned pattern).
- **Registration:** `mux.Handle` panics on an invalid or conflicting pattern. The fake recovers that panic and fails the test through testify, naming the pattern.

Why a ServeMux: it's the standard library's maintained parser for exactly this syntax. Most-specific-wins and conflict detection come with it, and Go developers already know the patterns. Laravel's glob-to-regex compiler is the hand-rolled alternative the constitution steers away from. Query strings don't take part in matching; a `Func` answer can branch on them.

### 3. Strays fail the test, not only the call

A stray calls testify's `assert.Fail` on the fake's `testing.TB`, naming the method and URL. It then returns `ErrNotFaked`, wrapped with the method and URL, to the caller. Failing the test is what makes it strict: a caller that logs and drops the error, or a retry loop that gives up quietly, still fails the test. `assert` rather than `require`, because the stray may happen on a goroutine other than the test's, where `FailNow` isn't allowed.

`AllowStray(patterns...)` registers the patterns on a second ServeMux. A request matching no answer but an allowed pattern goes through the wrapped transport. With no wrapped transport (`Transport(nil)`), it's a stray.

### 4. Answers

`Answer` is an interface with an unexported method, so only the module's constructors implement it:

| Answer | Behaviour |
|---|---|
| Status(code) | Empty body. |
| Body(code, contentType, b) | Bytes as given. |
| Value(code, v) | httpnegotiation.Respond over an httptest.ResponseRecorder, with the fake's Negotiator on the request's context. ErrNotAcceptable fails the test (decision 3's way) and is returned to the caller. |
| FailedConnection() | A *net.OpError (dial, tcp) around os.NewSyscallError("connect", syscall.ECONNREFUSED), so httprestclient's retryConditionConnection and net.Error checks treat it as real. |
| Delay(d, a) | Waits on a timer or the request context's Done channel, whichever comes first, then answers with a or returns the context's error. |
| Sequence(as...) | Answers in turn under a mutex; exhausted is a stray. |
| Func(f) | A func(*http.Request) Answer, given the matched copy, so path wildcards work. |

`Status`, `Body` and `Value` return a `Response` with a `WithHeader(name, value)` method, for `Retry-After` and the like. The `*http.Response` is built from the recorder's result, with `Request` set to the original request, as a transport sets it.

The earlier exploration suggested rendering a 406 problem for a value no codec can encode for the request's `Accept`. Failing the test instead names the mismatch outright. It also keeps httpproblem out of the dependencies, and a real upstream's 406 body varies anyway; a test that wants one stubs it with `Body`.

### 5. Records, decoded through the codecs

The round trip reads the request body in full and closes it before matching, as a transport would. It keeps the bytes in the `Record`: the pattern that matched (empty for an unmatched stray, but kept for a request an exhausted sequence couldn't answer, so `Matched` still lists it), method, URL, a clone of the header, and body. Every request the fake passes on from those bytes gets a fresh `Body`, `GetBody` and `ContentLength` over them: the matched copy a `Func` answer sees, and an allowed stray forwarded to the wrapped transport, which therefore reaches the server unchanged. `Fake.Requests()` returns a copy of all records in order, and `Fake.Matched(pattern)` filters them by the exact registered pattern string.

`Record.Decode(t, target)` rebuilds a request from the record and calls `Negotiator.Bind`. A missing content type, an empty body (which Bind would report as unclaimed, blaming the codecs), an unclaimed type, or an `*Error` from Bind, fails the test with `require`, showing the content type and body. That's the same failure contract as `httproutertest.Env.Decode`, and it keeps decoding rules in httpnegotiation.

No assertion family (`AssertSent`, `AssertSentCount`). Records plus testify cover those, and the constitution routes every failure through testify anyway.

### 6. Without fx

`New(t, WithCodecs(codecs...))` builds the `Negotiator` from the codecs given. Under fx, the decoration's codec group replaces them. `Fake.Transport(next)` returns an unexported struct with a pointer-receiver `RoundTrip`, as the constitution asks of net/http decorators, and passes `CloseIdleConnections` to `next` when `next` has it.

### 7. httprestclient needs no code

A REST client's requests pass through the decorated httpclient client, so the fake sees every attempt. httprestclient's README gains a section covering four things:
- set `retry_wait_time` and `retry_max_wait_time` to a millisecond in tests, since zero means the 100ms and 2s defaults;
- leave `Retry-After` off canned 429 and 503 answers, or set it to `0`, since it's followed without a cap;
- `FailedConnection` is retried like a refused connection;
- `Delay` longer than the client's timeout exercises the per-attempt timeout.

The module's own tests don't import httprestclient. Go has no test-only requirements, so such an import would put httprestclient and resty in httpclienttest's go.mod, and httprestclient's tests could then never adopt the fake without a cycle; httproutertest kept clear of httpopenapi for the same reason. The spec's retry scenario uses a small middleware that resends on a 503 instead. That REST-client retries run through the httpclient client's middleware on every attempt is httprestclient's own guarantee, already specced and tested there.

## Risks / Trade-offs

- **An app that decorates `httpclient.Provider` in the same scope as `Fake.Option()`** → fx fails startup on two decorations of one type. Mitigation: the README says to put either one in a module. With httproutertest the test's options are already nested, and the spike checks this.
- **`fx.Decorate` with a value-group parameter** → if fx won't inject a group into a decorator, the codecs can't come from the graph that way. Mitigation: spike first. The fallback is an `fx.Invoke` beside the decoration that hands the group to the fake before any client is built; fx runs decorators lazily, at first use.
- **ServeMux behaviour on client requests** (`Host` handling, redirects, `CONNECT`) → covered by decision 2's copy-and-serve approach. The spike confirms the redirect case never reaches the handler.
- **Every Provider build goes through the fake, not only `ProvideClient`'s** → httpbroadcast's publisher builds its client through the Provider (`http/httpbroadcast/publisher.go`), so a test listing httpbroadcast with a fake sees publishes as strays. Mitigation: the README's With fx section says every Provider build is faked and that such traffic needs a stub or `AllowStray`.
- **The fake replaces `c.Transport` with its own type** → an app decoration nested beneath the fake's that type-asserts `c.Transport.(*http.Transport)`, as httpbroadcast's own test helpers do, no longer finds one. Mitigation: a README line saying so.
- **No client spans, no client name on records** → accepted: hosts tell clients apart in practice, and httpclient tests its own instrumentation. Because the fake sits above the instrumentation, headers it injects, such as `traceparent`, never appear in records either; the README says so.
- **Real waits** → retry backoff and `Delay` take wall time. The httprestclient README section keeps them to milliseconds.

## Spike results

Run 2026-12-10 in `.scratch/2026-12-10-add-httpclienttest-spike/` (`scripts/spike/spike_test.go`, log in `runs/`), against the published httpclient v0.3.0 and httpnegotiation v0.5.0 with `GOWORK=off`. No decision changes.

- **Value group into a Provider decorator: yes, no fallback needed.** `fx.Decorate(fx.Annotate(func(p httpclient.Provider, cs []httpnegotiation.Codec) httpclient.Provider {...}, fx.ParamTags("", httpnegotiation.CodecGroup)))` received both of httpnegotiation.Module's codecs (Text, JSON) and the named client still built. Decision 1's single decorator stands.
- **ServeMux matching on a copied client request: works as Decision 2 says.** With the copy's `Host` kept and falling back to `URL.Host` when empty, `GET api.test/users/{id}` reached the handler with `PathValue("id")` set for `https://api.test/users/42`, `https://api.test:8443/users/42`, `https://10.0.0.1:8443/users/42` with `Host: api.test:8443`, a request whose `Host` field was emptied, a `HEAD`, and a query string. `GET https://api.test/dir` against `GET api.test/dir/`, and `GET https://api.test/users/../users/42`, got the mux's 307 without running the handler; `POST https://api.test/orders` got its 404. Both count as strays.
- **Stacking with an app's own decoration: works either way round when one sits in a child module.** Fake at the root and the app's decoration in the child module that holds httpclient.Module and the client: the app's decoration runs outermost and calls the fake's. The reverse nesting runs the fake's outermost. Both in one scope fail with fx's "httpclient.Provider already decorated". A decoration only applies to clients provided in its own scope or beneath, so the fake must sit at or above the module providing the clients; the README's With fx section says so beside the one-decoration-per-scope limit.

## Review fixes

Round 1 of the implementation review (2026-12-10):

1. **`Body` with an empty content type dropped its bytes.** `Response` now carries a raw flag for `Body`, which writes the bytes whatever the content type and sets `Content-Type` only when it's given. Test: `TestBodyAnswerWithoutContentType`.
2. **A bare-host request was always a stray.** The match copy's empty path becomes `/` (Decision 2, Host and path), and the spec gains the "Bare host matched as the root path" scenario. Test: `TestMatchBareHostAsRoot`.
3. **httprestclient's README example couldn't retry.** It POSTed against a canned 503 without `retry_allow_non_idempotent`, which httprestclient never retries. It now GETs, with a line saying a POST or PATCH needs that key.
4. **A `Func` picking nil hung the round trip.** It now fails the test naming the method, URL and matched pattern (read from the match copy's `Pattern`), and returns an error matching `ErrNotFaked`. A nil answer inside a `Sequence` or `Delay` is handled the same way when its turn comes. Test: `TestNilAnswerAtAnswerTimeFails`.
5. **`Handle(pattern, nil)` was accepted** and its requests reported as unmatched. It now fails the test, naming the pattern, and registers nothing. Test: `TestPatternNilAnswerFails`.
6. **The exhausted-sequence sentinel was unexported and outside errors.go.** It's now the exported `ErrSequenceExhausted` in errors.go, an added export; the client's error for an exhausted sequence wraps both it and `ErrNotFaked`, checked with `errors.Is` in `TestRecordsExhaustedSequenceUnderPattern`, and the README lists it.
7. **Godoc mentions of other packages' symbols** are now doc links (`[httpclient.Provider]`, `[httpnegotiation.Respond]`, `[net/http.ServeMux]` and the rest).
8. **Returned errors no longer carry the package prefix** ("reading request body: %w", "encoding a %T answer: %w", "building negotiator: %w"); test-failure messages keep it.

Round 2 (2026-12-10):

1. **`Func(nil)` still hung the round trip.** `Func` wraps even a nil function, so `Handle`'s nil check let it through. The answer now checks for a nil pick at answer time, as for the other nil answers, failing the test naming the method, URL and pattern and returning an error matching `ErrNotFaked`. Test: the "func without a pick" subtest of `TestNilAnswerAtAnswerTimeFails`. The nil-result message now reads "the Func's pick returned no answer".
2. **`Record.Decode` of an empty body blamed the codecs.** It now fails first on an empty body, saying the request had no body to decode; the spec's failure list, the godoc and the README gain "an empty body". Test: the "empty body" subtest of `TestRecordDecodeFailures`.

Round 3 (2026-12-10):

1. **A request whose context had already ended still got its canned answer.** After recording it, the round trip now returns the context's error before answering, as `http.Transport` does, without failing the test: cancelling is the caller's choice. The spec's "Delays end with the request's context" requirement gains the "Context already cancelled" scenario. Test: `TestCancelledContextGetsItsError`.
2. **A request with no scheme or host was answered by a host-less pattern**, where a real transport fails it. Before matching, a URL whose scheme isn't http or https, or that has no host, is now recorded and treated as a stray, saying so. Scenario "URL without a scheme or host" under "Stray requests fail the test". Test: `TestStrayWithoutSchemeOrHost`.
3. **A pattern whose host has a port registered cleanly but could never match.** Registration now fails the test for it, naming the pattern and saying patterns match hosts without their port. The host is read between the pattern's optional method and its path and checked with `net.SplitHostPort`; ServeMux exposes no pattern parser. Scenario "Pattern host with a port" under "Invalid or conflicting patterns fail the test"; the `Handle` and `AllowStray` godoc and the README say so. Test: `TestPatternWithPortFails`.
4. **The matcher's checked type assertion guarded an unreachable state.** It's an unchecked assertion again, with a line-level `nolint` for errcheck and forcetypeassert giving the reason.

Round 4, final nits (2026-12-10):

1. **An empty method was matched and recorded as "".** net/http sends it as GET, so the round trip now works on a clone with GET when the method is empty: it's matched by GET patterns, recorded and reported as GET, and the client's request is left unchanged. Test: `TestMatchEmptyMethodAsGET`.
2. **An empty body sent through a reader other than `http.NoBody` was recorded as an empty, non-nil slice.** `readBody` now returns nil when nothing was read, so `Record.Body` is nil for a request without a body or with an empty one, as its godoc and the README now say. Test: `TestRecordsEmptyBodyAsNil`.

Noted, not acted on: records share their `Header` maps and `Body` slices with the fake's store, and host matching is case-sensitive; no real caller mutates records or configures upper-case hosts. From round 2: `Status(0)` and `Value(0, v)` panic in httptest's `WriteHeader` (a loud failure no real caller writes), stray messages for paths the mux would clean, and an allowed-stray pattern winning over a redirect in the answers mux. From round 3: a body-read failure goes unrecorded, failure messages show any userinfo in the URL (test URLs carry fake credentials), and 1xx, 204 and 304 answers can carry a body or Content-Length. From round 4: a bracketed IPv6 pattern host doesn't match a request to that address with a port, and a Func whose answer is another Func sees a drained body.

## Rollup at archive

Decisions 1 (decorating the Provider rather than adding a seam to httpclient), 3 (strays fail the test, not only the call) and 7 (the module's tests never require httprestclient, resty or protobuf) are durable rationale. At archive they moved into `docs/http.md`, under "httpclienttest: client tests on the app's own clients", after the httproutertest section that records the same patterns for the server side.

Open follow-ups: httprestclient's tests can adopt the fake, and with it check that a `Delay` longer than the client's timeout is retried while retries remain, which the README states but this module's tests can't reach; the amqpclient test `TestBuildFailureNamesTheAddressNotThePassword` failed once during a sweep and passed on rerun, a flake to triage separately.

## Open Questions

None that change the specs or tasks; the spike items above have fallbacks within the same design.
