# Spec Delta

## ADDED Requirements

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

## MODIFIED Requirements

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
