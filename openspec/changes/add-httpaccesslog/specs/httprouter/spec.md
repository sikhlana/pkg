# Spec Delta

## ADDED Requirements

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
