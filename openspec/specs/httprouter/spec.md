# httprouter Specification

## Purpose

Routes HTTP for an fx app's servers: one declaration gives a named httpserver server its routes and router settings, with a standard middleware stack, opt-in CORS and CSRF, problem-details error rendering, and the route reported to the request's trace span.

## Requirements

### Requirement: Config defaults and validation

A router's config SHALL carry its server's config, validated as httpserver defines, beside its own keys, and validating it SHALL report the problems of both, each under its config key. A zero body limit SHALL mean 1 MiB and a zero context timeout SHALL mean 2.5s. A negative body limit or context timeout SHALL fail the router's build with an error naming its settings field. A config loaded through configloader SHALL be validated at startup.

#### Scenario: Zero values use the defaults
- **WHEN** a router is built from settings that set neither a body limit nor a context timeout
- **THEN** it accepts request bodies up to 1 MiB and ends each request's context after 2.5s

#### Scenario: Server and router problems together
- **WHEN** a config sets a negative `shutdown_timeout` and enables CORS without any allowed origin
- **THEN** validating it fails with both problems, matching httpserver's negative-timeout sentinel under `shutdown_timeout` and httprouter's missing-origins sentinel under `cors.allow_origins`

#### Scenario: One block for a server
- **WHEN** an app loads a section setting `port`, `cors.enabled` and `cors.allow_origins` side by side
- **THEN** the server listens on that port and its router installs CORS for those origins

#### Scenario: A negative setting
- **WHEN** a router's settings set a negative context timeout, and a command builds its server
- **THEN** startup fails with an error naming `Settings.ContextTimeout`

### Requirement: Shape problems are reported first

Validating a router's config SHALL report every field-shape violation together, the server's host and port among them. The router's cross-field checks, and the server's own, SHALL be reported once the config has no shape violation.

#### Scenario: Shape problems together
- **WHEN** a config sets `port` to 70000 and `host` to `localhost:80`, and enables CORS without any allowed origin
- **THEN** validating it fails with the `port` and `host` violations together, and the missing origins are reported once those are fixed

### Requirement: CORS only when enabled

The router SHALL handle cross-origin requests only when its config enables CORS. Enabled, the config SHALL list at least one allowed origin and write each origin but `*` as `scheme://host[:port]` without a path, query or fragment, or be invalid; pairing `*` with credentials the router's settings allow SHALL fail the router's build. Each problem's error SHALL match an exported sentinel. Disabled CORS SHALL NOT be checked, so an operator can stage it.

#### Scenario: Disabled by default
- **WHEN** a router built from a config with no CORS settings receives a preflight request from another origin
- **THEN** the response carries no Access-Control-Allow-Origin header

#### Scenario: An allowed origin
- **WHEN** CORS is enabled for `https://app.example.com` and a preflight request comes from that origin
- **THEN** the response allows it, with Access-Control-Allow-Origin set to `https://app.example.com`

#### Scenario: Wildcard with credentials
- **WHEN** a config enables CORS with the origin `*`, the router's settings allow credentials, and a command builds its server
- **THEN** startup fails with an error matching the wildcard-credentials sentinel

#### Scenario: No origins
- **WHEN** a config enables CORS without any allowed origin
- **THEN** validating it fails with an error matching the missing-origins sentinel

#### Scenario: A malformed origin
- **WHEN** a config enables CORS for `app.example.com` or `https://app.example.com/path`
- **THEN** validating it fails with an error matching the invalid-origin sentinel under `cors.allow_origins`

#### Scenario: Well-formed origins
- **WHEN** a config enables CORS for `https://app.example.com` and `http://localhost:8080`
- **THEN** validating it succeeds

#### Scenario: A staged, invalid block
- **WHEN** a config's CORS settings list `*` and `app.example.com` but leave CORS disabled, and the router's settings allow credentials
- **THEN** validating the config succeeds, the router builds, and no CORS handling is installed

### Requirement: CSRF only when enabled

The router SHALL check CSRF tokens only when its settings enable CSRF. With CSRF enabled, the router's build SHALL fail, with an error matching an exported sentinel, when the cookie's SameSite mode is not `default`, `lax`, `strict` or `none`, or when SameSite `none` is paired with a cookie the config doesn't mark Secure. With CSRF disabled, the router's CSRF settings SHALL NOT be checked.

#### Scenario: A state-changing request without a token
- **WHEN** CSRF is enabled and a POST request arrives without a token or a Sec-Fetch-Site header
- **THEN** the request is rejected with a 400 problem-details response and the handler doesn't run

#### Scenario: A state-changing request with a wrong token
- **WHEN** CSRF is enabled and a POST request carries a token that doesn't match its cookie
- **THEN** the request is rejected with a 403 problem-details response and the handler doesn't run

#### Scenario: SameSite none without Secure
- **WHEN** a router's settings enable CSRF with SameSite `none`, its config leaves `csrf.cookie_secure` unset, and a command builds its server
- **THEN** startup fails with an error matching the SameSite-none sentinel

#### Scenario: Disabled settings
- **WHEN** a router's settings set the SameSite mode `sideways` and leave CSRF disabled
- **THEN** the router builds and checks no CSRF tokens

### Requirement: CSRF token sources and trusted origins

With CSRF enabled, the router's build SHALL fail, with an error matching an exported sentinel, when the token lookup isn't a comma-separated list of `header`, `query`, `form` or `param` sources with names; a `cookie` source SHALL be refused, since the token would be checked against its own cookie. A trusted origin in the config that isn't `scheme://host[:port]` without a path, query or fragment SHALL make the config invalid, matching an exported sentinel, whether or not CSRF is enabled.

#### Scenario: A path parameter token lookup
- **WHEN** a router's settings enable CSRF with the token lookup `param:csrf`
- **THEN** the router builds

#### Scenario: A malformed trusted origin
- **WHEN** a config lists the CSRF trusted origin `app.example.com`, `https://app.example.com/path` or `*`
- **THEN** validating it fails with an error matching the invalid-origin sentinel under `csrf.trusted_origins`

#### Scenario: A malformed token lookup
- **WHEN** a router's settings enable CSRF with the token lookup `cookie:_csrf`, and a command builds its server
- **THEN** startup fails with an error matching the token-lookup sentinel

### Requirement: A server declared with its routes

