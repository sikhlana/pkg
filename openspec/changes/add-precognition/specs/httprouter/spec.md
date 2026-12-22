## ADDED Requirements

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
