# http/httpopenapi

Serves an OpenAPI 3.1 document of an [http/httprouter](../httprouter/README.md) server's routes on that server's own router, built from the Go structs, and with the protobuf subpackage the proto messages, its handlers already accept and return, so the description can't drift from the code. [docs/openapi.md](../../docs/openapi.md) says why it's shaped this way.

## Configuration

One Config per documented server, inside the Spec its ProvideServer call's docSpec constructor returns. configloader validates it when it loads it.

| Field | Type | Description |
|-------|------|-------------|
| server_urls | []string | The base URLs the document lists as its servers, in order, each a valid URL. Empty leaves the servers out. |

Upgrading to 0.4.0: the documented 422 ValidationProblem follows http/httpvalidation 0.5.0: each entry describes `path`, an array of strings and non-negative integers, in place of `field`, and has no `message` property, so a client generated from the document reads `path` and translates `rule` and `param`, as [httpvalidation's 0.5.0 note](../httpvalidation/README.md#configuration) says. An app that raised httpvalidation to 0.5.0 on httpopenapi 0.3.0 served an invalid document, `path`'s items carrying a dangling `$ref` to `Segment`; 0.4.0 describes `path` by hand and fixes it.

Upgrading to 0.3.0: ProvideServer's first constructor returns an httprouter.Spec, the router's Config beside its Settings, as httprouter 0.15.0's ProvideServer takes, instead of an httprouter.Config; one still returning the Config fails startup with ErrInvalidBuild, naming the server. The second constructor, docSpec, returns a Spec whose Path, Middleware, Title, Version and Description moved into its embedded Settings, so set them as Spec{Config: c.OpenAPI, Settings: httpopenapi.Settings{Title: ...}}. Server names follow httprouter's rule, lowercase letters, digits, - and _: a name holding a capital or a dot now fails startup with ErrInvalidName. The router keys that leave a documented server's config, such as body_limit and the CORS and CSRF contract keys, are listed in [httprouter 0.15.0's upgrade note](../httprouter/README.md#configuration).

## Exported Members

### httpopenapi

| Name | Description |
|------|-------------|
| ProvideServer | Stands in for httprouter.ProvideServer: provides the same server from the same httprouter.Spec and handlers, and also serves the server's document on its router. Takes a docSpec constructor returning the document's Spec; nil means a zero Spec, and a zero Settings.Title means the server's name. Provides the server's *Document to its handlers only; a handler listed for two documented servers records into each one's, and one taking it on a server not wired through ProvideServer fails startup. The name, the router spec constructor and the handlers go to httprouter.ProvideServer as they are, so it fails startup wherever that would, the same way: an invalid name with ErrInvalidName, a router spec constructor returning anything but an httprouter.Spec with ErrInvalidBuild, naming the server, and every other failure httprouter reports. |
| Document | One router's OpenAPI document. Handlers record routes into it while the router is built, and it serves itself on that router. Serving is safe for concurrent use. |
| Document.On | Returns a recording Group over an Echo group, with group options such as Tags for every route it records. |
| Document.Register | Serves the document for GET and HEAD at the Settings' path, with the Settings' middleware only. Makes the Document an httprouter.Handler; ProvideServer lists it for you. |
| New | Returns an empty Document for a router built by hand. Pass it to the router's Provider as one of its handlers. |
| Params | New's input. |
| Params.Spec | What the document is built from: the operator's Config and the developer's Settings. |
| Params.Codecs | The codecs the router binds and answers through, which the bodies' media types come from. A nil codec is left out. |
| Params.Sources | The schema sources describing types the core can't, such as proto messages. A nil source is left out. |
| Params.Logger | Receives the one record of a document that fails to assemble. Nil discards it. |
| Spec | What one documented server's document is built from: the operator's Config beside the developer's Settings, embedded. |
| Spec.Config | The operator's part, loaded from config. |
| Settings | A documented server's developer settings: where its document is served and what it says about the API. Each zero means its default. |
| Settings.Path | Where the document is served. Empty means DefaultPath. A trailing slash is dropped, since the router removes it from every request before routing. |
| Settings.Middleware | Route middleware on the document's routes only, such as a check that gates the document. |
| Settings.Title | The document's title. Empty means the server's name under ProvideServer; New leaves it empty, which OpenAPI doesn't allow, so set it for a router built by hand. |
| Settings.Version | The API's version. Empty means DefaultVersion. |
| Settings.Description | The document's description, in CommonMark. Empty leaves it out. |
| Config | A documented server's operator settings. |
| DefaultPath | /openapi.json, where the document is served when Settings.Path is empty. |
| DefaultVersion | 0.0.0, the document's version when Settings.Version is empty. |
| Group | Registers routes on the Echo group it wraps, as that group would, and records each one's description. A route that can't be described panics, naming it, which the Provider recovers into httprouter.ErrRouteRegistration. |
| Group.GET, Group.PUT, Group.POST, Group.DELETE, Group.OPTIONS, Group.HEAD, Group.PATCH, Group.TRACE | Register and record a route for that method, described by route options. |
| Group.Add | Registers and records a route for a method. Panics with ErrUnrepresentableRoute for a method OpenAPI has no field for, such as CONNECT or QUERY, or a path with a match-any *. |
| Group.Use | Adds middleware to the routes the group registers afterwards, as echo.Group.Use does. |
| Group.Group | Returns a recording group nested under a prefix, as echo.Group.Group does, starting with this group's tags. |
| RouteOption | Describes a recorded route. A nil option is skipped. |
| GroupOption | Sets a default for every route a Group records. A nil option is skipped. |
| Accepts | Describes the request as a type: a struct's param, query and header fields become parameters and its other fields the body; any other type is the body. Adds the 422 validation problem unless the route describes its own 422. |
| Responds | Describes a response with a status and a body type. Any number of statuses per route. |
| RespondsEmpty | Describes a response with a status and no body, such as a 204. |
| Summary | Sets the operation's summary. |
| Description | Sets the operation's description, in CommonMark. |
| OperationID | Sets the operation's id. Without one, the id is derived from the method and path, such as get_sites_id for GET /sites/:id, unique within the document. Two routes given one id fail startup with ErrDuplicateOperationID. |
| Middleware | Adds route middleware, as the middleware arguments of Echo's registration methods do. |
| Tags | Tags an operation, or, given to Document.On, every operation the group records, before the route's own tags. A tag given twice is listed once. |
| TagsOption | What Tags returns: both a RouteOption and a GroupOption. |
| Guarded | Runs an authentication Guard's middleware on a route, or every route a recording group and the groups nested in it record, and documents its security: the guard's schemes under components.securitySchemes, the operation's security requirement, and a 401 problem unless the route describes its own. A nil guard leaves the option out. |
| GuardedOption | What Guarded returns: both a RouteOption and a GroupOption. |
| Guard | An authentication guard Guarded takes, such as httpauth's Guard: its Echo middleware, its security schemes and whether it's optional. httpopenapi imports nothing of httpauth's. |
| Guard.Middleware | Returns the guard's Echo middleware. |
| Guard.SecuritySchemes | Returns the OpenAPI Security Scheme Objects the guard accepts, as JSON, by component name. |
| Guard.Optional | Reports whether the guard lets a request without credentials through. |
| SchemaGroup | The fx group tag schema sources are plugged in through: group:"httpopenapi:schema". ProvideServer collects it. |
| ProvideSchemaSource | Plugs the schema source a constructor builds from the graph into SchemaGroup. A constructor returning a nil SchemaSource plugs in nothing. |
| SchemaSource | Describes Go types the core can't, such as proto messages. A type its Describer claims, proto message or not, is described wholly by its schema, and is a whole request body. |
| SchemaSource.ForDocument | Returns the Describer one Document uses for its whole life. Called once per Document. |
| Describer | Describes the types it claims for one Document. Used from one goroutine, at startup. |
| Describer.Describes | Reports whether it claims a struct type, and the component name the type is listed under. |
| Describer.Describe | Returns a claimed type's schema. |
| Schema | A described type's JSON Schema, draft 2020-12, as JSON: its own Body and the further Components it references, by name. |
| Schema.Body | The type's own schema, listed as its component. |
| Schema.Components | The further components Body references. A name already listed keeps its first schema. |
| ErrInvalidName | A ProvideServer name that's empty or holds a character other than a lowercase letter, a digit, - or _. It's httprouter.ErrInvalidName. Carries the name. |
| ErrInvalidBuild | A ProvideServer router spec constructor that isn't a func returning an httprouter.Spec, optionally followed by an error, such as one returning the router's Config. Fails startup in every command. It's httprouter.ErrInvalidBuild. Names the server and the types. |
| ErrUnrepresentableRoute | A route recorded through a Group with a method OpenAPI has no field for, or a match-any * path. Carries the method and path. |
| ErrUndescribableType | A route type with no JSON schema, such as a func or a channel, or one that is or reaches a type containing itself through pointers, slices and maps alone, such as type Tree map[string]Tree. A named struct in the cycle makes the type describable, so name an unnamed one. Carries the route and the type. |
| ErrComponentClash | Two different types that would share a component name, such as two function-local types of one name in one package; give them distinct names. Carries the name, both types and the routes that reached them. |
| ErrDuplicateOperationID | One operation id given to two routes. Carries the id and both routes. |
| ErrNestedProtoWithoutJSON | A proto message below a route type's top level, such as a slice element or a struct field, whose type lacks MarshalJSON in a response type or UnmarshalJSON in an accepted type. Use a proto message holding it, such as a list message, or generate JSON methods with a JSON plugin. Carries the route and the message. |
| ErrConflictingPaths | Two routes whose paths differ only in their parameters' names, such as /r/:id and /r/:rid. Fails the document's assembly, which is logged once and answered with a 500 problem. Carries both routes. |
| ErrNotPluggedIn | A proto message reached by a route when no schema source describes it, because httpopenapi/protobuf's Module isn't listed; list it. Carries the route and the type. |
| ErrInvalidSecurityScheme | A security scheme a route's Guarded guard reports whose name falls outside OpenAPI's component-name pattern (letters, digits, the dot, - and _), whose definition isn't a JSON object, or whose definition isn't a valid Security Scheme Object. Carries the scheme and the route. |
| ErrSecuritySchemeClash | Two Guarded guards reporting one security scheme name with definitions that differ as JSON values; member order doesn't count. Carries the scheme and the routes that reached each. |
| ErrUnreachableRoute | A route whose Guarded guards share no security scheme, at least one of them required, so no request can pass them all. Carries the route. |

Every error a route causes, all but ErrConflictingPaths, fails the router's build wrapped in httprouter.ErrRouteRegistration, so the server doesn't start.

### httpopenapi/protobuf

| Name | Description |
|------|-------------|
| Module | Plugs a Source into SchemaGroup, for every documented server in the app, with the descriptor set AsDescriptors or WithDescriptors supplies when there is one. List it once. |
| Source | Describes proto messages: each as a component named by its full proto name, with the protojson schema proto/protoschema builds, every enum value listed. |
| Source.ForDocument | Returns a Describer with a protoschema Builder of its own, so one document's components never reach another's. |
| NewSource | Returns a Source over a descriptor set. |
| Params | NewSource's input. |
| Params.Descriptors | Files built from a descriptor set that kept its source info, whose leading comments become descriptions. Nil, or none in the graph, describes without comments. |
| AsDescriptors | Annotates a *protoregistry.Files, or a constructor returning one, as the descriptor set Module's Source reads: name:"httpopenapi/protobuf:descriptors". Wrap it in fx.Supply or fx.Provide. |
| WithDescriptors | Supplies the descriptor set Module's Source reads. |
| ErrNotMessage | A type given to a Source's Describer that isn't a proto message. httpopenapi never passes one. Carries the type. |

## Usage

A documented server is an httprouter server whose handlers register through a recording group. The document is built from three things:

- **Routes registered through the recording group** carry what their options say: the request and response types, summary, description, operation id and tags.
- **Routes registered any other way** are listed bare: their method, path, path parameters and the default problem response.
- **Routes OpenAPI can't represent are left out:** a match-any route such as an httprouter.Mount, static files, methods OpenAPI has no field for such as CONNECT and QUERY, and not-found routes. Recording one through the recording group fails startup instead.

Every type is described when its route is recorded, so a type that can't be described fails startup rather than the first request. The route list is read once, on the document's first request; every later request gets the same bytes with an ETag, and conditional, HEAD and range requests are answered as net/http answers them for a file.

### Schemas

A struct is described by its JSON shape:

- each property is named by its json tag, or its Go name without one, and json:"-" fields are left out;
- when an embedded struct and the struct embedding it name one property, or one parameter, the shallower field wins, as in encoding/json and Echo's binder; of equally shallow ones a tagged field beats an untagged one, or neither appears;
- a description tag becomes the property's description;
- each named struct is one component, `<package>.<Type>` by the package's name, with the major-version element its import path ends in, so `example.com/sites.Site` is `sites.Site` and `example.com/sites/v2.Site` is `sites.v2.Site`, referenced from every use, a generic instance included, its type arguments joined to its name (`Page[sites.Site]` is `<package>.Page_sites.Site`);
- two types that would share a name fail startup with ErrComponentClash, naming both and the routes that reached them, so give function-local types, such as a `request` struct declared in each handler, distinct names;
- a type that encodes itself is described by what encoding/json writes: one with its own MarshalJSON is an open schema, since reflection can't know its shape, and otherwise one with MarshalText, such as netip.Addr or uuid.UUID, is a string; time.Time and proto messages keep their own descriptions;
- a pointer field is optional unless required;
- a pointer, slice or map field, []byte included, also allows null unless its json tag has omitempty or omitzero, since encoding/json writes a nil one as null, and an enum on such a field lists null too.

An accepted struct's param, query and header fields become parameters named by their tag, whatever the route's method, and an embedded struct without a binding tag counts as the struct's own fields, such as httppagination's OffsetQuery. Its other fields are the request body. A struct with any binding field has its body inlined in the operation, without those fields, so its component keeps every json property wherever else it's used. A param, query or header tag makes a field that parameter even beside a json tag, taken in that order, and a param field refines the path parameter of the same name. Paths are read as Echo reads them: a parameter may sit anywhere in a segment (`/files/v:version` becomes `/files/v{version}`), an escaped colon is a literal colon (`/books/:id\:publish` becomes `/books/{id}:publish`), and an empty path is `/`.

c.Bind binds query values only on GET, DELETE, HEAD and QUERY, and never binds headers (see [httprouter's Binding](../httprouter/README.md#binding)). The tags are documented anyway: a handler that tags a query field on a POST, or any header field, is expected to bind it itself with echo.BindQueryParams or echo.BindHeaders. form fields belong to a form body, which the document doesn't describe, so they appear nowhere.

A body lists each exact media type claimed by an app codec that can decode the accepted type (requests) or encode the response type and writes a content type (responses), so the document says what the router negotiates. Type ranges such as text/* aren't listed.

### Errors

Every operation has a default application/problem+json response, the Problem component, in [httpproblem](../httpproblem/README.md)'s shape. An operation accepting a type also has a 422 ValidationProblem response, carrying code validation_failed and [httpvalidation](../httpvalidation/README.md)'s path entries: path, an array of strings and non-negative integers, in, rule and param. A route's own description of a status takes the generated one's place.

### Validate tags

A field's validate tags become keywords by the field's type. Every other tag, an alternative (a|b), a time bound without a parameter, length rules on a []byte (a base64 string whose length isn't its byte count), cross-field and conditional rules, and an app's custom rules carry nothing and never fail the build.

Rules after omitempty or omitzero, with none before it, keep their keywords, and the schema also admits the field's zero value, which the validator skips and encoding/json writes: a string or number field lists it in its enum, or takes an anyOf of the zero value and the constrained schema; a pointer, slice or map field admits null.

A number or boolean field with the json string option, such as `ID int64 json:"id,string"`, is a string, keeping its format, with no validate keywords, as encoding/json reads and writes it quoted.

| Tag | String | Slice, array or map | Number |
|-----|--------|---------------------|--------|
| required, not after omitempty or omitzero, nor after omitnil on a pointer, slice or map (omitnil skips only nil) | the parent's required list | same | same |
| min, max, len | minLength, maxLength, both for len | minItems, maxItems, or minProperties, maxProperties | minimum, maximum |
| gte, lte | minLength, maxLength | minItems, maxItems | minimum, maximum |
| gt, lt | minLength, maxLength one past the bound | minItems, maxItems one past the bound | exclusiveMinimum, exclusiveMaximum |
| oneof | enum, a quoted value kept whole | not mapped | enum of numbers |
| email, uri, uuid, hostname, ipv4, ipv6 | that format | not mapped | not mapped |
| url | format uri | not mapped | not mapped |
| datetime=2006-01-02T15:04:05Z07:00 | format date-time | not mapped | not mapped |
| datetime=2006-01-02 | format date | not mapped | not mapped |
| dive | not mapped | the following tags apply to elements, and keys to endkeys to map keys | not mapped |

### Security

Give an authentication guard, such as an [httpauth](../httpauth/README.md) guard, to Guarded rather than attaching its middleware, and one declaration both guards and documents the routes. On a recording group, the guard runs on every route the group, and any group nested in it, records:

```go
func (h *SitesHandler) Register(g *echo.Group) {
	g.Use(h.perIP.Middleware(httpratelimit.ByClientIP))

	r := h.doc.On(g, httpopenapi.Tags("sites"), httpopenapi.Guarded(h.api))

	r.GET("/sites", h.list, httpopenapi.Responds[[]Site](http.StatusOK))
	r.Group("/admin", requireAdmin).DELETE("/sites/:id", h.delete,
		httpopenapi.Guarded(h.admins),
		httpopenapi.RespondsEmpty(http.StatusNoContent),
	)
}
```

The group's guard runs through an Echo subgroup of g, which On makes and g never sees, so it runs before everything added after it: middleware the recording group adds with Use, a nested recording group's middleware, here requireAdmin, which finds the principal already on the context, and the routes' own. On a route, Guarded runs where it stands among the route's Middleware options, after the group's guards. Echo group middleware added to g before On, such as the per-IP limiter above, runs before the guard, but middleware added to g after On never reaches the recorded routes: add it before On, or through the recording group's Use. Routes registered on g directly aren't guarded. Unmatched paths still get 404, not 401, since httprouter's groups register no catch-all routes.

Each scheme a guard reports is listed under components.securitySchemes, and a guarded operation documents a 401 problem unless the route describes its own; an optional guard still refuses invalid credentials, so it gets one too. A Guard checks the bearer credential a request sends in its Authorization header, as httpauth's guards do, so every guard on a route checks that one token, and a request passes only when every guard accepts it: the operation's security lists one requirement for each scheme every guard reports, sorted by name, and the empty requirement last when every guard is optional. A guard over keys and a JWT issuer documents [{"jwt.auth": []}, {"key.acme_pat": []}]; adding a route guard over jwt.auth alone narrows the route to [{"jwt.auth": []}]. Combining schemes in one requirement would mean sending both, which one header can't do. Scopes are always empty: authorisation is up to the handlers.

A route whose guards share no scheme, one of them required, can pass no request and fails startup with ErrUnreachableRoute. That's also why a guard reading another header, such as X-Api-Key, doesn't fit: stacked with a bearer guard, it shares no scheme with it. Scheme definitions are checked when their route is recorded: a name outside OpenAPI's pattern, a definition that isn't a JSON object, or one OpenAPI rejects fails with ErrInvalidSecurityScheme, and two different definitions of one name with ErrSecuritySchemeClash, compared as JSON values so member order doesn't count.

A guard's middleware added any other way, with Use, with the Middleware option or through Echo's own registration, runs but documents nothing, so the route is listed without security.

### Not documented yet

Response headers, such as httppagination's Link and Pagination-* headers, aren't documented. The document is served on the router it describes; serving one router's document from another isn't supported.

### Protobuf apps

List httpopenapi/protobuf's Module to describe proto messages. Each message is a component named by its full proto name, such as acme.v1.Site, with its protojson schema as [proto/protoschema](../../proto/protoschema/README.md) builds it, every enum value listed. List httpnegotiation/protobuf's Module too, and the bodies list the protobuf media types. Without httpopenapi/protobuf, a route reaching a proto message fails startup with ErrNotPluggedIn rather than describing the generated Go struct.

A route's own message is encoded through httpnegotiation's protojson codec, but a message nested in anything else, a slice element, a map value or a struct field, is encoded by encoding/json: snake_case names, enum numbers and timestamps as seconds and nanos, unless its type has its own JSON methods. So a nested message is documented only when its type has MarshalJSON, where a route responds with it, and UnmarshalJSON, where a route accepts it, as a JSON plugin generates them; otherwise startup fails with ErrNestedProtoWithoutJSON. Respond with a proto message holding the others instead, such as a list message, or generate JSON methods for them.

Generated messages carry no comments at runtime. To turn leading .proto comments into descriptions, build a descriptor set that keeps its source info into a descriptors package beside the generated code, as protoschema's [Descriptions](../../proto/protoschema/README.md#descriptions) section shows, and supply its files:

```go
fx.Options(
	httpnegotiation.Module, pbcodec.Module, // pbcodec is httpnegotiation/protobuf
	protobuf.Module,                        // httpopenapi/protobuf
	fx.Provide(protobuf.AsDescriptors(descriptors.Files)),
)
```

A field of message type with a comment keeps it beside its reference, as an allOf holding the reference.

### Standalone

Build the Document with New, record routes through it in the handlers' Register, and pass it to the Provider as one more handler:

```go
codecs := []httpnegotiation.Codec{httpnegotiation.JSON{}, httpnegotiation.Text{}}
doc := httpopenapi.New(httpopenapi.Params{
	Spec:   httpopenapi.Spec{Settings: httpopenapi.Settings{Title: "Sites", Version: "1.0.0"}},
	Codecs: codecs,
})

sites := httprouter.RegisterFunc(func(g *echo.Group) {
	doc.On(g, httpopenapi.Tags("sites")).GET("/sites/:id", getSite, httpopenapi.Responds[Site](http.StatusOK))
})

e, err := httprouter.NewProvider(httprouter.ProviderParams{Codecs: codecs})(httprouter.Spec{}, []httprouter.Handler{doc, sites})
if err != nil {
	return err
}
```

### With fx

Swap httprouter.ProvideServer for httpopenapi.ProvideServer and add the docSpec constructor. Handlers take the server's *Document:

```go
package api

// Config is the API server's operator config: its router's, with its document's beside it.
type Config struct {
	httprouter.Config `mapstructure:",squash"`

	OpenAPI httpopenapi.Config `mapstructure:"openapi"`
}

var Module = fx.Module("api",
	httpopenapi.ProvideServer("api",
		func(c Config) httprouter.Spec {
			return httprouter.Spec{Config: c.Config, Settings: httprouter.Settings{BodyLimit: 64 * configsize.KiB}}
		},
		func(c Config) httpopenapi.Spec {
			return httpopenapi.Spec{
				Config:   c.OpenAPI,
				Settings: httpopenapi.Settings{Title: "Sites API", Version: "1.4.0"},
			}
		},
		NewSitesHandler,
	),
)

// SitesHandler serves the sites endpoints.
type SitesHandler struct {
	doc *httpopenapi.Document
}

// NewSitesHandler returns a SitesHandler recording into its server's document.
func NewSitesHandler(doc *httpopenapi.Document) *SitesHandler {
	return &SitesHandler{doc: doc}
}

func (h *SitesHandler) Register(g *echo.Group) {
	r := h.doc.On(g, httpopenapi.Tags("sites"))

	r.GET("/sites", h.list, httpopenapi.Accepts[ListSitesRequest](), httpopenapi.Responds[[]Site](http.StatusOK))
	r.POST("/sites", h.create,
		httpopenapi.Accepts[CreateSiteRequest](),
		httpopenapi.Responds[Site](http.StatusCreated),
		httpopenapi.Responds[Conflict](http.StatusConflict),
		httpopenapi.Summary("Create a site"),
	)
	r.DELETE("/sites/:id", h.delete, httpopenapi.Accepts[SiteID](), httpopenapi.RespondsEmpty(http.StatusNoContent))
}
```

To gate the document, set Settings.Middleware; to move it, set Settings.Path. A server that shouldn't publish a document is wired through httprouter.ProvideServer instead.