Under fx, one declaration SHALL provide the httpserver server of a given name, serving a router built from that declaration's spec and handlers. The server SHALL run, take middleware and be injected through httpserver under the same name, and SHALL be built only where httpserver would build it. The handlers SHALL be built for that server alone and SHALL NOT be injectable elsewhere. An invalid name, or a constructor not returning the spec, SHALL fail startup, matching an exported sentinel.

#### Scenario: Run through httpserver
- **WHEN** an app declares a router server `api` with a handler serving `GET /ping`, and a command opts in to running `api` through httpserver
- **THEN** a `GET /ping` to the bound address reaches the handler

#### Scenario: Not built where not used
- **WHEN** a command neither runs nor injects the server `api`
- **THEN** neither the spec constructor nor any handler constructor of `api` is called

#### Scenario: httpserver middleware applies
- **WHEN** httpserver middleware is provided for `api`
- **THEN** every request to `api` passes through it before reaching the router

#### Scenario: A name declared twice
- **WHEN** an app declares a router server `api` and also provides an httpserver server `api`
- **THEN** startup fails

#### Scenario: An invalid name
- **WHEN** an app declares a router server named `api:v1`
- **THEN** startup fails with an error matching the invalid-name sentinel

#### Scenario: A name with a capital or a dot
- **WHEN** an app declares a router server named `API` or `api.v1`, since a name holds only lowercase letters, digits, `-` and `_`
- **THEN** startup fails with an error matching the invalid-name sentinel

#### Scenario: A constructor returning the config
- **WHEN** an app declares a router server `api` whose constructor returns the router's config rather than its spec
- **THEN** startup fails with an error matching the invalid-build sentinel, naming `api`

#### Scenario: A handler type used by two servers
- **WHEN** the same handler constructor is listed for servers `api` and `admin`
- **THEN** each server gets its own instance

### Requirement: Handlers and route conflicts

Every handler SHALL mount its routes on its server's router before the server is built. A nil handler, or a nil pointer or function behind one, SHALL be left out. A server with no handlers SHALL answer every request with a 404. A handler whose routes the router rejects, such as a second route with the same method and path, SHALL fail the build with an error matching an exported sentinel that names the server, instead of panicking.

#### Scenario: A conditional handler
- **WHEN** a handler constructor returns a nil handler
- **THEN** the server is built without it and serves the other handlers' routes

#### Scenario: A duplicate route
- **WHEN** two handlers of `api` both register `GET /users`
- **THEN** startup fails with an error matching the route-registration sentinel that names `api`

#### Scenario: No handlers
- **WHEN** a server is declared with no handlers and receives `GET /`
- **THEN** it responds 404 with a problem-details body

### Requirement: A handler's middleware stays on its routes

Each handler SHALL register its routes in a scope of its own. Middleware a handler adds SHALL run only on routes that handler registers, and SHALL NOT run on another handler's routes. A handler SHALL NOT be able to add server-wide middleware or change the server's error rendering or client-IP source, so the standard request handling is the same whatever handlers a server lists.

#### Scenario: Middleware added by one handler
- **WHEN** handler X adds a middleware and registers `GET /x`, and handler Y registers `GET /y` on the same server
- **THEN** a request to `/x` runs the middleware and a request to `/y` doesn't

#### Scenario: An unknown path
- **WHEN** handler X adds a middleware on its group, and a request matches no route on the server
- **THEN** the middleware doesn't run, and the response is a 404 problem-details body

#### Scenario: The standard stack is unchanged by handlers
- **WHEN** a server lists a handler that adds middleware, and a handler of another route panics
- **THEN** the panic still renders as a 500 problem-details body and is logged, as with no such handler

### Requirement: The standard request handling

Before routing, the router SHALL remove a trailing slash from the request path. A request body over the body limit SHALL be rejected with a 413. Each request's context SHALL end after the context timeout, and a handler that fails because of it SHALL produce a 503. A panicking handler SHALL produce a 500 and be logged at Error with its stack, naming the server; `http.ErrAbortHandler` SHALL keep aborting the request.

#### Scenario: A trailing slash
- **WHEN** a router has `GET /users` and receives `GET /users/`
- **THEN** the `/users` handler runs

#### Scenario: A body too large
- **WHEN** a request's body exceeds the body limit
- **THEN** it is rejected with a 413

#### Scenario: A panic
- **WHEN** a handler of `api` panics
- **THEN** the response is a 500 problem-details body, and an Error record carrying the stack and `server=api` is logged

#### Scenario: An aborted handler
- **WHEN** a handler panics with `http.ErrAbortHandler`
- **THEN** the panic reaches net/http, which aborts the response, and no 500 body is written

### Requirement: Errors render as problem details

Errors a handler returns, and the router's own (not found, method not allowed, body too large, timeout, CSRF rejection, panic), SHALL render as RFC 9457 problem details with content type `application/problem+json` and the error's status, or 500 for an error without one, as httpproblem specifies, with the app's extractors' members. A 500's detail SHALL NOT reveal the message of an error that carries no status of its own.

#### Scenario: An error with a status
- **WHEN** a handler returns an HTTP error with status 409 and a message
- **THEN** the response is 409, `application/problem+json`, with that message as its detail

#### Scenario: A plain error
- **WHEN** a handler returns `errors.New("db password rejected")`
- **THEN** the response is a 500 problem-details body whose content doesn't include that message

#### Scenario: An unknown route
- **WHEN** a request matches no route
- **THEN** the response is a 404 problem-details body

#### Scenario: Code and instance
- **WHEN** a request to `/orders/123` matches no route
- **THEN** the problem's code is `not_found` and its instance is `/orders/123`

#### Scenario: An error shaping its own problem
- **WHEN** a handler returns an error carrying status 400, the code `validation_failed` and the extension member `errors`
- **THEN** the response is 400 with that code and `errors` at the problem's top level

### Requirement: The route reaches the request's span

When a request's context carries a recording span, the router SHALL name the span after the method and matched route template, and SHALL set the span's `http.route` attribute to the template. A handler's error SHALL be recorded on the span. A request that matches no route SHALL leave the span's name alone. The router SHALL NOT start a span itself.

#### Scenario: A matched route
- **WHEN** `GET /users/42` matches the route `/users/:id` inside a recording span
- **THEN** the span is named `GET /users/:id` and carries `http.route=/users/:id`

#### Scenario: A method not allowed
- **WHEN** `POST /users` arrives on a server instrumented with a recording tracer provider and only `GET /users` is routed, so the response is 405
- **THEN** the router leaves the span's name alone, and otelhttp, which reads the `req.Pattern` Echo sets on every routed request, names it `POST /users` from the route's template after the request has been handled; the span carries no `http.route` attribute and has status Unset

