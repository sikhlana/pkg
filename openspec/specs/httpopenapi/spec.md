# httpopenapi Specification

## Purpose

Serves an OpenAPI 3.1 document of an httprouter server's routes on that server's own router, built from the proto messages and Go structs its handlers already accept and return, so the description can't drift from the code.

## Requirements

### Requirement: A documented server serves its document on its own router
A server wired through httpopenapi SHALL be built as httprouter builds it, from the same router spec, holding the operator's config and the developer's settings, and the same handlers, and SHALL fail startup wherever httprouter would, in the same way. It SHALL also answer `GET` on its document path with the OpenAPI 3.1 document of its own router's routes, as JSON. The document SHALL describe that server only; a second documented server SHALL have a document of its own.

#### Scenario: Document served
- **GIVEN** a server `api` wired through httpopenapi with a handler registering `GET /sites/:id`
- **WHEN** a client sends `GET /openapi.json` to `api`
- **THEN** it gets status 200 and a JSON OpenAPI 3.1 document whose paths include `/sites/{id}`

#### Scenario: Two servers, two documents
- **GIVEN** servers `api` and `admin`, both wired through httpopenapi with different handlers
- **THEN** each server's document lists its own routes and none of the other's

#### Scenario: The router's settings apply
- **GIVEN** a server `api` wired through httpopenapi whose router spec's settings set a body limit of 1 KiB
- **WHEN** a client posts a 2 KiB body to one of its routes
- **THEN** the request is rejected with a 413

#### Scenario: A name with a capital or a dot
- **WHEN** a server is wired through httpopenapi under the name `API` or `api.v1`
- **THEN** startup fails with an error matching the invalid-name sentinel

#### Scenario: A router constructor returning the config
- **WHEN** a server `api` is wired through httpopenapi with a router constructor returning httprouter's config rather than its spec
- **THEN** startup fails with an error matching the invalid-build sentinel, naming `api`

### Requirement: A handler records its routes through the server's document
A handler SHALL be able to take its server's document and register routes through a recording group that registers each route on the router as the group it wraps would, middleware and nested groups included, and records the route's description. A handler listed for two documented servers SHALL record into each server's document. A handler taking the document on a server not wired through httpopenapi SHALL fail startup.

#### Scenario: Route registered and recorded
- **WHEN** a handler registers `GET /sites/:id` through the recording group with a response type
- **THEN** the router serves `GET /sites/:id` with the handler's function and middleware
- **AND** the document describes that route with that response

#### Scenario: Nested group prefix
- **WHEN** a handler registers `GET /sites` through a recording group nested under `/v1`
- **THEN** the document's path is `/v1/sites`

#### Scenario: Not a documented server
- **WHEN** a handler taking the document is listed on a server wired through httprouter alone
- **THEN** startup fails

### Requirement: Every route OpenAPI can represent is listed
The document SHALL list every route the router serves whose method is one of OpenAPI's (`GET`, `PUT`, `POST`, `DELETE`, `OPTIONS`, `HEAD`, `PATCH`, `TRACE`) and whose path has no match-any `*`, other than its own document route. Match-any routes (such as an `httprouter.Mount` or static files), other methods and not-found routes SHALL be left out. A route registered without the recording group SHALL be listed with its method, path, path parameters and the default error response only.

#### Scenario: Plain route
- **WHEN** a handler registers `GET /ping` directly on its Echo group
- **THEN** the document lists `GET /ping` with no request body, no success response and the default problem response

#### Scenario: Mount left out
- **WHEN** a handler mounts an `http.Handler` under `/health` with `httprouter.Mount`
- **THEN** the document lists no path under `/health`, and still validates as OpenAPI 3.1

#### Scenario: Document route left out
- **WHEN** a client requests the document
- **THEN** the document doesn't list its own path

### Requirement: Recording a route OpenAPI can't represent fails startup
Recording a route through the recording group with a method OpenAPI has no field for, or a path containing a match-any `*`, SHALL fail startup, naming the route.

#### Scenario: Unrepresentable route recorded
- **WHEN** a handler records a `CONNECT` route, or a path containing `*`, through the recording group
- **THEN** startup fails, naming the route

