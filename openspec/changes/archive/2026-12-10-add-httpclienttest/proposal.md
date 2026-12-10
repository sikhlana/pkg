## Why

Code that calls an upstream through an httpclient or httprestclient client has no supported way to be tested without the network. A test either hand-writes a `RoundTripper`, re-choosing how bodies are encoded and so drifting from the codecs production negotiates with, or it quietly reaches a real host. Laravel Go's `httpclienttest` showed the shape worth having: stubs matched by URL, every request recorded, and requests nobody stubbed refused. Ours can go further by failing the test outright on a stray request, and by answering through the app's own codecs, as `testing/httproutertest` already does for the server side.

## What Changes

- New module `testing/httpclienttest` (`go.saifmahmud.name/pkg/testing/httpclienttest`), starting at 0.1.0. It fakes the outgoing side of an app's HTTP clients for tests:
  - **`New(t, opts...)`** returns a `Fake` belonging to one test. `WithCodecs` gives it codecs when it's used without fx.
  - **`Fake.Handle(pattern, answer)`** registers an answer under a `net/http` ServeMux pattern (`"GET api.example.com/users/{id}"`): method, host and path, with wildcards. The most specific pattern wins. A pattern ServeMux rejects, or one that conflicts with another, fails the test.
  - **Answers:**
    - `Status`;
    - `Body` for raw bytes under a content type;
    - `Value`, encoded through the codec the request's `Accept` negotiates, as a router would;
    - `FailedConnection`, a refused connection as a real `*net.OpError`;
    - `Delay`, which waits unless the request's context ends first;
    - `Sequence`, which answers in turn;
    - `Func`, which picks an answer from the request, path wildcards included.
  - **Strays fail the test:** a request no pattern matches, or one an exhausted sequence can't answer, fails the test and returns `ErrNotFaked` to the caller, so a caller that swallows the error still fails. `AllowStray(patterns...)` lets matching requests through to the real transport.
  - **Records:** `Fake.Requests` and `Fake.Matched(pattern)` return what was sent, in order: the matched pattern, the method, the URL, the headers and the body. `Record.Decode(t, target)` decodes a body through the codecs by its `Content-Type`. Tests check records with testify; the module adds no assertion family.
  - **`Fake.Option()`** decorates `httpclient.Provider` under fx. Every named client then sends through the fake, beneath its own middleware, so httprestclient clients and their retries do too. The codecs come from the app's codec group.
  - **`Fake.Transport(next)`** wraps a round tripper for clients built without fx.
- httpclient's README gains a Test Helpers section pointing at the module. httprestclient's README gains a short section on testing REST clients with it: retry waits, `Retry-After` on canned answers, and refused connections.
- **Left out:**
  - an exported way for a Provider decoration to read a client's name, so records carry the host but not the client;
  - client spans for faked requests;
  - a fake clock for retry waits;
  - assertion helpers beyond records;
  - wiring the fake into the create-go-project scaffold.
- The root README gains a Modules row, and `go.work` registers the module.

## Capabilities

### New Capabilities

- `httpclienttest` (specced because client tests across services depend on its matching, stray and encoding rules, the constitution's test for speccing a `testing/<module>test` package):
  - answering requests by ServeMux pattern;
  - failing the test on stray requests, and letting allowed ones through;
  - recording requests and decoding their bodies through the app's codecs;
  - the answers, negotiated values and connection failures among them;
  - wiring under fx beneath every named client's middleware, and wrapping a transport without fx.

### Modified Capabilities

None. httpclient and httprestclient gain README sections only; no requirement of theirs changes.

## Impact

- **`testing/httpclienttest` (new module):** all of its exported API is new.
  - **Exposure shape:** a plain function `New` returning a `Fake`. The `Fake` has registration, record and wiring methods, plus answer constructors and options.
  - **No `Module`, `Config` or runner:** as a `testing/<module>test` package, it isn't wired into an app.
  - **Dependencies:** it imports httpclient (for `Provider`), httpnegotiation, fx and testify, all already in the module graph. Its own tests use a small test codec, never `httpnegotiation/protobuf`.
- **`http/httpclient`:** README only (a Test Helpers section). Patch bump.
- **`http/httprestclient`:** README only (testing REST clients through the fake). Patch bump.
- **Other modules:** none touched.
- **Docs and repo files:** `README.md` (a Modules row), `go.work` (`use ./testing/httpclienttest`).
- **Release:** one pull request. Every module the new one requires is already published.