#### Scenario: No span
- **WHEN** a request arrives whose context carries no span
- **THEN** it's handled as usual and no span is created

### Requirement: The span's status follows the response

When a request's context carries a recording span and the chain returns an error, a 5xx response SHALL set the span's status to error; a 4xx SHALL NOT. The status SHALL be the one the client receives: the status already sent when the response was committed before the error, otherwise the status the error renders with.

#### Scenario: A failing handler
- **WHEN** a handler returns an error that renders as a 500 inside a recording span
- **THEN** the span records the error and its status is error

#### Scenario: A client error
- **WHEN** a handler returns an HTTP error with status 404 inside a recording span
- **THEN** the span records the error and its status isn't error

#### Scenario: A problem with its own status
- **WHEN** a handler returns an error that renders as a problem with status 404 but carries no status code of its own, inside a recording span
- **THEN** the response is 404, and the span records the error and its status isn't error

#### Scenario: An error after the response was sent
- **WHEN** a handler writes a 200 response and then returns an error, inside a recording span
- **THEN** the span records the error and its status isn't error

### Requirement: The client IP follows the server's trusted proxies

The client IP a handler or router middleware sees SHALL be the one httpserver resolves for the request, through the serving server's trusted proxies. A router whose server trusts nothing, or one serving requests outside httpserver, SHALL report the host of the remote address, ignoring forwarding headers.

#### Scenario: A forged forwarding header
- **WHEN** a request from 10.0.0.5 carries `X-Forwarded-For: 203.0.113.9`, and the server trusts nothing
- **THEN** the handler sees the client IP `10.0.0.5`

#### Scenario: Behind a trusted proxy
- **WHEN** a server declared through the router trusts Cloudflare, and a request from a Cloudflare address carries `X-Forwarded-For: 6.6.6.6, 203.0.113.7`
- **THEN** the handler sees the client IP `203.0.113.7`

#### Scenario: A router served outside httpserver
- **WHEN** a router built without fx is served by net/http's test server, and a request carries `X-Forwarded-For: 203.0.113.9`
- **THEN** the handler sees the host of the request's remote address

### Requirement: Routers without fx

A router SHALL be buildable without fx from a spec, handlers and an optional name, through a Provider that validates the spec it's handed, its config and the router's own settings, and fails on an invalid one; the server settings the router's settings embed SHALL be checked by httpserver's Provider when it builds the server. A router built with a name SHALL put it on its log records as `server`; one built without SHALL add nothing.

#### Scenario: Standalone
- **WHEN** a router is built from a valid spec and a handler serving `GET /ping`, and served with net/http's test server
- **THEN** `GET /ping` reaches the handler

#### Scenario: An invalid config handed to the Provider
- **WHEN** the Provider is handed a spec whose config enables CORS without any allowed origin
- **THEN** it fails with an error matching the missing-origins sentinel under `cors.allow_origins`

#### Scenario: An invalid setting handed to the Provider
- **WHEN** the Provider is handed a spec whose settings set a negative body limit
- **THEN** it fails with an error naming `Settings.BodyLimit`

### Requirement: Request bodies bind through the app's codecs

A body claimed by the app's codecs SHALL be decoded as httpnegotiation specifies, failures rendering as problem details with their status and code. Path values SHALL bind as before, and query values only for GET, DELETE, HEAD and QUERY, as for any other body. A body no codec claims SHALL bind exactly as without negotiation.

#### Scenario: A protobuf body
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a handler binds a `POST` with `Content-Type: application/x-protobuf` into a proto message
- **THEN** the message holds the decoded body

#### Scenario: Path values beside a claimed body
- **WHEN** the app lists httpnegotiation's core module, and a handler of route `/orders/:id` binds a `PUT /orders/7` with `Content-Type: application/json` into a struct with an `id` path field and a `name` JSON field
- **THEN** the struct holds `id` `7` and the decoded `name`

#### Scenario: Query values on a claimed POST
- **WHEN** the app lists httpnegotiation's core module, and a handler binds a `POST /orders?lang=en` with `Content-Type: application/json` and body `{}` into a struct with a `lang` query field
- **THEN** the field stays empty, as it would without negotiation

#### Scenario: Query values on a claimed GET
- **WHEN** the app lists httpnegotiation's core module, and a handler binds a `GET /orders?lang=en` carrying a JSON body `{}` into a struct with a `lang` query field
- **THEN** the field holds `en`

#### Scenario: A malformed body
- **WHEN** the app lists httpnegotiation's core module, and a handler binds a request with `Content-Type: application/json` and body `{"name":`, and returns the error
- **THEN** the response is a 400 problem with code `malformed_body` that doesn't include the decoder's message

#### Scenario: A protobuf body into a plain struct
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a handler binds a request with `Content-Type: application/x-protobuf` into a struct that isn't a proto message, and returns the error
- **THEN** the response is a 415 problem with code `unsupported_media_type` and a `supported` member

#### Scenario: JSON without the core module
- **WHEN** the app lists no codec, and a handler binds a request with `Content-Type: application/json` and body `{"name":"a"}` into a struct with a `name` JSON field
- **THEN** Echo's own binder decodes it, and the field holds `a`

### Requirement: Form bodies bind as before

A urlencoded or multipart body SHALL bind into `form`-tagged fields, with a multipart body's files reachable through the request, exactly as without negotiation.

#### Scenario: A signup form
- **WHEN** a handler binds a request with `Content-Type: application/x-www-form-urlencoded` and body `email=a%40b.c` into a struct whose `Email` field is tagged `form:"email"`
- **THEN** the field holds `a@b.c`

#### Scenario: A multipart upload
- **WHEN** a handler binds a multipart request with a field `name` and a file `avatar`
- **THEN** the `form:"name"` field holds the value, and the file is readable as the `avatar` form file

### Requirement: Responses negotiate through the router's codecs

A handler responding through httpnegotiation SHALL negotiate among the app's codecs alone, and a failure it returns SHALL render as problem details with its status and code.

#### Scenario: Protobuf on every server
- **WHEN** the app lists httpnegotiation's core and protobuf modules and declares routers `api` and `admin`, and a handler on each responds with a proto message to `Accept: application/x-protobuf`
- **THEN** both responses are `application/x-protobuf`

#### Scenario: Nothing acceptable
- **WHEN** the app lists httpnegotiation's core module, and a handler responds to `Accept: application/xml` and returns the error
- **THEN** the response is a 406 problem with code `not_acceptable`