### Requirement: Paths use OpenAPI templates
An Echo path parameter `:name` SHALL appear as `{name}` in the document's path and SHALL be a required path parameter, typed as a string unless an accepted struct describes it.

#### Scenario: Path parameter
- **WHEN** a route is registered at `/sites/:siteId/pages/:pageId`
- **THEN** the document's path is `/sites/{siteId}/pages/{pageId}` with required string path parameters `siteId` and `pageId`

### Requirement: Request and response types are described by schema
A route option SHALL describe the request body type and the response type per status, any number of statuses per route, plus a status with no body. A struct SHALL be described by its JSON shape. Each named type SHALL appear once in the document's components, referenced from every use.

#### Scenario: Several statuses
- **WHEN** a route responds with one type for 201 and another for 409, and with no body for 204
- **THEN** the document lists all three, the 204 without content

#### Scenario: Shared type once
- **WHEN** two routes respond with the same type
- **THEN** the components hold it once, and both responses refer to it

#### Scenario: Request with binding fields inlined
- **WHEN** a struct with a `param` field is accepted by one route and returned by another
- **THEN** the accepting route's body is an inline schema without the `param` field, and the response refers to the struct's component, which has every `json` property

### Requirement: Proto messages are described when the protobuf subpackage is plugged in
When the protobuf subpackage is listed, a proto message SHALL be described by its protojson schema, as protoschema builds it with every enum value listed, as a component named by its full proto name, with `.proto` leading comments as descriptions when a descriptor set with source info is configured. This SHALL hold for the route's own type, and for a nested message as the next requirement allows. Without the subpackage, any proto message reached SHALL fail startup.

#### Scenario: Proto response
- **GIVEN** the protobuf subpackage is listed
- **WHEN** a route responds with a proto message `acme.v1.Site` for status 200
- **THEN** the 200 response's schema refers to the `acme.v1.Site` component, whose properties are the message's proto3 JSON names

#### Scenario: Slice of messages
- **GIVEN** the protobuf subpackage is listed, and a type wrapping `acmev1.Site` that has `MarshalJSON`
- **WHEN** a route responds with a slice of that type
- **THEN** the response is an array whose items refer to the `acme.v1.Site` component, not to the generated Go struct's fields

#### Scenario: Comments as descriptions
- **GIVEN** the protobuf subpackage is listed with a descriptor set in which `acme.v1.Site.host` has a leading comment
- **WHEN** a route responds with `acme.v1.Site`
- **THEN** the component's `host` property has that comment as its description

#### Scenario: Not plugged in
- **WHEN** a route responds with a proto message, or a struct with a proto field, and the protobuf subpackage isn't listed
- **THEN** startup fails with an error naming the route and matching `ErrNotPluggedIn`, rather than describing the generated Go struct

#### Scenario: Described reference
- **GIVEN** the protobuf subpackage is listed with a descriptor set
- **WHEN** a message field of type `acme.v1.Address` has a leading comment
- **THEN** the document keeps that description beside its reference to the `acme.v1.Address` component

### Requirement: Nested proto messages need JSON methods
A proto message nested below a route type's top level, such as a slice element or a struct field, SHALL be documented only when its type implements `json.Marshaler` where a route responds with it, and `json.Unmarshaler` where a route accepts it, since only a top-level message is encoded through protojson. Otherwise startup SHALL fail, naming the route and the message and matching `ErrNestedProtoWithoutJSON`.

#### Scenario: Nested message without JSON methods
- **GIVEN** the protobuf subpackage is listed
- **WHEN** a route responds with `[]*acmev1.Site`, or accepts a struct with a field of type `*acmev1.Site`, and `acmev1.Site` has no `MarshalJSON` or `UnmarshalJSON`
- **THEN** startup fails, naming the route and `acme.v1.Site`, and matching `ErrNestedProtoWithoutJSON`

### Requirement: Struct schemas carry json names and descriptions
A struct's schema SHALL name each property by its `json` tag, or its Go name without one, and SHALL leave out fields tagged `json:"-"`. A field's `description` tag SHALL become its property's description. A pointer field SHALL be optional unless `required`, and nullable as the next requirement says.

