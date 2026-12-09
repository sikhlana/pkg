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
- **Host:** the mux matches on `r.Host`. The copy keeps the request's `Host` and falls back to `URL.Host` when it's empty, the same choice net/http's transport makes for the wire. A caller dialling an IP with a virtual-host header is therefore matched by that header. The mux strips the port, so `api.test/...` matches `api.test:8443` too; the README says so.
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

`Record.Decode(t, target)` rebuilds a request from the record and calls `Negotiator.Bind`. An unclaimed type, or an `*Error` from Bind, fails the test with `require`, showing the content type and body. That's the same failure contract as `httproutertest.Env.Decode`, and it keeps decoding rules in httpnegotiation.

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

## Rollup at archive

Decisions 1 (decorating the Provider rather than adding a seam to httpclient), 3 (strays fail the test, not only the call) and 7 (the module's tests never require httprestclient, resty or protobuf) are durable rationale. At archive they move into `docs/http.md`, beside the httproutertest section that records the same patterns for the server side.

## Open Questions

None that change the specs or tasks; the spike items above have fallbacks within the same design.