#### Scenario: No codecs
- **WHEN** the app lists no codec, and a handler responds and returns the error
- **THEN** the response is a 500 problem

### Requirement: Routers without fx take codecs

A router built without fx SHALL use the codecs it's given, and none when given none. Codecs with equal order whose claims overlap SHALL fail the build with an error matching httpnegotiation's `ErrDuplicateMediaType`.

#### Scenario: Standalone with protobuf
- **WHEN** a router is built without fx with the core and protobuf codecs, and a handler responds with a proto message to `Accept: application/x-protobuf`
- **THEN** the response is `application/x-protobuf`

#### Scenario: A duplicate codec
- **WHEN** a router is built with two codecs claiming `application/x-protobuf` at the same order
- **THEN** the build fails with `ErrDuplicateMediaType`

### Requirement: Echo's errors render as before

An error that is or wraps Echo's problem error SHALL render with that problem's members, and one implementing Echo's problem-error interface with the problem it returns, or a 500 when it returns none. An Echo HTTP error SHALL render with its status, and with its message as the detail when it has one; the error it wraps SHALL contribute the problem's other members. The status the span reports SHALL be the one rendered.

#### Scenario: Echo's problem error
- **WHEN** a handler returns Echo's problem error with status 422, the type `https://example.com/problems/stale` and a detail
- **THEN** the response is 422 with that type and detail, and code `unprocessable_entity`

#### Scenario: An HTTP error wrapping a shaped error
- **WHEN** a handler returns an Echo HTTP error with status 400 and the message `invalid request`, wrapping an error that provides the code `validation_failed` and the extension member `errors`
- **THEN** the response is 400 with detail `invalid request`, code `validation_failed` and `errors`

#### Scenario: An HTTP error without a message
- **WHEN** a handler returns an Echo HTTP error with status 400 and no message, wrapping an error that provides the detail `name is required`
- **THEN** the problem's detail is `name is required`

#### Scenario: A problem error inside a recording span
- **WHEN** a handler returns an error implementing Echo's problem-error interface whose problem has status 404, inside a recording span
- **THEN** the response is 404, and the span records the error and its status isn't error

### Requirement: Routers without fx take extractors

A router built without fx SHALL add the members of the extractors it's given to every problem it renders, and none when given none.

#### Scenario: Standalone with an extractor
- **WHEN** a router is built without fx with an extractor returning `region`, and a request matches no route
- **THEN** the 404 problem carries `region`

#### Scenario: Standalone without extractors
- **WHEN** a router is built without fx and without extractors, and a request matches no route
- **THEN** the 404 problem carries no extension members

### Requirement: Handlers validate through the app's validators

`c.Validate` and `c.ValidateCtx` on every router SHALL validate through httpvalidation with the app's validators, the struct validator from httpvalidation's core module among them, with no per-server wiring, and a failure returned from a handler SHALL render as httpvalidation's 422 problem. `c.ValidateCtx` SHALL hand the request's context to custom rules. Binding SHALL NOT validate.

#### Scenario: An invalid body
- **WHEN** the app lists httpvalidation's core module, and a handler binds a JSON body into a struct whose `name` field is tagged `validate:"required"`, calls `c.Validate` and returns its error, and the body has no `name`
- **THEN** the response is a 422 problem with code `validation_failed` and an entry for `name`

#### Scenario: Binding alone
- **WHEN** a handler binds that same body and doesn't call `c.Validate`
- **THEN** the handler runs with `name` empty and no validation failure

#### Scenario: A custom rule on two servers
- **WHEN** the app lists httpvalidation's core module, provides a rule for tag `sku`, declares routers `api` and `admin`, and handlers on both validate a struct whose field fails `sku`
- **THEN** both respond with a 422 problem with an entry with rule `sku`

#### Scenario: The request's context
- **WHEN** the app lists httpvalidation's core module, and a handler calls `c.ValidateCtx` on a struct with a custom rule that reads a value the request's context carries
- **THEN** the rule sees that value

#### Scenario: A duplicate rule
- **WHEN** the app lists httpvalidation's core module, provides two rules for tag `sku` and declares a router
- **THEN** startup fails with an error naming the tag

#### Scenario: Validation without the core module
- **WHEN** the app lists no validator, and a handler validates a struct with a field failing `validate:"required"`
- **THEN** validation passes

### Requirement: Routers without fx take validators and rules

A router built without fx SHALL validate with the validators it's given, a struct validator built from custom rules among them, and with none when given none.

#### Scenario: Standalone with a rule
- **WHEN** a router is built without fx with a struct validator built with a rule for tag `sku`, and a handler validates a struct whose field fails it
- **THEN** the response is a 422 problem with an entry with rule `sku`

#### Scenario: Standalone without rules or validators
- **WHEN** a router is built without fx with no validators, and a handler validates a struct with a field failing `validate:"required"`
- **THEN** validation passes

### Requirement: Text bodies without a body field are unsupported

When httpnegotiation's core module is listed, a `text/*` body bound into a target without a `body`-tagged field SHALL fail as unsupported, rendering as a 415 problem, `text/xml` included. A body whose media type no codec claims, `application/xml` included, SHALL bind exactly as without negotiation.

#### Scenario: Plain text without a body field
- **WHEN** a handler binds a request with `Content-Type: text/plain` into a struct without a `body`-tagged field, and returns the error
- **THEN** the response is a 415 problem with code `unsupported_media_type`

#### Scenario: text/xml into an xml-tagged struct
- **WHEN** a handler binds a request with `Content-Type: text/xml` into a struct whose `Name` field is tagged `xml:"name"`, and returns the error
- **THEN** the response is a 415 problem

#### Scenario: An application/xml body
- **WHEN** a handler binds a request with `Content-Type: application/xml` and body `<order><name>a</name></order>` into a struct whose `Name` field is tagged `xml:"name"`
- **THEN** the field holds `a`

### Requirement: A net/http handler mounts under a prefix

A handler built by mounting a net/http handler under a prefix SHALL route every request whose path is under the prefix to that handler, for every method, with the prefix stripped from the path the handler sees. Paths outside the prefix SHALL NOT reach it, and SHALL get the router's own answers, unknown paths included. It SHALL be listed with a server's other handlers, as any handler is.

#### Scenario: Requests under the prefix
- **WHEN** a handler serving `GET /healthz` is mounted under `/health` and `GET /health/healthz` is requested
- **THEN** the mounted handler serves it, seeing the path `/healthz`