#### Scenario: Pointer fields
- **WHEN** a struct has `Note *string` tagged `json:"note"`, and `Tag *string` tagged `json:"tag,omitempty"`
- **THEN** `note` is an optional property typed string or null, `tag` is an optional string that isn't null, and neither carries a `nullable` keyword

#### Scenario: One shape both ways
- **WHEN** a struct with a pointer field is reached from one route's request and another route's response
- **THEN** its component has the same shape whichever route registered first

#### Scenario: Names and descriptions
- **WHEN** a route accepts a struct with `SiteID string` tagged `json:"siteId" description:"The site."`, an untagged `Note string`, and a field tagged `json:"-"`
- **THEN** its schema has properties `siteId`, described as `The site.`, and `Note`, and nothing for the third field

### Requirement: Fields encoding/json may write as null allow null
A pointer, slice or map field, `[]byte` included, SHALL allow `null` unless its `json` tag has `omitempty` or `omitzero`, as encoding/json writes a nil pointer, slice or map as `null`, the same in requests and responses. A field allowing `null` that has an enum SHALL list `null` in it too.

#### Scenario: Nil collections and enums
- **WHEN** a struct has `Tags []string` tagged `json:"tags"`, `Opt []string` tagged `json:"opt,omitempty"`, and `Status *string` tagged `json:"status" validate:"oneof=a b"`
- **THEN** `tags` is typed array or null, `opt` is an array that isn't null, and `status` is typed string or null with enum `a`, `b` and `null`, so the struct's zero value validates against its schema

### Requirement: Validate tags with a schema counterpart become keywords
A struct field's `validate` tags SHALL become schema keywords by the field's type: string, collection or number, as the mapping scenario's table lists. Every other tag, an alternative (`a|b`), a time bound without a parameter, a `datetime` layout other than RFC 3339 or `2006-01-02`, and length rules on a `[]byte` field, whose base64 string's length isn't the byte count the validator measures, SHALL be left out.

#### Scenario: Mapping
- **WHEN** a field carries one of these tags
- **THEN** its schema carries the keyword this table names for the field's type:

| Tag | String | Slice, array or map | Number |
|-----|--------|---------------------|--------|
| required (not after omitempty or omitzero, nor after omitnil on a field that can be nil) | in the parent's required list | same | same |
| min, max, len | minLength, maxLength (both for len) | minItems, maxItems or minProperties, maxProperties | minimum, maximum |
| gte, lte | minLength, maxLength | minItems, maxItems | minimum, maximum |
| gt, lt | minLength, maxLength one past the bound | minItems, maxItems one past the bound | exclusiveMinimum, exclusiveMaximum |
| oneof | enum of the values, quoted values kept whole | not mapped | enum of the values as numbers |
| email, uri, uuid, hostname, ipv4, ipv6 | that format | not mapped | not mapped |
| url | format uri | not mapped | not mapped |
| datetime=2006-01-02T15:04:05Z07:00 (RFC 3339) | format date-time | not mapped | not mapped |
| datetime=2006-01-02 | format date | not mapped | not mapped |
| dive | not mapped | the following tags apply to elements | not mapped |

#### Scenario: Tags become keywords
- **GIVEN** a struct with `Name string` tagged `json:"name" validate:"required,max=64" description:"The site's display name."`
- **WHEN** a route accepts it
- **THEN** its schema has property `name`, a string with `maxLength: 64` and that description, listed as required

#### Scenario: Element rules
- **WHEN** a `[]string` field is tagged `validate:"max=10,dive,email"`
- **THEN** its schema is an array with `maxItems: 10` whose items are strings with format `email`

#### Scenario: Container rule stays on the container
- **WHEN** a `[]string` field is tagged `validate:"max=10"` with no `dive`
- **THEN** the array has `maxItems: 10`, and its items carry no `maxLength`

#### Scenario: Exclusive number bound
- **WHEN** a `float64` field is tagged `validate:"gt=0"`
- **THEN** its schema is a number with `exclusiveMinimum: 0`

#### Scenario: Quoted oneof
- **WHEN** a string field is tagged `validate:"oneof='a b' c"`
- **THEN** its schema's enum is `a b` and `c`

