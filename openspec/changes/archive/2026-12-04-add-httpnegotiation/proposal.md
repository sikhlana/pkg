## Why

httprouter binds request bodies through Echo's `DefaultBinder` and responds with `c.JSON`, and httprestclient sends and decodes JSON alone, so services can't talk protobuf to each other and a router never looks at the `Accept` header. The earlier library's `http/negotiation` solved the server half, wired per server and importing the router. This change adds `http/httpnegotiation`: codecs shared by both HTTP layers, response negotiation on `Accept`, and protobuf as an opt-in module that, listed once, reaches every router and every REST client in the app.

## What Changes

- New module `http/httpnegotiation` (`github.com/sikhlana/pkg/http/httpnegotiation`), starting at 0.1.0:
  - **Core package (std + `github.com/elnormous/contenttype`).** Framework-neutral codecs that decode from an `io.Reader` and encode to an `io.Writer`, so Echo and resty can both use them. A built-in JSON codec on `encoding/json`, the default response type. A built-in text binder that copies a `text/*` body into a struct's `body`-tagged field, and leaves the body to the caller's own binding for a struct without one. A negotiator that picks a response encoder from the `Accept` header among the encoders able to encode the value, JSON when `Accept` is absent or a wildcard. `Respond`, which negotiates through the negotiator on the request's context and falls back to the built-in codecs without one. Sentinels for a malformed body (400), an unsupported body (415) and nothing acceptable (406), each carrying its status so Echo's problem handler renders it.
  - **`httpnegotiation/protobuf` (`google.golang.org/protobuf`).** A codec binding `application/x-protobuf`, `application/protobuf` and `application/vnd.google.protobuf`, merging into the target, and encoding `application/x-protobuf`, and a `Module` that adds it to the codec group.
  - The codec group, its `ProvideCodec` helper and its collector, so any codec, the protobuf one or an app's own, plugs into every router and REST client.
- `http/httprouter`: the Provider takes the codec group. Every router binds request bodies claimed by a codec (JSON, protobuf when listed) or by the text binder, with path and query values as Echo binds them, and passes any other request, urlencoded, multipart and XML included, whole to Echo's `DefaultBinder` as today. Every router puts its negotiator on the request context for `httpnegotiation.Respond`.
- **BREAKING** `http/httprestclient`: `NewProvider()` becomes `NewProvider(ProviderParams)`, taking the codec group. Every REST client encodes and decodes with the codecs, sends a protobuf `Accept` when the request's result is a protobuf message and protobuf is listed, and no Accept otherwise, as before, and sends a protobuf message body as protobuf when the caller sets no `Content-Type`.
- Left out: a text response encoder (responses negotiate JSON and protobuf only), urlencoded and multipart on the client (front-end traffic only), negotiated error bodies (problems stay `application/problem+json`), `encoding/json/v2` (still behind `GOEXPERIMENT=jsonv2`), protojson (the app's protobuf messages implement `json.Marshaler` and `json.Unmarshaler`), and per-server codec sets.

## Capabilities

### New Capabilities

- `httpnegotiation`: request bodies decoded by the codec claiming their `Content-Type`; the built-in text binder, for targets with a `body` field; protobuf decoding that merges into the target; responses encoded by `Accept` negotiation with q-values and wildcards, JSON by default, limited to encoders able to encode the value; 400, 415 and 406 failures carrying their status; the protobuf codec and its opt-in module; codecs plugged in once for the whole app.

### Modified Capabilities

- `httprouter`: routers bind claimed bodies through the app's codecs and hand every other request to Echo's `DefaultBinder` unchanged, `text/xml` included, and carry their negotiator on each request's context.
- `httprestclient`: REST clients encode and decode through the app's codecs and choose `Accept` and `Content-Type` from the request's result and body; the Provider takes its codecs as a dependency.

## Impact

- **`http/httpnegotiation` (new module):** all of its exported API is new. Exposure shape: plain functions and stateless codecs, plus an fx group (`httpnegotiation:codec`) with its `ProvideCodec` helper. The core package has no `Module`, no `Config` and no runner; `httpnegotiation/protobuf` has a `Module`, no `Config` and no runner.
- **`http/httprouter`:** exported API grows: `ProviderParams` gains a `Codecs` field. Internals: a Binder and a middleware. Requires `http/httpnegotiation`.
- **`http/httprestclient`:** exported API changes, breaking: `NewProvider` takes the new `ProviderParams`. Internals: codec registration and a request middleware. Requires `http/httpnegotiation`.
- **New dependencies:** `github.com/elnormous/contenttype` (core) and `google.golang.org/protobuf` (`httpnegotiation/protobuf` only).
- **Docs and repo files:** `docs/http.md` (negotiation), `README.md` (a Modules row), `go.work` (`use ./http/httpnegotiation`).
- **Release:** two tiers. httpnegotiation publishes first; httprouter and httprestclient then require its published version.