#### Scenario: Paths outside the prefix
- **WHEN** a handler is mounted under `/health` and `GET /unknown` is requested
- **THEN** the router answers with its 404 problem, and the mounted handler isn't called

#### Scenario: The bare prefix
- **WHEN** a handler is mounted under `/health` and `GET /health` is requested
- **THEN** the router answers with its 404 problem, and the mounted handler isn't called

#### Scenario: Unknown paths under the prefix
- **WHEN** a handler that serves only `/healthz` is mounted under `/health` and `GET /health/other` is requested
- **THEN** the mounted handler answers it

#### Scenario: Mounted on several servers
- **WHEN** the same net/http handler is mounted under `/health` on servers `api` and `internal`
- **THEN** both serve it under `/health`

### Requirement: A mount prefix is required and well formed

A mount prefix SHALL be non-empty, start with `/`, and not end with `/`. A mount with any other prefix SHALL fail the router's build with an error matching an exported invalid-prefix sentinel and the route-registration error, so a mount can never take over the router's handling of unknown paths.

#### Scenario: An empty prefix
- **WHEN** a handler is mounted under the empty prefix
- **THEN** building the router fails with an error matching the invalid-prefix sentinel and the route-registration error

#### Scenario: A prefix without a leading slash
- **WHEN** a handler is mounted under `health`
- **THEN** building the router fails with an error matching the invalid-prefix sentinel

#### Scenario: A prefix with a trailing slash
- **WHEN** a handler is mounted under `/health/`
- **THEN** building the router fails with an error matching the invalid-prefix sentinel

#### Scenario: Two mounts on one prefix
- **WHEN** two handlers are mounted under `/health` on the same server
- **THEN** building the router fails with an error matching the route-registration error

### Requirement: A function registers routes as a handler

A function taking a handler's route group SHALL be usable as a handler, registering the routes it adds as any handler does, with the same scope for its middleware.

#### Scenario: Routes from a function
- **WHEN** a server lists a function that registers `GET /healthz`
- **THEN** `GET /healthz` is served by the route it registered

### Requirement: Paginated offset handlers

A paginated offset handler SHALL resolve the page from the request's bound offset query with the endpoint's default page size and cap, run the handler's count, and then run its list for that page. It SHALL respond with status 200, the rows as the body and the pagination headers http/httppagination defines for an offset page with a total.

#### Scenario: A middle page
- **WHEN** the count returns 45 and a request asks for `page=2&per_page=20`
- **THEN** the list runs for page 2 with 20 rows at offset 20, and the response is a 200 whose body is the listed rows and whose headers report page 2 of 3 with previous page 1 and next page 3

#### Scenario: Defaults applied
- **WHEN** an endpoint with a default page size of 20 receives a request without `page` or `per_page`
- **THEN** the list runs for page 1 with 20 rows

### Requirement: Offset handlers skip the list past the last page

A paginated offset handler SHALL NOT run the list when the requested page starts at or past the count, and SHALL respond with an empty list and the headers of a page past the last.

#### Scenario: Page past the last
- **WHEN** the count returns 45 and a request asks for `page=9&per_page=20`
- **THEN** the list doesn't run, and the response is a 200 with an empty list and previous page 3

#### Scenario: Nothing matches
- **WHEN** the count returns 0
- **THEN** the list doesn't run, and the response is a 200 with an empty list reporting total 0

### Requirement: Paginated simple handlers

A paginated simple handler SHALL resolve the page from the request's bound offset query, pass it to the handler's list with a fetch size one more than the page size, run no count, and report a next page exactly when the list returns more rows than the page size. It SHALL respond with status 200, at most a page of rows as the body and the pagination headers http/httppagination defines for a simple offset page.

#### Scenario: Extra row present
- **WHEN** a page of 20 is requested and the list returns 21 rows
- **THEN** the body holds the first 20 rows and the headers report a next page and no total

#### Scenario: Exactly a page
- **WHEN** a page of 20 is requested and the list returns exactly 20 rows
- **THEN** the body holds the 20 rows and the headers report no next page

### Requirement: Paginated cursor handlers

A paginated cursor handler SHALL resolve the cursor page from the request's bound cursor query with the endpoint's crypt keyring, default page size and cap, run the handler's fetch for that page, build the neighbouring cursors from the rows with the handler's key function, and respond with status 200, the page's rows in forward sort order as the body and the pagination headers http/httppagination defines for a cursor page.

#### Scenario: First page
- **WHEN** a request without a cursor asks for a page of 20 and the fetch returns 21 rows
- **THEN** the body holds the first 20 rows and the headers carry a next cursor and no previous cursor

#### Scenario: Following the next link
- **WHEN** a request follows the first page's `next` link
- **THEN** the fetch receives the cursor page past the first page's last row, and the response carries both a previous and a next cursor

#### Scenario: Following the prev link
- **WHEN** a request follows a later page's `prev` link and the fetch returns its rows in reverse sort order, as a backward query does
- **THEN** the fetch receives a backward cursor page, and the body lists the rows in forward sort order

### Requirement: Handlers need usable page sizes

A paginated handler run with endpoint settings whose default page size is below 1, or whose cap is below the default, SHALL panic with a message naming the package and the helper, before resolving the page; the router's panic recovery renders it as a 500 problem.

#### Scenario: Sizes left unset
- **WHEN** an offset handler runs with settings that set neither a default page size nor a cap
- **THEN** it panics with a message starting `pagination: Offset:`, and no count or list runs

#### Scenario: Default above the cap
- **WHEN** a cursor handler runs with a default page size of 50 and a cap of 20
- **THEN** it panics with a message starting `pagination: Cursor:`

### Requirement: Response body options

A paginated handler SHALL respond with the page's rows as the body when given no body option. Given a page body option, it SHALL respond with what that option builds from the page's rows; given an item mapping option, it SHALL respond with the rows mapped one by one, in order. Given several body options, the last SHALL apply.

#### Scenario: Rows as they are
- **WHEN** a handler is given no body option
- **THEN** the body is the page's rows

#### Scenario: Whole-page body
- **WHEN** a handler is given a page body option building a list message from the rows
- **THEN** the body is that message, encoded by the codec the request negotiates

#### Scenario: Rows mapped
- **WHEN** a handler is given an item mapping option
- **THEN** the body is the page's rows, each mapped, in the page's order, and an empty page encodes as an empty list