#### Scenario: Tags without a counterpart
- **WHEN** a field is tagged `validate:"required_if=Kind a,eqfield=Other"`, `validate:"datetime=Jan 2"`, or with an app's custom rule
- **THEN** the schema carries no keyword for those tags, and the document builds

#### Scenario: Byte length rules
- **WHEN** a `[]byte` field is tagged `validate:"max=16"`
- **THEN** its schema is a string with format `byte` and no `maxLength`

### Requirement: Rules after omitempty admit the zero value
A string or number field whose rules all follow `omitempty` or `omitzero` SHALL keep their keywords and also admit the field's zero value, which the validator accepts and encoding/json writes: in its enum when it has one, otherwise as an `anyOf` of the zero value and the constrained schema, with the description outside it. `omitnil` skips only a nil value, so on such a field it admits nothing. A nil pointer, slice or map is admitted as `null`.

#### Scenario: Zero value admitted
- **WHEN** a struct has `Nick string` tagged `validate:"omitempty,min=3"` and `Color string` tagged `validate:"omitempty,oneof=red blue"`
- **THEN** `""` and `"abc"` validate against `nick` and `"ab"` doesn't, and `color`'s enum is `red`, `blue` and `""`

### Requirement: Scalars with the json string option are strings
A number or boolean field whose `json` tag has the `string` option SHALL be described as a string, keeping its format, without numeric keywords, since encoding/json reads and writes it quoted.

#### Scenario: Quoted integer
- **WHEN** a route accepts and responds with a struct with `ID int64` tagged `json:"id,string" validate:"gte=1"`
- **THEN** `id` is a string with format `int64` and no `minimum`, in the request and the response

### Requirement: An accepted struct's binding fields become parameters
For an accepted struct, fields bound from `param`, `query` or `header` SHALL become path, query or header parameters named by their tag, carrying their schema, validate keywords, description and requiredness, whatever the route's method. They SHALL be left out of the request body, as SHALL `form` fields, which aren't described. An embedded struct without a binding tag SHALL count as the struct's own fields. A struct with no body fields SHALL document no request body.

#### Scenario: Query from an embedded struct
- **GIVEN** a struct embedding a struct whose `Page *int` is tagged `query:"page" validate:"omitempty,gte=1"`
- **WHEN** a `GET` route accepts it
- **THEN** the operation has an optional query parameter `page`, an integer with `minimum: 1`, and no request body

#### Scenario: Typed path parameter
- **WHEN** a route at `/sites/:id` accepts a struct with `ID string` tagged `param:"id" validate:"uuid"`
- **THEN** the `id` path parameter is a required string with format `uuid`

#### Scenario: Body and parameters together
- **WHEN** a `PATCH` route accepts a struct with a `param` field and two `json` fields
- **THEN** the operation has one path parameter, and a request body whose schema has the two `json` properties only

### Requirement: Errors are documented as problem details
Every operation SHALL have a `default` response of `application/problem+json` whose schema is a problem as httpproblem writes it: `type`, `code`, `detail` and `instance` optional strings, `title` a required string, `status` a required integer, open to further members. A route's own description of a status SHALL take the generated one's place.

#### Scenario: Default problem
- **WHEN** a route is recorded with only a 200 response
- **THEN** it also has a `default` `application/problem+json` response referring to the problem component

#### Scenario: Schema matches the encoding
- **WHEN** httpproblem encodes a problem with a type, code, detail, instance and an extension member
- **THEN** the encoded JSON validates against the problem component

### Requirement: Operations accepting a type document the validation problem
An operation that accepts a type SHALL also have a 422 `application/problem+json` response whose problem carries code `validation_failed` and an `errors` array of field entries (`path`, an array whose items are strings or non-negative integers, `in`, `rule` and `param`, with `in` and `rule` required, and no `message`), unless the route describes its own 422.

#### Scenario: Validation problem
- **WHEN** a route accepts a type
- **THEN** it has a 422 `application/problem+json` response referring to the validation problem component

#### Scenario: The entries' path
- **WHEN** a route accepts a type
- **THEN** the validation problem's entries describe `path` as an array of strings and non-negative integers, and have no `message` property

