# Spec Delta

## ADDED Requirements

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