#### Scenario: Last option applies
- **WHEN** a handler is given an item mapping option and then a page body option
- **THEN** the body is what the page body option builds

### Requirement: Paginated handler errors pass through

A paginated handler SHALL return, unchanged and without responding, every error from resolving the page, from the handler's count, list or fetch, and from building the paginator, so each renders as httprouter renders it today, without pagination headers. It SHALL NOT run the count, list or fetch when resolving the page fails. An error from responding, such as no codec able to encode the body, SHALL also be returned unchanged; the pagination headers already written stay on that problem response.

#### Scenario: Page size above the cap
- **WHEN** a request asks for more than the endpoint's cap
- **THEN** the response is http/httppagination's 422 `validation_failed` problem and the count, list and fetch don't run

#### Scenario: Invalid cursor
- **WHEN** a request sends a tampered cursor
- **THEN** the response is a 400 problem with code `invalid_cursor` and the fetch doesn't run

#### Scenario: Query fails
- **WHEN** the handler's list returns an error
- **THEN** the handler returns that error, no pagination headers are written, and it renders as a 500 problem

### Requirement: The route reaches the server metrics

When a request's context carries otelhttp's labeler, the router SHALL add `http.route` set to the matched route template to it, whether or not the request's span is recording, so the server's HTTP metrics carry the route even when a server middleware copied the request before the router, hiding the `req.Pattern` Echo sets. A request that matches no route SHALL add nothing to the labeler. The router SHALL take no tracer or meter provider.

#### Scenario: A matched route
- **WHEN** `GET /users/42` matches the route `/users/:id` on a server instrumented with a recording meter provider
- **THEN** the recorded `http.server.request.duration` carries `http.route=/users/:id`

#### Scenario: A request copied ahead of the router
- **WHEN** a server middleware copies the request with `WithContext` before the router, and `GET /users/42` matches `/users/:id` on a server instrumented with a recording meter provider
- **THEN** the recorded `http.server.request.duration` carries `http.route=/users/:id`

#### Scenario: An unsampled request
- **WHEN** a server middleware copies the request before the router, and `GET /users/42` matches `/users/:id` on a server whose tracer provider samples nothing and whose meter provider records
- **THEN** the recorded `http.server.request.duration` carries `http.route=/users/:id`

#### Scenario: An unknown path
- **WHEN** a request for a path no route matches reaches a router with no catch-all not-found route, on a server instrumented with a recording meter provider
- **THEN** the recorded `http.server.request.duration` carries no `http.route`

#### Scenario: A method not allowed
- **WHEN** `POST /users/42` reaches a router where only `GET /users/:id` is routed, on a server instrumented with a recording meter provider, so the response is 405
- **THEN** the recorded `http.server.request.duration` carries `http.route=/users/:id`, the route's template, as Echo sets it in `req.Pattern`

### Requirement: A rendered error's headers come from the error's own chain

A router rendering an error SHALL write the headers of the outermost error in the chain the handler returned that
carries them, as httpproblem writes them, whether that chain is plain, wraps or is wrapped by an Echo HTTP error, or
holds Echo's problem error or an error implementing Echo's problem-error interface. The problem's other members SHALL
render as before. An error carrying no headers SHALL render as before.

#### Scenario: A plain error carrying a header

- **WHEN** a handler returns an error carrying status 503 and `Retry-After: 30`
- **THEN** the response is a 503 problem with `Retry-After: 30`

#### Scenario: Headers around an Echo HTTP error

- **WHEN** a handler returns an error carrying `WWW-Authenticate: Bearer` that wraps Echo's unauthorized error
- **THEN** the response is a 401 problem with `WWW-Authenticate: Bearer`

#### Scenario: Headers around an Echo HTTP error with a message

- **WHEN** a handler returns an error carrying `WWW-Authenticate: Bearer` that wraps an Echo HTTP error with status 401
  and the message `token expired`
- **THEN** the response is a 401 problem with detail `token expired` and `WWW-Authenticate: Bearer`

#### Scenario: Headers around Echo's problem error

- **WHEN** a handler returns an error carrying `Retry-After: 5` that wraps Echo's problem error with status 429 and a
  detail
- **THEN** the response is 429 with that detail and `Retry-After: 5`

#### Scenario: Headers around Echo's problem-error interface

- **WHEN** a handler returns an error carrying `Retry-After: 5` that wraps an error implementing Echo's problem-error
  interface whose problem has status 503
- **THEN** the response is 503 with `Retry-After: 5`

#### Scenario: Headers around a problem-error interface returning no problem

- **WHEN** a handler returns an error carrying `Retry-After: 5` that wraps an error implementing Echo's problem-error
  interface whose problem is nil
- **THEN** the response is a 500 problem with `Retry-After: 5`

#### Scenario: An Echo HTTP error wrapping headers

- **WHEN** a handler returns an Echo HTTP error with status 401 wrapping an error carrying `WWW-Authenticate: Bearer`
- **THEN** the response is a 401 problem with `WWW-Authenticate: Bearer`

### Requirement: Cursor handlers need a keyring

A paginated cursor handler run with endpoint settings that have no keyring SHALL panic with a message naming the package and the helper, before resolving the page, so the wiring mistake surfaces on the first request; the router's panic recovery renders it as a 500 problem.

#### Scenario: No keyring
- **WHEN** a cursor handler runs with settings whose keyring is unset
- **THEN** it panics with a message starting `pagination: Cursor:`, and a request through a router gets a 500 problem

### Requirement: The body limit is a size

A router's body limit SHALL be a byte size in its settings, and a request body longer than it SHALL be rejected with a 413, however few bytes over.

#### Scenario: A body limit with a unit

- **GIVEN** a router whose settings set a body limit of 2 KiB
- **WHEN** a client posts a body of 2048 bytes, and then one of 2049 bytes
- **THEN** the first reaches the handler, and the second is rejected with a 413

### Requirement: A router's contract and tuning are developer settings

A router's settings SHALL hold its server's settings, its body limit and context timeout, CORS's allowed methods and headers, credentials, exposed headers and max age, and every CSRF setting but the cookie's domain and Secure flag and the trusted origins. Those three, CORS's switch and its origins SHALL stay operator config, and operator config SHALL hold no setting.

#### Scenario: The CSRF token under the developer's key
- **GIVEN** a router whose settings enable CSRF with the context key `token`
- **WHEN** a handler serves a GET request
- **THEN** it reads the request's CSRF token under `token`