#### Scenario: A validation problem validates
- **WHEN** httpvalidation renders a failure with an entry whose path is `["items", 1, "qty"]`
- **THEN** the encoded problem validates against the validation problem component

#### Scenario: Route overrides a status
- **WHEN** a route that accepts a type describes its own 422 response
- **THEN** the route's 422 is documented in place of the validation problem

### Requirement: Body media types come from the app's codecs
A request body SHALL list each exact media type claimed by an app codec that can decode the accepted type, and a response SHALL list each one claimed by a codec that can encode the response type and writes a content type, each media type once. A type SHALL be checked the same whether given as a value type or a pointer. Wildcard claims such as `text/*` SHALL NOT be listed.

#### Scenario: Proto body with the protobuf codecs
- **GIVEN** an app with httpnegotiation's core and protobuf codecs
- **WHEN** a route accepts and responds with a proto message, given as `*acmev1.Site` or `acmev1.Site`
- **THEN** both the request and response list `application/x-protobuf`, `application/protobuf`, `application/vnd.google.protobuf` and `application/json`, each once

#### Scenario: Struct body
- **WHEN** a route responds with a plain struct in the same app
- **THEN** the response lists `application/json` and no protobuf media type

### Requirement: Operations carry their descriptive options
A route's summary, description, operation id and tags SHALL appear on its operation. A recording group's tags SHALL apply to every route it registers, a route's own tags added to them. A route without an operation id SHALL get one derived from its method and path, unique within the document. Two routes given the same operation id SHALL fail startup, naming both.

#### Scenario: Group tags
- **WHEN** a recording group tagged `sites` registers a route tagged `admin`
- **THEN** the operation's tags are `sites` and `admin`

#### Scenario: Derived operation id
- **WHEN** a route at `GET /sites/:id` has no operation id
- **THEN** its operation id is derived from `GET` and `/sites/{id}`, and differs from every other operation's

#### Scenario: Duplicate operation id
- **WHEN** two routes are both given the operation id `getSite`
- **THEN** startup fails, naming both routes

### Requirement: The operator configures server URLs
A documented server's operator config SHALL hold an optional list of server URLs, each a valid URL. With URLs, the document's `servers` SHALL list them in order. Without any, the document SHALL have no `servers` block.

#### Scenario: Server URLs
- **WHEN** the operator sets `server_urls` to `["https://api.example.com"]`
- **THEN** the document's `servers` is that one URL

#### Scenario: No server URLs
- **WHEN** the operator sets none
- **THEN** the document has no `servers` block

#### Scenario: Invalid URL
- **WHEN** a server URL isn't a valid URL
- **THEN** the config fails validation at load

### Requirement: The developer configures the document per server
For each documented server, the developer SHALL set, alongside the operator config, the document's path, middleware that runs on the document route only, and the document's title, version and description, all in the one value the server's document constructor returns. Without a path, it SHALL be `/openapi.json`. Without a title, the title SHALL be the server's name; without a version, `0.0.0`.

#### Scenario: Moved and gated
- **GIVEN** `api`'s document settings set the path `/_meta/openapi.json` and a middleware rejecting unauthenticated requests
- **WHEN** an unauthenticated client requests `/_meta/openapi.json`
- **THEN** the middleware rejects it, and `/openapi.json` isn't served
- **AND** `api`'s other routes don't run that middleware

#### Scenario: Defaults
- **WHEN** `api`'s document settings set nothing but the operator config
- **THEN** the document is served at `/openapi.json` with title `api` and version `0.0.0`

### Requirement: The document is built once, and a type it can't describe fails startup
Schemas SHALL be built when routes are recorded, so a route type that can't be described, or two types that would share a component name, SHALL fail startup, naming the route or both types.

#### Scenario: Undescribable type
- **WHEN** a route responds with a type that has no JSON schema, such as a channel or a function
- **THEN** startup fails with an error naming the route's method and path

#### Scenario: A map or slice of itself
- **WHEN** a route accepts or responds with a named map of itself, a named slice of itself, one of two such types that refer to each other, or a struct with a field of such a type that isn't tagged `json:"-"`
- **THEN** startup fails with an error naming the route's method and path and the map or slice type

