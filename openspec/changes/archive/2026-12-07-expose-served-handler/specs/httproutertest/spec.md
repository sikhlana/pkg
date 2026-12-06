# Spec Delta

## MODIFIED Requirements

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