#### Scenario: The server's settings ride along
- **WHEN** a router is built from settings that set its server's write timeout to 1s
- **THEN** its server serves with a 1s write timeout

#### Scenario: Not operator config
- **WHEN** the config file sets `body_limit`, `cors.allow_credentials`, `csrf.enabled` or `csrf.context_key` in a router's section
- **THEN** loading the config fails naming the key as unknown

### Requirement: Precognitive requests are validated without running the handler

On a route using the precognition middleware for a request type, a request whose `Precognition` header is exactly `true` SHALL be bound into a new value of that type through the router's binder, validated through the router's validators with the request's context, and answered without running the route's handler: a 204 with no body when it's valid, and the error binding or validation returned when it isn't. Middleware before it SHALL still run; route middleware listed after it SHALL NOT.

#### Scenario: A valid request
- **WHEN** the app lists httpnegotiation's and httpvalidation's core modules, a route for `POST /orders` uses the precognition middleware for a type whose `name` is required, and a request sends `Precognition: true` with a JSON body holding a name
- **THEN** the response is a 204 with no body and `Precognition-Success: true`, and the handler doesn't run

#### Scenario: An invalid request
- **WHEN** in that same app, that route receives a request sending `Precognition: true` with a JSON body without a name
- **THEN** the response is a 422 problem with code `validation_failed` and an entry with path `["name"]`, and the handler doesn't run

#### Scenario: A body that can't be bound
- **WHEN** in that same app, that route receives a request sending `Precognition: true` with malformed JSON
- **THEN** the response is a 400 problem with code `malformed_body`, and the handler doesn't run

#### Scenario: Earlier middleware runs
- **WHEN** the route's handler adds group middleware that refuses every request with a 401, and a request sends `Precognition: true`
- **THEN** the response is that middleware's 401, and nothing is validated

#### Scenario: Route middleware after it
- **WHEN** a route lists a middleware that records its calls after the precognition middleware, and receives a precognitive request and then a normal one
- **THEN** the recording middleware runs only for the normal request

### Requirement: Other requests reach the handler untouched

A request whose `Precognition` header is absent or holds anything but `true` SHALL reach the route's handler with its body unread by the precognition middleware, so the handler binds it once, as it would without the middleware.

#### Scenario: A normal request
- **WHEN** a route using the precognition middleware receives a request without `Precognition`, with a valid body
- **THEN** the handler runs, binds the whole body, and its response is sent

#### Scenario: Another value
- **WHEN** that route receives a request sending `Precognition: false`
- **THEN** the handler runs as it does for a normal request

### Requirement: Precognitive answers say so, and every answer varies on it

Every response the precognition middleware answers SHALL carry `Precognition: true`, and every response passing through the middleware, the handler's included, SHALL list `Precognition` in its `Vary` header, beside the values the handler or any other middleware lists.

#### Scenario: A precognitive failure
- **WHEN** a precognitive request fails validation
- **THEN** the 422 carries `Precognition: true` and `Vary: Precognition`

#### Scenario: The handler sets Vary
- **WHEN** a normal request reaches a handler that sets `Vary: Accept`
- **THEN** the response's `Vary` lists both `Accept` and `Precognition`, and it carries no `Precognition` header

### Requirement: Validate-Only limits the answer to the fields it lists

A precognitive request with a `Precognition-Validate-Only` header, empty or not, SHALL be answered as if only the entries whose path matches one of its comma-separated patterns had failed, and as valid when none is left; without the header, nothing is filtered. A pattern in dot or bracket syntax SHALL match a path of the same length, segment by segment, comparing segment text whatever its kind, with `*` matching any one segment. Entries without a path SHALL be left out.

#### Scenario: One field listed
- **WHEN** a precognitive request lists `name`, and fails validation on `name` and `email`
- **THEN** the response is a 422 whose only entry has path `["name"]`

#### Scenario: The listed fields are valid
- **WHEN** a precognitive request lists `name`, and fails validation only on `email`
- **THEN** the response is the 204 with `Precognition-Success: true`

#### Scenario: A wildcard in either syntax
- **WHEN** a precognitive request lists `items.*.qty` or `items[*].qty`, and fails validation on the `qty` of `items` element 3
- **THEN** the response is a 422 with the entry whose path is `["items", 3, "qty"]`

#### Scenario: A map key holding dots
- **WHEN** a precognitive request lists `labels[app.kubernetes.io/name]`, and fails validation on that key of `labels`
- **THEN** the response is a 422 with the entry whose path is `["labels", "app.kubernetes.io/name"]`

#### Scenario: An integer map key
- **WHEN** a precognitive request lists `slots.3`, and fails validation on key 3 of an int-keyed map `slots`
- **THEN** the response is a 422 with the entry whose path is `["slots", "3"]`

#### Scenario: A shorter pattern
- **WHEN** a precognitive request lists `items`, and fails validation only on the `qty` of `items` element 0
- **THEN** the response is the 204, since `items` doesn't match the longer path

#### Scenario: An entry without a path
- **WHEN** a precognitive request lists `name`, and fails validation on `name` and on a rule checking the value as a whole
- **THEN** the response is a 422 whose only entry has path `["name"]`

#### Scenario: Nothing listed
- **WHEN** a precognitive request sends an empty `Precognition-Validate-Only`, and fails validation
- **THEN** the response is the 204

#### Scenario: No header
- **WHEN** a precognitive request sends no `Precognition-Validate-Only`, and fails validation on `name` and `email`
- **THEN** the response is a 422 with both entries

### Requirement: A malformed Validate-Only pattern is the client's error

A precognitive request whose `Precognition-Validate-Only` holds a non-empty pattern that isn't a dot or bracket path, such as one with an empty segment or an unclosed bracket, SHALL be answered with a 400 problem with code `invalid_validate_only` naming the pattern, carrying `Precognition: true`, and matching an exported sentinel, without validating. Empty entries between commas SHALL be ignored.

#### Scenario: An unclosed bracket
- **WHEN** a precognitive request lists `items[0.qty`
- **THEN** the response is a 400 problem with code `invalid_validate_only` naming that pattern, and nothing is validated

#### Scenario: An empty entry
- **WHEN** a precognitive request lists `name,,email`
- **THEN** it's answered as if it listed `name` and `email`

### Requirement: Rules can tell a precognitive validation

The context custom rules receive SHALL report a precognitive validation as precognitive while the precognition middleware validates a precognitive request, and SHALL NOT on any other validation, the handler's own included, so a rule can skip costly work while the user is filling in a form.

