# Design

## Context

See proposal.md for why. The constraints that shape the approach:

- **Routes are registered inside `httprouter.Handler.Register(g *echo.Group)`**, on an unprefixed group of the handler's own (`http/httprouter/provider.go`).
- **Echo v5 routes carry no metadata.** `echo.Route` has a method, path, name, handler and middleware only. A `Group`'s router is an unexported field with no accessor, so a group can't say which router it belongs to.
- **`httprouter.ProvideServer` keeps the router to itself.** It puts the `*echo.Echo` straight into an `httpserver.Spec`, and provides each server's handlers with `fx.Private` inside that server's module. One handler constructor listed for two servers builds an instance for each.
- **fx makes a module's private values visible to the modules it contains** (`fx.Private`, fx v1.24.0 `provide.go`).
- **No package-level mutable state** (constitution). Anything per router must arrive through fx.
- **Proto and struct handling live in different places today.** `proto/protoschema` describes proto messages. httpvalidation names struct fields by their binding tag (`struct.go`'s `binding`). `httpnegotiation.Codec` reports `MediaTypes`, `CanDecode` and `CanEncode`. httpproblem renders every router's errors as `httpproblem.Details`.
- **Coordination:** the in-flight `add-httprouter-pagination` adds an `httprouter/pagination` subpackage and leaves the root `httprouter` API alone, so the two changes don't overlap.

## Goals / Non-Goals

**Goals:**
- A server describes itself from the types its handlers use, with handlers staying ordinary Echo code.
- Nothing app-wide, no change to httprouter, and no protobuf in the build of an app that doesn't use it.

**Non-Goals:**
- Serving one router's document from another router. It would need httprouter to expose its routers, or an app-wide registry.
- Typed handlers that bind, validate and respond from a function signature.
- Security schemes. A later `httpauth` package plugs them in; no hook is built ahead of it.
- Response headers, a documentation UI, and the handler test harness.

## Decisions

### 1. A per-server document, provided privately by wrapping `ProvideServer`

`httpopenapi.ProvideServer(name, config, docConfig, handlers...)` returns an `fx.Module("httpopenapi", ...)` holding:
- `fx.Provide(fx.Private, ...)` of the server's `*Document`, built by `New` from `docConfig`'s `Spec` (Decision 7), the app's codecs, the schema sources and the optional logger;
- `httprouter.ProvideServer(name, config, handlers..., documentHandler)`.

httprouter's server module is inside httpopenapi's, so every handler constructor of that server can take the `*Document`, and only that server's handlers can. A handler listed on two documented servers gets each server's document, because each server builds its own instance. A handler taking `*Document` on a plain `httprouter.ProvideServer` fails startup with fx's missing-dependency error, which is the loud failure the spec asks for. The signature mirrors httprouter's, so a server becomes documented by changing the package name and adding `docConfig`.

Alternatives:
- **An app-wide registry keyed by route name, plus an httprouter hook passing each built router to observers.** It would allow serving from any router, but adds an httprouter change, an app-wide value and a route-name side channel, all for the non-goal above.
- **A collector per router, injected by a name tag.** A handler on two servers would have to pick one name.
- **Routes declared as data by the handler.** Loses `g.Use` and nested-group scoping.
- **Typed handlers.** Would remove drift between a declared type and the type a handler really binds, but turns httpopenapi into a framework inside Echo.

### 2. The recording group records by Echo's own route identity

`Document.On(g, opts...)` returns a `*Group` with Echo's registration methods for OpenAPI's methods (`GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, `OPTIONS`, `TRACE`, and `Add`, which panics on any other method), plus `Use` and `Group`. Each registration calls the wrapped group, takes the `echo.RouteInfo` it returns, and records the annotations under that info's method and full path. Echo writes the full path, every group prefix included, so a recording group made with `On(g.Group("/v1"))` gets the prefix right without tracking it. httprouter's router rejects a second route with the same method and path, so method plus path is a unique key within one router.

Group options (tags) apply to every route the group registers. A nested `Group` inherits them. `Tags` returns an exported `TagsOption`, which is both a route option and a group option. Since the registration methods take route options as their variadic, Echo's per-route middleware arguments arrive through a `Middleware(m ...echo.MiddlewareFunc)` route option, so a recorded route is registered "middleware included".

### 3. Schemas are built at record time; the route list is read on first request

Recording a route resolves its types' schemas into the document's components at once, inside `Register`. A type that can't be described panics with the route's method and path: one whose schema comes back nil (`openapi3gen` returns `nil, nil` for funcs and channels, so a nil schema counts as undescribable), a component-name clash, or a duplicate explicit operation id. httprouter's Provider recovers a panic during registration into `ErrRouteRegistration` and fails startup, naming the server. A bad type is therefore caught at startup, not on the first request.

The document handler builds the final document once (`sync.Once`), on its first request:
- it takes the router's routes from `c.Echo().Router().Routes()`, keeping only representable ones (Decision 8) and leaving out its own path;
- it merges each route with its recorded operation, or lists it bare;
- it fails, with `ErrConflictingPaths` naming both routes, when two routes' paths differ only in their parameters' names (`GET /r/:id` and `DELETE /r/:rid`, which Echo accepts but OpenAPI can't tell apart);
- it marshals the document, and keeps the bytes and an `ETag` (a quoted hash of them).

Every route exists by then, because the router is fully built before the server serves. A failure, a marshal failure or conflicting paths, is kept: it's logged once through the optional `*slog.Logger`, and every request gets a 500 problem for the life of the process. The only way to get there is a bug, and retrying would only repeat it.

### 4. Struct schemas: kin-openapi's `openapi3gen`, adapted in three hooks

kin-openapi is the document model (`openapi3.T`), and its `openapi3gen` reflects Go types into `openapi3.Schema`. Its defaults are OpenAPI 3.0-shaped and type-level, so the generator is configured through three hooks, each with one job:

- **Field selection and names:**
  - `UseAllExportedFields()`, since by default `openapi3gen` skips fields without a `json` tag;
  - `CreateFieldNameGenerator` applying encoding/json's rule: the `json` tag's name, else the Go name. This also stops `openapi3gen` from reading a `yaml` tag, and matches httpvalidation's rule for body fields.
- **Component names:** `CreateTypeNameGenerator` returns the full proto name for a type a schema source describes (Decision 10), and `<package>.<Type>` for any other named struct (`sites.CreateSiteRequest`). `<package>` is the package's name, from reflect's `String`, not its import path's last element, followed by the major-version element its path ends in, if any (`/vN` with N at least 2, or gopkg.in's `.vN`), so v1 and v2 of an API sit side by side, deterministically and whatever the order routes register in: `example.com/sites.Site` is `sites.Site` and `example.com/sites/v2.Site` is `sites.v2.Site`. A generic instance is a component too (`ExportGenerics`), its type arguments joined to its name by `_`, each qualified by the name its package conventionally has (reflect gives a type argument's import path, not its package's name: the path's last element, or the one before a `/vN` element), with the same major-version element, and every other character a component name can't hold written `_`: `Page[example.com/sites/v2.Site]` is `<package>.Page_sites.v2.Site`, and `Page[gopkg.in/yaml.v3.Node]` is `<package>.Page_yaml.v3.Node`. A type that encodes itself gets an internal name openapi3gen can register, as it does a recursive type, that every reference to it is inlined from, so the name never reaches the document and never touches openapi3gen's handling of unnamed structs. Two types under one name fail startup naming both and the routes that reached them, since two function-local types of one name in one package can't be told apart otherwise. `openapi3gen`'s own component registration then produces the single component for each, a proto message included, so no proto type appears twice.
- **The customiser, called once per type occurrence, does only per-type work:**
  - for a described proto type, it replaces the whole schema with the body from `Describe`, so the generated Go struct's walk is discarded, and merges the other components `Describe` returns, with the clash check. A name already registered for the same type, such as `acme.v1.Address`, which both `openapi3gen` and Site's `Describe` produce, is the expected duplicate. Only two different types under one name fail;
  - for a proto type no source describes, it records the not-plugged-in failure;
  - in the call for a struct type, it walks that struct's fields and applies each field's `validate` and `description` tags to that field's property in `schema.Properties`. Rules before `dive` go on the container; rules after it go on `Items`, or on `AdditionalProperties` (with `keys`/`endkeys` for property names). Doing this per field, not per call, matters because `openapi3gen` hands a slice's or map's element the enclosing field's tag. Per call, `Tags []string validate:"max=10"` would also put `maxLength: 10` on every item, and a description would repeat on each element.

**A type that encodes itself is described by what encoding/json writes,** not by its Go fields: a `json.Marshaler` (value or pointer receiver) is an open schema `{}`, since its shape can't be known by reflection and an open schema undersells rather than misstates; otherwise an `encoding.TextMarshaler`, such as `netip.Addr` or `uuid.UUID`, is a string. `MarshalJSON` wins over `MarshalText` when a type has both, as it does in encoding/json, so a nullable text type such as `null.String` is open rather than a string that forbids null. `time.Time`, proto messages and types a schema source describes keep their own descriptions. Such a type is inlined, never a component.

**Pointer body fields follow one rule in both directions,** so a component reached from a request and from a response has one shape, whichever registers first. `openapi3gen` marks every non-root pointer `Nullable`, which OpenAPI 3.1 doesn't have, so the flag is replaced:
- **Without `omitempty` or `omitzero`:** the field is `type: [T, "null"]`, and optional unless `required`. encoding/json writes a nil pointer as `null`. In a request, Echo's JSON binding sets the pointer to nil for a `null`, the same as for an absent field, so allowing it is harmless.
- **With either option:** the field is optional, without `null`.
- **Slices and maps, `[]byte` included,** follow the same rule, since encoding/json writes a nil one as `null` too.
- **An enum** on a field that allows `null` lists `null` as well, so the field's zero value validates.
- **Parameters:** they aren't components, and a query string has no null, so they keep plain `T`.

Exclusive bounds use 3.1's numeric `exclusiveMinimum` and `exclusiveMaximum`.

**A type used both ways can't share a component:**
- an accepted struct with `param`, `query`, `header` or `form` fields has those fields excluded from its body: the struct goes through the shared generator like any type, and the body is a copy of its component schema without the properties of its own binding fields and those of the untagged structs embedded in it. Nested types keep every json field, since their components are shared, and a recursive struct's self-reference resolves to its full component;
- `openapi3gen` returns the first-registered component for a name it has seen, so a struct used as a request and as a response would get whichever shape came first;
- so the body schema of an accepted struct that has binding fields is inlined in the operation, never registered as a component;
- an accepted struct without binding fields, and every response type, is a component as usual.

kin-openapi beats hand-written code because the OpenAPI 3.1 model and Go type reflection (embedded structs, pointers, maps, slices, cycles) are solved, fiddly problems with a maintained library. It's pre-1.0, so no kin type appears in httpopenapi's exported API: route options, `Spec` and `SchemaSource` use httpopenapi's own types and `encoding/json` values, so a kin upgrade can't break a consumer's code.

**The cost of these adaptations:** a proto message's generated Go struct is walked before its schema is replaced, which is wasted work that must not fail. Task 2.6 includes a spike that walks generated messages with oneofs and recursion through `openapi3gen` with a stub source describing them, so it tests the walk, not the check. If the adaptations or the walk prove brittle, the fallback is invopop's `Reflector`: its `Mapper` runs before the walk, it includes untagged fields, and it emits draft 2020-12 directly. That would add invopop to the core's dependencies, a decision to bring back rather than take silently.

### 5. go-playground tags are parsed with a small tokeniser

go-playground/validator doesn't export its parsed tags. httpopenapi reads its documented grammar itself:
- `,` separates rules, with `0x2C` standing for a literal comma;
- `|` separates alternatives;
- `dive` moves to the element, and `keys`/`endkeys` bracket map-key rules;
- `=` separates a rule from its parameter;
- `required` adds the field to its parent's required list unless `omitempty` or `omitzero` comes first, or `omitnil` does on a field that can be nil (a pointer, slice, map, interface, channel or func), since `omitnil` skips only a nil value;
- in `oneof`, values are separated by spaces, and a value in single quotes is kept whole (`oneof='a b' c`).

`datetime` maps only for the RFC 3339 layout (`date-time`) and `2006-01-02` (`date`). A bound without a parameter (`gt` on a `time.Time`, meaning after now) has no schema form and is skipped.

Alternatives (`a|b`) are left out whole, since a schema can't say "one of these rules" without `anyOf`. A rule outside the mapping is skipped, never an error, so a custom rule or a cross-field rule can't break the document. The tokeniser is about 60 lines over a fixed grammar, and no maintained library exposes go-playground's parse.

**Rules after `omitempty` or `omitzero` admit the zero value,** when no rule comes before it, since go-playground skips only the rules after it; `omitnil` never does, as a string or number is never nil. On a string or number field, the validator skips them for the zero value and encoding/json writes it, so the keywords stay and the zero value is admitted too: added to the enum when there is one, otherwise as `anyOf: [{const: zero}, constrained]`, with the description outside. A pointer, slice or map's zero value is `null`, which the null rule (Decision 4) already admits, since `minItems` and the like constrain arrays only. A `[]byte` field is its own kind: openapi3gen describes it as a base64 string, whose length isn't the byte count the validator measures, so no length rule maps for it.

**A number or boolean with the json `string` option** is read and written quoted, so its property is a string, keeping its format (`int64`), with no validate keywords, since none of the numeric ones holds on a string.

### 6. Parameters come from the path template and the accepted struct

Every `:name` in a route's path is a required path parameter, a string by default. When the route accepts a struct, the struct's fields are walked, embedded untagged structs flattened as Echo's binder flattens them. Each field bound from `param`, `query` or `header` is named and placed by `httpvalidation.Binding`, the newly exported lookup, so a parameter is named exactly as a validation entry for it would be. Its schema, validate keywords and description come from the same customiser as body fields, and requiredness from its `required` tag. A `param` field refines the path parameter of the same name. httpopenapi reads the `param`, `query` and `header` tags itself, in that order, so a field carrying one is that parameter, and left out of the body, even when it also has a `json` tag, since Echo's binder fills it from there too; `Binding` takes the `json` tag first and would class such a field as body. Any other field is placed by `Binding`. When an embedded struct and the struct embedding it, or two embedded structs, bind one name from one place, encoding/json's dominance rule picks the field, as Echo's binder does: the shallowest wins, and of equally shallow ones a tagged field beats an untagged one, or none survives. The body's properties follow the same rule by json name, so a property carries only the winning field's schema and rules, and one that openapi3gen generated last from a hidden field is generated again from the winner.

The tags are the documentation, whatever the method. httprouter's `c.Bind` binds query values only on `GET`, `DELETE` and `HEAD` (and `QUERY`), and never binds headers (`http/httprouter/negotiation.go`). A handler that tags a query field on a `POST`, or any header field, binds it itself with `echo.BindQueryParams` or `echo.BindHeaders`, and tagging it states that it does. Documenting only what `c.Bind` binds would hide parameters such handlers really read. The README says so. `form` fields belong to a form body, which the document doesn't describe, so they appear nowhere; the README says that too.

Exporting httpvalidation's lookup, rather than copying its tag table, keeps the "which tag names a field" rule in one place (the constitution's one source of truth per shape).

### 7. Operator config and developer settings arrive as one `Spec`

`docConfig` is a constructor returning a `Spec`, as `httpserver.ProvideServer` takes a constructor returning an `httpserver.Spec`:
- **`Config Config`** is the operator part: `ServerURLs []string`, tagged `mapstructure:"server_urls"` and `validate:"dive,url"`. The public address differs per environment, so it comes from configloader like any Config.
- **`Path`, `Middleware`, `Title`, `Version` and `Description`** are the developer part, filled in by the constructor's own code.
- **Defaults:** a zero `Path` means `DefaultPath` (`/openapi.json`), and a zero `Version` means `DefaultVersion` (`0.0.0`), through unexported resolvers on `Spec`. A zero `Title` means the server's name. These follow the constitution's `Default*`-constant rule.
- **Nil:** passing `nil` as `docConfig` means a zero `Spec`.

A setting can only be given for a server through that server's own `ProvideServer` call, so no setting can name an undocumented server. That removes the need for an unknown-server check, name-tag helpers and an invoke. Per-name `With...(name, ...)` pairs were the first design and were dropped for this reason: fx can't list which name-tagged values were supplied, and the core has no `Module` to run a check from.

### 8. Representable routes, bare routes, operation ids and the problem responses

- **Representable routes:** OpenAPI 3.1 path items have fields for `get`, `put`, `post`, `delete`, `options`, `head`, `patch` and `trace` only, and can't template a match-any `*`. So:
  - the document leaves out Echo's `RouteAny` routes (`echo_route_any`, which `httprouter.Mount` and `Any` register);
  - it leaves out not-found routes (`echo_route_not_found`), paths containing `*` (static files), and methods such as `CONNECT` and `QUERY`;
  - recording such a route through the recording group panics at record time instead.
- **Bare routes:** a route without a recorded operation gets its path parameters and the `default` problem response only. OpenAPI requires at least one response, and the problem response is the one thing every route is known to return.
- **Operation ids:**
  - A missing operation id is derived as the lowercase method followed by the path's segments, joined with `_`, braces dropped (`get_sites_id`).
  - A derived id that collides gets a numeric suffix.
  - Two routes with the same explicit id fail at record time, naming both.
- **The problem schema is written by hand, not reflected.** `httpproblem.Details` has no `json` tags and encodes through its own `MarshalJSON`, so reflection would name its members `Type`, `Title` and so on. The component lists `type`, `code`, `detail` and `instance` as optional strings, `title` (required string) and `status` (required integer), with `additionalProperties: true`, since extension members and extractors' members sit at the top level. A test encodes a real `Details` with every member and an extension, and validates it against the component, so the hand-written schema can't drift from the encoding.
- **The validation problem** extends it with `code` fixed to `validation_failed` and `errors` as an array of `httpvalidation.FieldError`, reflected through its `json` tags, with `in` and `rule` required.
- **Both are components:** `Problem` and `ValidationProblem`. A route's own response for a status replaces the generated one.

### 9. Media types from the codecs

`New` takes the app's codec group (`httpnegotiation.CodecGroup`), the same codecs every router uses. A route type `T` is normalised first: pointers removed, then `reflect.New` of the element. That gives the pointer form a proto codec needs, whether the route said `Responds[*acmev1.Site]` or `Responds[acmev1.Site]`, and the same value is offered to `CanDecode` and to `CanEncode`. Then:
- a request lists the exact media types claimed by each codec that can decode `T`;
- a response lists those of each codec that can encode `T` and writes a content type, skipping decode-only codecs, whose `ContentType()` is empty.

Wildcard claims are skipped, and each media type is listed once. What the document says is then what the router negotiates. An app without httpnegotiation's protobuf module gets no protobuf media types, without httpopenapi knowing why.

### 10. Proto support is a subpackage that joins a schema-source group

The core defines three types:
- `SchemaSource` has one method, `ForDocument() Describer`, called once per `Document`;
- `Describer` has `Describes(t reflect.Type) (name string, ok bool)`, which gives the component name, a proto message's full name, and `Describe(t reflect.Type) (Schema, error)`;
- `Schema` is httpopenapi's struct of `json.RawMessage` values: the type's schema body and the further components it references, keyed by name.

JSON keeps kin types out of the exported API (Decision 4), and it's also how protoschema's output reaches kin. The core collects sources from the group `httpopenapi:schema` (`SchemaGroup`, with `ProvideSchemaSource`).

`http/httpopenapi/protobuf`:
- **Module:** its `fx.Module("httpopenapi/protobuf")` adds one source, following httpnegotiation's and httpvalidation's subpackages.
- **Builder per document:** the source keeps no protoschema `Builder` of its own. Its `ForDocument` returns a `Describer` holding a fresh `Builder`, since a protoschema `Builder` accumulates definitions and isn't safe for concurrent use. One server's components therefore never leak into another's document, and two servers building at startup don't share a builder.
- **Settings:** every enum value is listed (OmitEnumZero off), with a `RefPrefix` of `#/components/schemas/`.
- **Comments:** its `AsDescriptors`/`WithDescriptors` pair supplies the optional `*protoregistry.Files`, under the name tag `name:"httpopenapi/protobuf:descriptors"`.

Without the subpackage, the core recognises a proto message by its `ProtoReflect` method through reflection, without importing protobuf, and fails startup with a message naming the route and the subpackage. That's better than describing a proto struct's internal Go fields.

**Nested messages need JSON methods.** httpnegotiation's protojson codec claims only a top-level `proto.Message`. A message nested in a non-proto value (a slice element, a map value or a Go struct field) is encoded by encoding/json, with snake_case json tags, enum numbers and `{seconds, nanos}` timestamps, unless its type has its own `MarshalJSON`/`UnmarshalJSON`, as a JSON plugin generates. So a nested message is documented in protojson's shape only when its type implements `json.Marshaler` in a response type and `json.Unmarshaler` in an accepted type. Otherwise recording fails startup with `ErrNestedProtoWithoutJSON`, naming the route and the message and suggesting a proto list message or a JSON-plugin build. The check is a reflective walk of the route type separate from schema generation, since a component is generated once but its direction is per route. A route's own top-level message is unchanged. A type wrapping a generated message to add the JSON methods shares the message's component name, and two proto types under one name aren't a clash.

protoschema returns invopop schemas in draft 2020-12, which OpenAPI 3.1 adopts. They reach kin by JSON round trip. kin's `SchemaRef` marshals only `$ref` and extensions, so a reference carrying a description becomes `allOf: [{$ref}]` with the description beside it (protoschema's design Decision 3 hands this to httpopenapi).

### 11. The document handler, and use without fx

The document is the server's own `httprouter.Handler`. Its `Register` adds `GET <path>` and `HEAD <path>` to the same function, with the `Spec`'s middleware only. Echo answers `HEAD` from a `GET` route only with `RouterConfig.AutoHandleHEAD`, which httprouter leaves off. Both routes are left out of the document. It serves the cached bytes with `Content-Type: application/json` and the `ETag` header, through `http.ServeContent`. `ServeContent` already handles `If-None-Match` lists, weak comparison, `*`, `HEAD` and ranges, so none of that is hand-written. `ProvideServer` appends it to the server's handlers, so the developer never lists it.

Without fx, `New(Params)` returns a `*Document` from a `Spec`, the codecs, the schema sources and a logger, all of them fields of a plain `Params` struct. A developer building a router by hand registers handlers that record through `doc.On(g)`, and passes the document to httprouter's Provider as one more handler. That's the constitution's fx-first, not fx-only rule. The README's Standalone section shows it.

## Risks / Trade-offs

- **A declared type can drift from what a handler really binds** → `Accepts[T]` is a claim. The planned `testing/httproutertest` harness is the place to check it, and typed handlers were rejected for their cost (Decision 1).
- **The document is served on the public router** → the document-route middleware gates it, and a developer who doesn't want it lists `httprouter.ProvideServer` instead.
- **Building on first request means that request is slower** → it's one build per process, small next to startup. Schemas are already built at record time, so it can only fail on a marshal error, which is logged once and answered as a 500 problem for the rest of the process (Decision 3).
- **The document is public unless gated** → serving on the router it describes, gated by developer middleware, with no opt-in flag, is the chosen default. A server that shouldn't publish one isn't wired through httpopenapi.
- **Query and header parameters can be documented that `c.Bind` doesn't bind** → the tag states that the handler binds them (Decision 6), and the README says which methods `c.Bind` covers.
- **Wrapper drift** → `ProvideServer` must keep httprouter's signature. A test pins it by building the same server both ways and comparing the routes, apart from the document route.
- **The go-playground grammar could change** → it has been stable for years. The tokeniser skips what it doesn't understand, so the cost is only a missing keyword.
- **kin-openapi is pre-1.0** → nothing kin appears in the exported API (Decision 4), so an upgrade is internal.
- **Component names `<package>.<Type>` can collide** → caught at startup naming both types, never silently overwritten.

## Migration Plan

New module plus an additive httpvalidation export, so nothing to migrate.
1. A pull request exports httpvalidation's binding lookup, with its spec delta. httpvalidation goes from 0.3.0 to 0.4.0, and merging publishes it.
2. A pull request adds `http/httpopenapi` and `http/httpopenapi/protobuf` at 0.1.0, requiring httpvalidation 0.4.0 and `proto/protoschema` 0.1.0, and archives this change.

## Docs rollup at archive

Decisions 1, 2, 3, 7 and 10 (the per-server private document instead of a registry or hook, route identity from Echo's `RouteInfo`, building at record time, the single `Spec` instead of per-name settings, and the proto subpackage with its reflection check) are cross-module rationale. At archive they moved into a new `docs/openapi.md`, linked from httpopenapi's README.

## Review fixes

- **Part 1, round 1:** `Binding` returns `(string, string, bool)` rather than the named `(name, in string, ok bool)` the tasks gave, because the repo's `nonamedreturns` lint rule bans named returns; its godoc names each value. Its godoc and README row limit the "same as a validation entry" claim to a top-level field that isn't an untagged embedded struct. httpvalidation's protobuf validator uses `InBody` instead of the literal `"body"`. `TestBindingAgreesWithEntries` checks the entry count before indexing. Decision 6 now says httpopenapi reads the `param` tag itself to refine a path parameter.
- **Part 2, decided before review:** the `Middleware` route option and the exported `TagsOption` type are accepted (Decision 2). `ErrInvalidName` is exported as `httprouter.ErrInvalidName`, which `ProvideServer`'s httprouter server already checks, so the name check isn't duplicated. Components are collected by httpopenapi's own walk over the generated schemas, from each component name to its type's generated schema, instead of openapi3gen's `NewSchemaRefForValue`, which drops components without properties and leaves references to them dangling. `Document` keeps its encoder in a field, and `export_test.go`'s `FailEncoding` replaces it, the only way to test the logged-once 500 path. Non-finite bounds and `oneof` values are skipped.
- **Part 2, round 1:** paths are templated as Echo's router parses them, from `RouteInfo.Parameters`: a parameter anywhere in a segment (`/files/v:version`), Echo's inline verbs (`/books/:id\:publish`), escaped colons as literal `:`, and an empty path or one without a leading `/` normalised as Echo does, for recorded and bare routes alike. `query` and `header` tags make a field a parameter beside a `json` tag, as `param` does (Decision 6). Body exclusion applies only at the accepted struct's root and its untagged embedded structs, and the accepted struct goes through the shared generator, so a nested type keeps its binding-tagged fields and a recursive request type builds (Decision 4); this replaces `ExcludeSchemaSentinel` and the separate generator for inline bodies. `Describe` is asked once per type, cached in the document's schemas. The document's handler constructor takes an `fx.In` struct.
- **Part 2, round 2:** nested proto messages need JSON methods (Decision 10, with the spec's proto requirement split into a new "Nested proto messages need JSON methods" requirement and the "Slice of messages" scenario moved to a wrapper type with `MarshalJSON`). Slices and maps follow the pointers' null rule, and an enum on a nullable field lists `null` (Decision 4; a new spec requirement "Fields encoding/json may write as null allow null"). Paths differing only in parameter names fail assembly with `ErrConflictingPaths` (Decision 3, and the spec's assembly requirement). Derived operation ids drop every brace and write `:` as `_`. `Spec.Path` loses a trailing slash, which httprouter removes from requests before routing. A tag given on both a group and its route is listed once.
- **Part 2, round 3:** rules after `omitempty`, `omitnil` or `omitzero` admit a string or number field's zero value (Decision 5; a new spec requirement). A number or boolean with the json `string` option is a string (Decision 5; a new spec requirement). `[]byte` is its own kind, with no length rules mapped (Decision 5; added to the validate requirement's left-out list). `representable` switches over the eight method constants instead of reading a package-level slice.
- **Part 2, round 4:** types that encode themselves are described by what encoding/json writes, `{}` for a `json.Marshaler` and a string for an `encoding.TextMarshaler`, `MarshalJSON` winning as in encoding/json (Decision 4). Generic instances are components, named as Decision 4 says. `ErrComponentClash` names both routes that reached the name, and the README says function-local types need distinct names.
- **Part 2, round 5:** component names are qualified by the package's name, and a generic type argument by its package's conventional name, so two `v2` packages don't clash (Decision 4). The zero value is admitted only when omitempty, omitnil or omitzero comes before every rule, as go-playground skips only the rules after it. `ErrNestedProtoWithoutJSON`, `ErrNotPluggedIn` and `ErrComponentClash`'s detail are noun phrases, with the advice in their godoc and the README; the spec's "Not plugged in" scenario and the nested-message requirement and scenario now say the error matches `ErrNotPluggedIn` and `ErrNestedProtoWithoutJSON` instead of suggesting the remedy.
- **Part 2, round 6:** a type that encodes itself gets an internal name and is inlined from it, so a recursive one no longer registers openapi3gen's empty name and breaks later unnamed structs (Decision 4). `omitnil` counts only on a field that can be nil, for the zero value and for `required` (Decision 5; the spec's "Rules after omitempty admit the zero value" requirement and the validate table's required row narrowed to match). Component names carry their path's major-version element, `sites.v2.Site`, in type arguments too, and a gopkg.in type argument is cut at its last dot after the linker's `%2e` escape is undone (Decision 4). Describers are asked about struct types only. `schemas.schema`, a pass-through, is gone.
- **Part 2, after round 7:** a type a schema source describes is replaced wholesale by its `Describe` body, and is a whole request body, whether or not it's a proto message, so a non-proto `Describer` is asked once per type as its contract says; `ErrNotPluggedIn` stays for a proto message no source describes (Decision 10's `Describer` contract). Fields hidden under another field's name follow encoding/json's dominance rule, for parameters and body properties alike (Decision 6).
- **Branches:** part 1 shipped as #79 from `add-httpopenapi-binding`; part 2 was built on `add-httpopenapi-module`, since the branch name task 2.1 gives was already taken locally.
