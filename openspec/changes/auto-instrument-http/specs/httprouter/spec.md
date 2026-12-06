# Spec Delta

## ADDED Requirements

### Requirement: The route reaches the server metrics

When a request's context carries otelhttp's labeler, the router SHALL add `http.route` set to the matched route template to it, whether or not the request's span is recording, so the server's HTTP metrics carry the route. A request that matches no route SHALL add nothing. The router SHALL take no tracer or meter provider.

#### Scenario: A matched route
- **WHEN** `GET /users/42` matches the route `/users/:id` on a server instrumented with a recording meter provider
- **THEN** the recorded `http.server.request.duration` carries `http.route=/users/:id`

#### Scenario: An unsampled request
- **WHEN** `GET /users/42` matches `/users/:id` on a server whose tracer provider samples nothing and whose meter provider records
- **THEN** the recorded `http.server.request.duration` carries `http.route=/users/:id`

#### Scenario: No matching route
- **WHEN** a request matches no route on a server instrumented with a recording meter provider
- **THEN** the recorded `http.server.request.duration` carries no `http.route`