#### Scenario: A rule skipping a lookup
- **WHEN** a custom rule skips its lookup on a precognitive validation, and a route using the precognition middleware receives a precognitive request and then a normal one
- **THEN** the lookup runs only for the normal request

### Requirement: Middleware can tell a precognition request

A check on a request SHALL report whether it asks for precognition, its `Precognition` header being exactly `true`, so middleware running before the route's, such as a rate limiter's key function, can treat precognitive requests apart.

#### Scenario: A precognition request
- **WHEN** a request sends `Precognition: true`
- **THEN** the check reports true

#### Scenario: Any other value
- **WHEN** a request sends `Precognition: TRUE`, or no `Precognition` header
- **THEN** the check reports false

### Requirement: The request type isn't a pointer

The precognition middleware SHALL take the type the handler binds into, without its pointer. A route using it with a pointer type SHALL fail the router's build, naming the type, rather than binding into a pointer to a pointer.

#### Scenario: A pointer type
- **WHEN** a handler registers a route using the precognition middleware for `*CreateOrder`
- **THEN** the router's build fails with a route registration error naming `*CreateOrder`

### Requirement: Errors that render as a 5xx are logged

The router SHALL log one record at Error, through the app's logger with the request's context, for each error the chain
returns that renders as a 5xx, whether or not the request's span records, and none for one that renders with any other
status. Recovered panics, and errors a disconnect causes, have requirements of their own. The record SHALL carry the
server's name and the matched route's template when there are any, the method, the status the client received, and the
error's text.

#### Scenario: A plain error
- **WHEN** the handler of `GET /users/:id` on server `api` returns `errors.New("db password rejected")` for
  `GET /users/42`, in an app with no telemetry
- **THEN** one Error record carries `server=api`, `method=GET`, `route=/users/:id`, `status=500` and the error's text

#### Scenario: A chosen status with a hidden cause
- **WHEN** a handler returns an HTTP error with status 503 and a message, wrapping `connection refused`
- **THEN** one Error record carries `status=503` and an error text that includes `connection refused`

#### Scenario: The router's own timeout
- **WHEN** a handler returns its context's error after the context timeout, while the client is still waiting
- **THEN** the response is a 503, and one Error record carries `status=503`

#### Scenario: A failing not-found handler
- **WHEN** a request matches no route, and the not-found handler an app registered returns a plain error
- **THEN** one Error record carries `status=500`, the method and the error's text, and no route

#### Scenario: A client error
- **WHEN** a handler returns an HTTP error with status 404, or a request matches no route
- **THEN** nothing is logged at Error

### Requirement: Errors after the response was sent are logged

An error that would have rendered with a 5xx status SHALL be logged the same way when the response was already sent,
carrying the status that was sent, unless a disconnect caused it.

#### Scenario: A failure part-way through a response
- **WHEN** a handler writes a 200 response and part of its body, then returns `errors.New("reading rows")`, and the
  client is still connected
- **THEN** one Error record carries `status=200` and the error's text

#### Scenario: An error a middleware already rendered
- **WHEN** a middleware renders a handler's 404 through the router's error handler, then returns the same error
- **THEN** nothing is logged at Error

### Requirement: Errors a disconnect causes aren't logged

Once the request's context has been cancelled, as net/http does when the client disconnects, an error matching
`context.Canceled`, or any error returned after the response was sent, SHALL NOT be logged. Every other error SHALL be
logged as if the client were there, and so SHALL one matching `os.ErrDeadlineExceeded`, the server's own limit on the
connection. A span that records SHALL still record each of them.

#### Scenario: A cancelled query
- **WHEN** a client disconnects while a handler waits on a query, and the handler returns the query's
  `context.Canceled`
- **THEN** nothing is logged at Error

#### Scenario: A write to a closed connection
- **WHEN** a client disconnects part-way through a streamed response, and the handler returns the failed write's error
- **THEN** nothing is logged at Error

#### Scenario: A real failure after the client left
- **WHEN** a client disconnects, and the handler then returns `errors.New("disk full")` without having written anything
- **THEN** one Error record carries that text

#### Scenario: A response cut by the write timeout
- **WHEN** a handler streams a 200 over HTTP/1.1 past the server's write timeout to a client that is still connected,
  and returns the failed write's error
- **THEN** one Error record carries `status=200` and the error's text

#### Scenario: A deadline set ahead of the router
- **WHEN** middleware ahead of the router gave the request a deadline, and a handler returns its context's error once
  it has passed
- **THEN** it is logged at Error

### Requirement: A panic's record names the request

The record of a recovered panic SHALL carry the request's method, and the matched route's template when there is one,
beside its error, stack and server. It SHALL be logged whatever status the panic renders with and whether or not the
client has disconnected, and SHALL be the only record logged at Error for the request.

#### Scenario: A panicking handler
- **WHEN** the handler of `GET /users/:id` panics for `GET /users/42`
- **THEN** one Error record is logged, carrying the stack, `method=GET` and `route=/users/:id`

#### Scenario: A panic with a client error
- **WHEN** a handler panics with an error that renders as a 404
- **THEN** one Error record carries the stack

#### Scenario: A panic after a disconnect
- **WHEN** a client disconnects and the handler then panics
- **THEN** one Error record carries the stack

### Requirement: The matched route is reported to the request's record

When a request's context carries httpserver's request record, the router SHALL report the matched route's template and
its path values, by name and in the route's order, before the route's handler or any middleware after routing runs. The
values SHALL stay correct after the request has been handled. A request that matches no route, a method not allowed
included, SHALL report nothing.

#### Scenario: A matched route
- **WHEN** `GET /users/42/posts/7` matches `/users/:id/posts/:post`
- **THEN** the record holds that template, `id` as `42` and `post` as `7`

#### Scenario: A request the router rejects
- **WHEN** a matched request's body is over the body limit, so the router answers 413 without running the handler
- **THEN** the record holds the matched route

#### Scenario: A method not allowed
- **WHEN** `POST /users` arrives and only `GET /users` is routed
- **THEN** the record holds no route

#### Scenario: Values after the request
- **WHEN** a middleware reads the record of `/users/42` after the router has gone on to serve `/users/43`
- **THEN** it reads `id` as `42`

#### Scenario: A mounted handler
- **WHEN** a request for `/files/a/b` reaches a handler mounted under `/files`
- **THEN** the record holds the route `/files/*`, with `*` as `a/b`
