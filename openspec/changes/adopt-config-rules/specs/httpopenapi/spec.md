## MODIFIED Requirements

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
