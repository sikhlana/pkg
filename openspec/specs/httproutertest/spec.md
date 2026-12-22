# httproutertest Specification

## Purpose

Serves an httprouter server's production handler in-process for handler tests, built from the same modules the app lists, so a test exercises the boundary the app really runs instead of one it assembled by hand.

## Requirements

### Requirement: A named server is served as the app wires it
Given a server's name and the fx options a test passes, the harness SHALL serve the handler httpserver would serve for that server: the router with its codecs, validators, problem rendering and route middleware, wrapped in the server's httpserver middleware and telemetry, with each request carrying the server's client IP resolver as httpserver gives it. It SHALL bind no socket, and SHALL add no module of its own: the test lists httpserver's, httprouter's and the plug-in modules as the app does.

#### Scenario: Production wiring
- **GIVEN** a server `api` whose module registers `GET /sites` and an httpserver middleware that sets a response header
- **WHEN** a test builds the harness for `api` from that module, the app's plug-in modules, the server's config and a fake store, and sends `GET /sites`
- **THEN** it gets the handler's response, with the middleware's header set

#### Scenario: App plug-ins apply
- **GIVEN** the test lists httpvalidation's module, and the route binds a struct with a `required` field
- **WHEN** the test sends a body without that field
- **THEN** it gets the 422 validation problem the app would render

#### Scenario: Client IP through trusted proxies
- **GIVEN** a server whose config trusts `10.0.0.0/8` and a route answering with `c.RealIP()`
- **WHEN** a test sends a request from remote address `10.1.2.3:1234` with `X-Forwarded-For: 203.0.113.7`
- **THEN** the route answers `203.0.113.7`, as the server would in production

#### Scenario: No socket
- **WHEN** a test builds the harness for a server whose config names a port in use
- **THEN** the harness serves it, without binding that port

#### Scenario: A traced handler test
- **GIVEN** a server `api` whose module registers `GET /users/:id`, and a recording tracer provider among the test's options
- **WHEN** a test builds the harness for `api` and sends `GET /users/42`
- **THEN** the provider records a server span named `GET /users/:id`

#### Scenario: A public server
- **GIVEN** a server whose config sets `public_endpoint`, and a recording tracer provider and the W3C propagator among the test's options
- **WHEN** a test builds the harness for that server and sends a request carrying a sampled `traceparent` with trace id T
- **THEN** the recorded server span has a trace id other than T

#### Scenario: The trusted client address on the span
- **GIVEN** a server whose config trusts `10.0.0.0/8`, and a recording tracer provider among the test's options
- **WHEN** a test sends a request from remote address `10.1.2.3:1234` with `X-Forwarded-For: 203.0.113.7, 198.51.100.4`
- **THEN** the recorded server span's `client.address` is `198.51.100.4`, not the first entry otelhttp would take unchecked

### Requirement: One handler can be served without its module
The harness SHALL serve a single handler constructor on a server of its own, built from a zero router spec, an empty config with default settings, and the fx options the test passes, so a handler can be tested without its package's module.

#### Scenario: Single handler
- **WHEN** a test serves one handler constructor with its fake dependency and httpserver's, httprouter's and httpnegotiation's modules, and sends a request to its route
- **THEN** it gets the handler's response, negotiated through the app's codecs

### Requirement: The app lives for the test
The harness SHALL start the fx app before the test sends requests and stop it when the test ends. A failure to build or start it SHALL fail the test with fx's error, as SHALL a name with no server among the options.

#### Scenario: Stopped at the end
- **WHEN** a test that built the harness ends
- **THEN** the app's stop hooks have run

#### Scenario: Unknown server
- **WHEN** a test builds the harness for `admin` and its options declare only `api`
- **THEN** the test fails, naming `admin`

#### Scenario: Missing dependency
- **WHEN** a handler constructor needs a dependency the options don't provide
- **THEN** the test fails with fx's missing-dependency error

### Requirement: Request bodies are encoded through the app's codecs
A `string`, `[]byte` or `io.Reader` body SHALL be sent unchanged, with the content type the test sets. Any other body SHALL be encoded by the first app codec that can encode it, with that codec's content type, unless the test sets one, which picks the first codec claiming it that can encode the body. A body no codec can encode SHALL fail the test. A request without a body SHALL have no content type, and `Accept` SHALL stay unset unless the test sets it.

#### Scenario: Struct body
- **GIVEN** an app with httpnegotiation's core codecs
- **WHEN** a test sends a struct body
- **THEN** the request carries it as JSON with JSON's content type

#### Scenario: Codec order
- **GIVEN** an app with a codec claiming `application/x-test` ahead of httpnegotiation's JSON, that encodes only one type
- **WHEN** a test sends a value of that type, and then a plain struct
- **THEN** the first request carries `application/x-test`, and the second JSON

#### Scenario: Chosen content type
- **WHEN** a test sends the codec's type with the content type `application/json`
- **THEN** the request carries it as JSON

#### Scenario: Raw body
- **WHEN** a test sends the string `{"domain":` with content type `application/json`
- **THEN** the request carries those bytes unchanged, and the test gets the app's 400 problem

#### Scenario: Unencodable body
- **GIVEN** an app whose only codec encodes one type
- **WHEN** a test sends a plain struct
- **THEN** the test fails, naming the body's type

### Requirement: Responses are decoded by their content type
Decoding a response SHALL use the first app codec claiming the response's content type that can decode into the target. A response whose content type no codec claims, one whose claiming codecs can't decode into the target, and one that doesn't decode SHALL fail the test, showing the status and the body.

#### Scenario: Codec response
- **WHEN** a test decodes an `application/x-test` response into the test codec's type
- **THEN** the value holds the response's content

#### Scenario: Unclaimed type
- **WHEN** a test decodes an `application/xml` response, which httpnegotiation's core codecs don't claim
- **THEN** the test fails, showing the status and the body

#### Scenario: Claimed but not decodable into the target
- **WHEN** a test decodes a `text/plain` response, which the core module's text codec claims, into a target without a body field
- **THEN** the test fails, showing the status and the body

### Requirement: Problems and validation entries can be read
Reading a problem SHALL check the response's content type is `application/problem+json` and decode it into a problem with its defined members and extensions. Reading validation entries SHALL also check the code is `validation_failed`, and return the `errors` member's entries with their path (each segment keeping its kind), location, rule and parameter. A response that isn't such a problem SHALL fail the test, showing the status and the body.

#### Scenario: Conflict problem
- **WHEN** a handler returns an error rendering as a 409 problem with code `site_exists`
- **THEN** reading the problem gives status 409 and code `site_exists`

#### Scenario: Validation entries
- **WHEN** a request fails validation on `domain`'s `required` rule
- **THEN** reading the validation entries gives one entry with path `["domain"]`, location `body` and rule `required`

#### Scenario: A nested entry
- **WHEN** a request fails validation on the `qty` of the second element of `items`
- **THEN** reading the validation entries gives an entry whose path is `items`, the index 1 and `qty`, with the index read back as an index

#### Scenario: Not a problem
- **WHEN** a test reads a problem from a 200 JSON response
- **THEN** the test fails, showing the status and the body

### Requirement: Requests can carry headers, cookies and negotiation choices
A request SHALL be able to carry headers, cookies, an `Accept` header, a content type and a remote address set by the test, applied after the harness's own so the test's win. Each request SHALL carry the calling test's context values, without its cancellation, so a request sent from the test's cleanup still arrives live.

#### Scenario: Header and Accept
- **WHEN** a test sends a request with an `Authorization` header and `Accept: application/json` for a route responding with the test codec's type
- **THEN** the handler sees the header, and the response is JSON