#### Scenario: A cycle through a named struct
- **WHEN** a route responds with a named map of a named struct that has a field of that map type
- **THEN** startup succeeds, and the document describes the struct once, as a component that refers to itself

### Requirement: The document is assembled once and served from memory
The document SHALL be assembled once, on its first request, and every later `GET` SHALL get the same bytes with an `ETag`, and `HEAD` the same headers, conditional requests answered as `net/http` answers them for a static file. Two routes whose paths differ only in their parameters' names, which OpenAPI can't tell apart, SHALL fail assembly, naming both. If assembly fails, every request for the document SHALL get a 500 problem for the rest of the process, and the failure SHALL be logged once.

#### Scenario: Conditional request
- **WHEN** a client repeats a request for the document with the `ETag` it was given in `If-None-Match`
- **THEN** it gets 304 with no body

#### Scenario: Paths differing only in parameter names
- **WHEN** a router serves `GET /r/:id` and `DELETE /r/:rid`
- **THEN** every request for the document gets a 500 problem, and the failure, naming both routes, is logged once

### Requirement: One option guards a recording group and documents it

An option SHALL take any guard that supplies Echo middleware, its security schemes and whether it's optional. Given to a
recording group, the guard's middleware SHALL run on every route that group or a group nested in it records, before
middleware those groups add and before the route's own. Routes registered on the Echo group directly SHALL NOT be
guarded. A nil guard SHALL be left out.

#### Scenario: A guarded group

- **GIVEN** a handler recording through `doc.On(g, Guarded(api))`, where `api` refuses unauthenticated requests
- **WHEN** an unauthenticated request reaches a route the group recorded, or one recorded by a group nested in it
- **THEN** `api` refuses it

#### Scenario: The Echo group is unchanged

- **GIVEN** a recording group over `g` given `Guarded(api)`
- **WHEN** an unauthenticated request reaches a route registered on `g` directly
- **THEN** `api` doesn't run

#### Scenario: A nested group's middleware sees the principal

- **GIVEN** a recording group given `Guarded(api)`, and a group nested in it with middleware `requireAdmin` that reads
  the principal
- **WHEN** an authenticated request reaches a route the nested group recorded
- **THEN** `api` runs before `requireAdmin`, which finds the principal

#### Scenario: Echo group middleware added after On

- **GIVEN** a recording group over `g` given `Guarded(api)`, then middleware `m` added with `g.Use`
- **WHEN** a request reaches a route the recording group records
- **THEN** `m` doesn't run, while Echo group middleware added to `g` before `On` runs before `api`

#### Scenario: Use runs after the group's guard

- **GIVEN** a recording group given `Guarded(api)`, which then adds middleware `m` with `Use`
- **WHEN** a request reaches a route it recorded afterwards
- **THEN** `api` runs before `m`

#### Scenario: Unmatched paths stay 404

- **GIVEN** a recording group given `Guarded(api)` on an httprouter router
- **WHEN** an unauthenticated request asks for a path no route matches
- **THEN** it's answered 404, not 401

### Requirement: One option guards a route and documents it

The same option given to a route SHALL run the guard's middleware where the option stands among the route's middleware
options, after any guards of its recording group. A nil guard SHALL be left out.

#### Scenario: Order among a route's middleware

- **GIVEN** a route recorded with `Middleware(a)`, `Guarded(api)` and `Middleware(b)`, in that order
- **WHEN** a request reaches it
- **THEN** `a` runs, then `api`, then `b`

#### Scenario: A nil guard

- **GIVEN** a route recorded with `Guarded(nil)`
- **WHEN** the router is built and the document served
- **THEN** the route runs no guard and the operation has no `security`

### Requirement: A guarded operation documents its security

Every scheme a guarded route's guards report SHALL be listed under `components.securitySchemes` by its name. Every guard
on a route checks the one bearer token, so the operation's `security` SHALL hold one requirement, with no scopes, for
each scheme every one of its guards reports, sorted by name, then the empty requirement when every guard is optional. An
unguarded route SHALL have no `security`.

#### Scenario: One guard over two schemes

