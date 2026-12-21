# Spec Delta

## MODIFIED Requirements

### Requirement: Under fx every named client sends through the fake

Wired into an fx app, a fake SHALL decorate httpclient's Provider so every client it builds, named httpclient clients and the REST clients over them included, sends through the fake. The real Provider SHALL still build each client from its spec, so an invalid config or invalid settings fail as in production. Each client's middleware SHALL run around the fake on every attempt. The fake SHALL use the app's codec group, decorations included.

#### Scenario: Middleware runs around the fake

- **GIVEN** a named client with a middleware that sets a header
- **WHEN** the client sends a request the fake answers
- **THEN** the record carries the header

#### Scenario: Retries above the client reach the fake

- **GIVEN** a named client with a middleware that resends once on a 503, and a sequence answering 503 then 200
- **WHEN** the client sends a GET
- **THEN** it gets 200 and the fake recorded two requests

#### Scenario: Invalid config still fails

- **WHEN** a named client is provided with a spec whose settings set a negative timeout, in an app wired with a fake
- **THEN** startup fails with httpclient's error naming `Settings.Timeout`, as it would without the fake
