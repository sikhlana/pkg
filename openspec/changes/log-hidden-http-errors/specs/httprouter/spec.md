# Spec Delta

## ADDED Requirements

### Requirement: Errors that render as a 5xx are logged

The router SHALL log one record at Error, through the app's logger with the request's context, for each error the chain
returns that renders as a 5xx, whether or not the request's span records, and none for one that renders with any other
status. Recovered panics, and errors a disconnect causes, have requirements of their own. The record SHALL carry the
server's name and the matched route's template when there are any, the method, the status the client received, and the
error's text.

#### Scenario: A plain error
- **WHEN** the handler of `GET /users/:id` on server `api` returns `errors.New("db password rejected")` for
  `GET /users/42`, in an app with no telemetry
- **THEN** one Error record carries `server=api`, `method=GET`, `route=/users/:id`, `status=500` and the error's text

#### Scenario: A chosen status with a hidden cause
- **WHEN** a handler returns an HTTP error with status 503 and a message, wrapping `connection refused`
- **THEN** one Error record carries `status=503` and an error text that includes `connection refused`

#### Scenario: The router's own timeout
- **WHEN** a handler returns its context's error after the context timeout, while the client is still waiting
- **THEN** the response is a 503, and one Error record carries `status=503`

#### Scenario: A failing not-found handler
- **WHEN** a request matches no route, and the not-found handler an app registered returns a plain error
- **THEN** one Error record carries `status=500`, the method and the error's text, and no route

#### Scenario: A client error
- **WHEN** a handler returns an HTTP error with status 404, or a request matches no route
- **THEN** nothing is logged at Error

### Requirement: Errors after the response was sent are logged

An error that would have rendered with a 5xx status SHALL be logged the same way when the response was already sent,
carrying the status that was sent, unless a disconnect caused it.

#### Scenario: A failure part-way through a response
- **WHEN** a handler writes a 200 response and part of its body, then returns `errors.New("reading rows")`, and the
  client is still connected
- **THEN** one Error record carries `status=200` and the error's text

#### Scenario: An error a middleware already rendered
- **WHEN** a middleware renders a handler's 404 through the router's error handler, then returns the same error
- **THEN** nothing is logged at Error

### Requirement: Errors a disconnect causes aren't logged

Once the request's context has been cancelled, as net/http does when the client disconnects, an error matching
`context.Canceled`, or any error returned after the response was sent, SHALL NOT be logged. Every other error SHALL be
logged as if the client were there, and so SHALL one matching `os.ErrDeadlineExceeded`, the server's own limit on the
connection. A span that records SHALL still record each of them.

#### Scenario: A cancelled query
- **WHEN** a client disconnects while a handler waits on a query, and the handler returns the query's
  `context.Canceled`
- **THEN** nothing is logged at Error

#### Scenario: A write to a closed connection
- **WHEN** a client disconnects part-way through a streamed response, and the handler returns the failed write's error
- **THEN** nothing is logged at Error

#### Scenario: A real failure after the client left
- **WHEN** a client disconnects, and the handler then returns `errors.New("disk full")` without having written anything
- **THEN** one Error record carries that text

#### Scenario: A response cut by the write timeout
- **WHEN** a handler streams a 200 over HTTP/1.1 past the server's write timeout to a client that is still connected,
  and returns the failed write's error
- **THEN** one Error record carries `status=200` and the error's text

#### Scenario: A deadline set ahead of the router
- **WHEN** middleware ahead of the router gave the request a deadline, and a handler returns its context's error once
  it has passed
- **THEN** it is logged at Error

### Requirement: A panic's record names the request

The record of a recovered panic SHALL carry the request's method, and the matched route's template when there is one,
beside its error, stack and server. It SHALL be logged whatever status the panic renders with and whether or not the
client has disconnected, and SHALL be the only record logged at Error for the request.

#### Scenario: A panicking handler
- **WHEN** the handler of `GET /users/:id` panics for `GET /users/42`
- **THEN** one Error record is logged, carrying the stack, `method=GET` and `route=/users/:id`

#### Scenario: A panic with a client error
- **WHEN** a handler panics with an error that renders as a 404
- **THEN** one Error record carries the stack

#### Scenario: A panic after a disconnect
- **WHEN** a client disconnects and the handler then panics
- **THEN** one Error record carries the stack