- **GIVEN** a route guarded by a required guard with the schemes `key.acme_pat` and `jwt.auth`
- **WHEN** the document is served
- **THEN** both are under `components.securitySchemes`, and the operation's `security` is
  `[{"jwt.auth": []}, {"key.acme_pat": []}]`

#### Scenario: An optional guard

- **GIVEN** a route guarded by an optional guard with the scheme `jwt.auth`
- **WHEN** the document is served
- **THEN** the operation's `security` is `[{"jwt.auth": []}, {}]`

#### Scenario: A group guard and a route guard

- **GIVEN** a group guarded by `key.acme_pat` or `jwt.auth`, and one of its routes also guarded by `jwt.auth` alone
- **WHEN** the document is served
- **THEN** that route's `security` is `[{"jwt.auth": []}]`

#### Scenario: Middleware added with Use isn't documented

- **GIVEN** a route recorded through a recording group whose Echo group added a guard's middleware with `Use`
- **WHEN** the document is served
- **THEN** the operation has no `security`

#### Scenario: The same bytes on every replica

- **GIVEN** two replicas built from the same code and config
- **WHEN** each serves the document
- **THEN** both serve the same bytes and `ETag`

### Requirement: A route no request can pass fails startup

A route whose guards share no scheme, with at least one guard required, SHALL fail startup, naming the route and
matching an exported sentinel.

#### Scenario: Disjoint guards

- **GIVEN** a group guarded by an optional guard over `jwt.auth`
- **WHEN** a route guarded by a required guard over `key.acme_pat` is recorded in it
- **THEN** startup fails with the unreachable-route sentinel, naming the route

### Requirement: A guarded operation documents its 401

A guarded operation SHALL have a 401 `application/problem+json` response in the problem schema every operation's
`default` response uses, unless the route describes its own 401. This holds for optional guards too, since they refuse
invalid tokens.

#### Scenario: A guarded route

- **GIVEN** a route guarded by an optional guard and describing no 401
- **WHEN** the document is served
- **THEN** the operation lists a 401 problem response

#### Scenario: The route's own 401

- **GIVEN** a guarded route describing its own 401 response
- **WHEN** the document is served
- **THEN** the operation's 401 is the route's own

### Requirement: A malformed security scheme fails startup

A scheme whose name falls outside OpenAPI's component-name pattern, whose definition isn't a JSON object, or whose
definition isn't a valid OpenAPI security scheme SHALL fail startup when a route guarded by it is recorded, naming the
scheme and the route, and matching an exported sentinel.

#### Scenario: A bad name

- **GIVEN** a guard reporting the scheme `bad name` with a valid HTTP bearer definition
- **WHEN** a route guarded by it is recorded
- **THEN** startup fails with the invalid-scheme sentinel, naming `bad name` and the route

#### Scenario: Not an object

- **GIVEN** a guard reporting the scheme `jwt.auth` with the definition `"bearer"`
- **WHEN** a route guarded by it is recorded
- **THEN** startup fails with the invalid-scheme sentinel, naming `jwt.auth` and the route

#### Scenario: Not a valid scheme

- **GIVEN** a guard reporting the scheme `jwt.auth` with the definition `{"type": "bearer"}`
- **WHEN** a route guarded by it is recorded
- **THEN** startup fails with the invalid-scheme sentinel

### Requirement: Two definitions of one scheme fail startup

Two guards reporting one scheme name with definitions that differ as values SHALL fail startup, naming the scheme and
the routes that reached each, and matching an exported sentinel. Definitions differing only in member order SHALL NOT
clash.

#### Scenario: Two definitions of one name

- **GIVEN** two guarded routes whose guards both report `jwt.auth`, one with bearer format `JWT` and one without
- **WHEN** the router is built
- **THEN** startup fails with the scheme-clash sentinel, naming `jwt.auth` and both routes

#### Scenario: Member order doesn't clash

- **GIVEN** two guards reporting `jwt.auth` as `{"type": "http", "scheme": "bearer"}` and
  `{"scheme": "bearer", "type": "http"}`
- **WHEN** the router is built
- **THEN** it starts, listing `jwt.auth` once
