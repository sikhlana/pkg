## Why

A handler test today builds its router by hand with `httprouter.NewProvider`, picking codecs, validators and problem extractors itself, as the create-go-project scaffold's `hello` test does with JSON alone. A test like that passes while production renders a 422 or negotiates protobuf differently, because the test re-chose the boundary. A harness that serves the server exactly as the app wires it, from the app's own modules, removes that drift. Handlers then only need fakes for their own dependencies.

## What Changes

- New module `testing/httproutertest` (`go.saifmahmud.name/pkg/testing/httproutertest`), starting at 0.1.0. It serves a server's production `http.Handler` in-process for handler tests:
  - **`New(t, name, opts...)`** builds an fxtest app from the options a test passes, adding no module of its own:
    - the server's real module (an `httprouter.ProvideServer` or `httpopenapi.ProvideServer` call);
    - httpserver's and httprouter's modules, and the app's plug-in modules (`httpnegotiation.Module`, `httpvalidation.Module` and so on), as `main` lists them;
    - the server's Config;
    - fakes through `fx.Supply`.
    - It returns an `Env` serving the named server's handler, router plus server-level middleware, exactly as httpserver would serve it.
    - No socket is bound.
    - The app starts, and stops when the test ends.
  - **`NewHandler(t, handler, opts...)`** wires a throwaway server around one handler constructor, for a test of a single handler without its package's module.
  - **`Env.Do(t, method, path, body, opts...)`** sends a request, carrying the server's client IP resolver as httpserver does. A `string`, `[]byte` or `io.Reader` body goes as it is. Any other body is encoded through the app's own codecs, with `Content-Type` taken from the first codec that can encode it. `Accept` is left to the server's default unless set.
  - **`Env.Decode(t, rec, target)`** decodes a response by its `Content-Type` through the same codecs.
  - **`Env.Problem(t, rec)`** checks a response is `application/problem+json` and decodes it into an `httpproblem.Details`.
  - **`Env.ValidationErrors(t, rec)`** returns a 422 problem's `errors` member as `[]httpvalidation.FieldError`.
  - **Request options:** `WithHeader`, `WithCookie`, `WithAccept`, `WithContentType` and `WithRemoteAddr`.
  - **Auth isn't built in:** a service passes its own fake gate or middleware as fx options.
- `http/httpproblem` gains `Details.UnmarshalJSON`, the inverse of `MarshalJSON`: the defined members into their fields and every other member into `Extensions`. Besides the harness, an httprestclient caller can then decode a problem body into a `Details` without writing its own struct.
- **Left out:**
  - binding a real server and going over the network, which belongs in an app's integration tests;
  - auth stubs;
  - asserting that an httpopenapi document matches what handlers bind;
  - wiring the harness into the create-go-project scaffold, which is a follow-up.
- The root README gains a Modules row, and `go.work` registers the module.

## Capabilities

### New Capabilities

- `httproutertest` (specced because handler tests across services depend on its wiring and decoding rules, the constitution's test for speccing a `testing/<module>test` package):
  - serving a named server's production handler in-process, from the app's own modules, and a throwaway server around one handler;
  - requests whose bodies are encoded through the app's codecs;
  - decoding responses, problems and validation entries;
  - the request options;
  - the app's lifecycle across a test;
  - failing the test on wiring mistakes.

### Modified Capabilities

- `httpproblem`: a problem body can be decoded back into `Details`, the inverse of how it's encoded.

## Impact

- **`testing/httproutertest` (new module):** all of its exported API is new.
  - **Exposure shape:** plain functions (`New`, `NewHandler`) returning an `Env` with request and decode methods, plus request options.
  - **No `Module`, `Config` or runner:** as a `testing/<module>test` package, it isn't wired into an app.
  - **Dependencies:** it imports httpserver (with its clientip package), httprouter, httpnegotiation, httpproblem and httpvalidation's core packages, fx and testify, all already in the module graph. Neither its code nor its own tests import httpopenapi or any `protobuf` subpackage; they test codec behaviour with a small test codec. A consuming test brings those through its own options. httpopenapi's tests can adopt the harness later, without a cycle.
- **`http/httpproblem`:** exported API grows by `Details.UnmarshalJSON`; encoding is unchanged. Minor bump.
- **Other modules:** none touched.
- **Docs and repo files:** `README.md` (a Modules row), `go.work` (`use ./testing/httproutertest`). httprouter's README gains a Test Helpers section pointing at the harness, as the constitution asks when a `testing/<module>test` exists, which is a patch bump of httprouter.
- **Release:** two pull requests in dependency order. The first adds `Details.UnmarshalJSON`, and merging publishes httpproblem's minor. The second adds `testing/httproutertest`, requiring that release, with httprouter's README section.
