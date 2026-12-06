## Why

An httprouter server has no description a client, a code generator or an API browser can read. Writing OpenAPI by hand beside the code drifts the first time a field or route changes. `proto/protoschema` now turns a proto message into the JSON Schema protojson writes, and httpvalidation already knows how a request struct's fields bind and validate, so a server can describe itself from the types its handlers already use: proto messages and Go structs alike.

## What Changes

- New module `http/httpopenapi` (`go.saifmahmud.name/pkg/http/httpopenapi`), starting at 0.1.0. It's a layer over httprouter that documents the routes a server serves as an OpenAPI 3.1 document, served on that server's own router:
  - **`ProvideServer(name, config, docConfig, handlers...)`** stands in for `httprouter.ProvideServer`. It provides the server's `*Document` to that server's handlers only, and mounts the document handler on its router. httprouter is unchanged.
  - **Recording routes:** a handler injects the `*Document` and registers through `Document.On(g)`, a recording group with Echo's registration methods, `Use` and `Group`. Route options describe each route:
    - `Accepts[T]` and `Responds[T](status)` for any type: a struct's schema comes from its `json` fields, `validate` tags and `description` tags.
    - `RespondsEmpty(status)`, and `Summary`, `Description`, `OperationID` and `Tags`, the last also as a group default.
  - **Proto messages are plugged in.** The subpackage `http/httpopenapi/protobuf` describes a proto message by its protojson schema through protoschema, with `.proto` comments as descriptions when given a descriptor set that kept its source info. Without it, a route using a proto message fails startup with a message saying to plug it in. This mirrors httpnegotiation's and httpvalidation's `protobuf` subpackages, so an app without protos doesn't build protobuf, protovalidate or invopop.
  - **Parameters** come from the path template, typed and constrained by an accepted struct's `param`, `query` and `header` fields, embedded untagged structs included, such as httppagination's `OffsetQuery`.
  - **Every route OpenAPI can represent is listed.** One registered without the recording group gets its method, path and path parameters only. Match-any routes (such as an `httprouter.Mount`), other methods and not-found routes are left out.
  - **Errors are documented from the code:**
    - every operation gets a `default` `application/problem+json` response in httpproblem's shape;
    - an operation accepting a type gets a 422 validation problem, with httpvalidation's field entries.
  - **Media types come from the app's codecs:** a body lists each media type a codec claims that can decode (request) or encode (response) the type.
  - **Validate tags with no JSON Schema counterpart** (cross-field, conditional, custom rules) are left out.
  - **One `Spec` per server:** `docConfig` is a constructor returning a `Spec`, as `httpserver.ProvideServer` takes one returning an `httpserver.Spec`. It holds:
    - the operator `Config`: an optional `server_urls`, where empty means no `servers` block;
    - the developer settings: the document's path (default `/openapi.json`), middleware on the document route only, title, version and description.
  - **Without fx:** `New(Params)` builds a `*Document` for a router built by hand.
  - **The document is built once.** Schemas are built as routes are recorded, so a type that can't be described fails startup. The route list is read once, on the first request.
- `http/httpvalidation` exports the rule that names a struct field and says where its value comes from (`json`, `param`, `query`, `form`, `header`). Validation entries and httpopenapi's parameters then name a field the same way.
- **Left out:**
  - security schemes, for a later `httpauth` package to plug in;
  - response headers, such as httppagination's `Link` and `Pagination-*`;
  - serving one router's document from another router;
  - a documentation UI;
  - a handler test harness, which is its own change.
- The root README gains a Modules row, and `go.work` registers the module.

## Capabilities

### New Capabilities

- `httpopenapi`: serving an OpenAPI 3.1 document of a server's routes on its own router, covering:
  - wiring per server, and recording routes with their options;
  - request and response schemas from structs, and from proto messages when the protobuf subpackage is plugged in;
  - parameters from the path and from struct tags;
  - listing routes registered without the recording group;
  - the default problem and 422 validation responses;
  - media types from the codecs;
  - the per-server `Spec` of operator server URLs and developer settings;
  - building once, and failing startup on a type it can't describe.

### Modified Capabilities

- `httpvalidation`: a struct field's binding name and location, as validation entries use them, can be read by other modules.

## Impact

- **`http/httpopenapi` (new module):** all of its exported API is new.
  - **Exposure shape:** a named-instance helper, `ProvideServer`, like httprouter's. It provides a per-server `*Document`, also constructible with `New(Params)`, plus a recording group, route options and a `Spec` type. A schema-source group (`httpopenapi:schema`) lets a subpackage describe types the core can't.
  - **No `Module` in the core:** nothing app-wide is provided; every value is per server.
  - **`http/httpopenapi/protobuf`:** a `Module` joining the schema-source group, plus a developer-wiring pair (`AsDescriptors`, `WithDescriptors`) for the descriptor set.
  - **Config:** a `Config` (`server_urls`) inside the `Spec` that `ProvideServer`'s `docConfig` constructor returns.
  - **No runner.**
  - **Layering:** it imports httprouter, as httprouter imports httpserver: a layer over a sibling.
- **`http/httpvalidation`:** exported API grows by the binding lookup; validation behaviour doesn't change. Minor bump.
- **`http/httprouter`:** not touched. A server documented through httpopenapi is still built by `httprouter.ProvideServer`.
- **New dependencies:**
  - `github.com/getkin/kin-openapi` for the document model and struct reflection (`openapi3gen`);
  - `go.saifmahmud.name/pkg/proto/protoschema` v0.1.0, already published, in the `protobuf` subpackage only;
  - in-repo `http/httprouter`, `http/httpnegotiation`, `http/httpproblem` and `http/httpvalidation`;
  - Echo v5 and fx, already used by httprouter.
- **Docs and repo files:** `README.md` (a Modules row), `go.work` (`use ./http/httpopenapi`), a new `docs/openapi.md` at archive.
- **Release:** two pull requests in dependency order. The first exports httpvalidation's binding lookup, and merging publishes its minor. The second adds `http/httpopenapi`, requiring that release.
