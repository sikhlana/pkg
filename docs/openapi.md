# OpenAPI

[http/httpopenapi/README.md](../http/httpopenapi/README.md) says how to document a server's routes. This page says why the module is shaped that way. The full discussion, including the alternatives rejected, is in the add-httpopenapi change's design.md under [openspec/changes](../openspec/changes).

## One document per server, provided privately

`httpopenapi.ProvideServer` wraps `httprouter.ProvideServer` in a module that provides the server's `*Document` with `fx.Private`. fx makes a module's private values visible to the modules it contains, and httprouter's server module is inside it, so every handler of that server can take the document and no other server's handler can. A handler listed for two documented servers is built once per server, so it records into each one's document without knowing which server it's in. A handler taking the document on a server wired through httprouter alone fails startup with fx's missing-dependency error.

Three other shapes were turned down. An app-wide registry with an httprouter hook passing each built router to observers would let one router serve another's document, but costs an httprouter change, app-wide state and a side channel through route names. A collector per router injected by a name tag breaks for a handler listed on two servers, which has to pick one name. Typed handlers that bind, validate and respond from a function signature would stop a declared type drifting from the bound one, but make httpopenapi a framework inside Echo.

The price is that a document is served on the router it describes. Middleware set on the document route gates it, and a server that shouldn't publish one is wired through httprouter alone.

## Echo's route identity is the key

Echo routes carry no metadata, and an `echo.Group` can't say which router it belongs to. The recording group doesn't need either: each registration calls the wrapped group and records the route's description under the method and full path of the `echo.RouteInfo` Echo returns, every group prefix included. httprouter's router rejects a second route with the same method and path, so that pair is a unique key within one router. Routes registered without the recording group are still listed, from the router's own route table, with their method, path and parameters only.

## Schemas fail at startup, the route list on first request

Recording a route builds its types' schemas there and then, inside `Register`. A type that can't be described, two types under one component name, or a duplicate operation id panics, and httprouter's Provider turns a registration panic into `ErrRouteRegistration`, so the mistake fails startup, naming the route. Only the route list waits for the first request, since it's complete only once the router is built. That assembly can fail only on a bug or on paths OpenAPI can't tell apart, so a failure is logged once and kept: retrying would repeat it.

## One Spec per server

A server's document settings arrive as one `Spec`, returned by the constructor `ProvideServer` takes as `docSpec`, as `httpserver.ProvideServer` takes one returning an `httpserver.Spec`. The operator's part, the public server URLs, is its Config; the path, middleware, title, version and description are the developer's, in the `Settings` embedded beside it, the shape every named instance's Spec has. Per-name helpers such as `WithPath(name, ...)` were the first design, and were dropped: fx can't list which name-tagged values were supplied, so a setting naming an undocumented server couldn't be caught. A setting given through the server's own `ProvideServer` call can't name another server.

## Proto messages plug in, and fail loudly without the plug

Proto support lives in the `protobuf` subpackage, which joins a schema-source group the core reads, as httpnegotiation's and httpvalidation's `protobuf` subpackages do, so an app without protos doesn't build protobuf, protovalidate or invopop. Without the subpackage, the core still recognises a proto message by its `ProtoReflect` method, through reflection rather than an import, and fails startup instead of describing the generated struct's Go fields. A message nested in a slice, map or struct field is encoded by encoding/json, not protojson, unless its type has its own JSON methods, so the document describes it in protojson's shape only then, and fails startup otherwise. [docs/proto.md](proto.md) says why the schemas follow protojson's output.
