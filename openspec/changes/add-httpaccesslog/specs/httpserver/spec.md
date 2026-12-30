# Spec Delta

## ADDED Requirements

### Requirement: Layers inside a server can report what a request was

A middleware SHALL be able to put a record on a request's context that the layers inside it, a router or an RPC server,
report the matched route with its path values, or the RPC's procedure, code and HTTP equivalent, to. The middleware
SHALL read what was reported once the request has been handled, however deep the layer was and whether or not another
middleware copied the request in between. A later report of the same kind SHALL replace an earlier one.

#### Scenario: A route reported from inside
- **WHEN** a middleware puts a record on the request's context, a second middleware copies the request, and the handler
  reports the route `/users/:id` with `id` as `42`
- **THEN** the first middleware reads that route and value after the handler returns

#### Scenario: Nothing reported
- **WHEN** no layer reports anything for a request
- **THEN** the middleware reads that there is no route and no RPC

#### Scenario: A handler still running
- **WHEN** a timeout middleware answers for a handler that is still running, and the handler then reports its route while
  the outer middleware reads the record
- **THEN** neither fails, and no data race occurs

### Requirement: Reporting is off unless something asks for it

A server SHALL NOT put a record on a request's context itself, and a layer SHALL be able to tell that there is none, so a
request nobody records costs a layer one context lookup.

#### Scenario: No record
- **WHEN** a request is served with no middleware that records it
- **THEN** a layer inside the server finds no record, and the request is handled as usual
