## ADDED Requirements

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
