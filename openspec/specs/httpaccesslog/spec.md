# httpaccesslog Specification

## Purpose

Writes one log line for each request a chosen server handles, HTTP or gRPC, filtered by status and safe to keep: values
from the URL are masked unless the developer has named them as safe to show.

## Requirements

### Requirement: A line is logged for each request

On a server the middleware is added to, each request SHALL log one record through the app's logger, once the request
has been handled, with the request's context. The record SHALL carry the server's name, the method, the status,
the duration, the size of the response body, the client IP as the server's trusted proxies resolve it, and the user
agent when one was sent.

#### Scenario: A handled request
- **WHEN** server `public` has the middleware and answers `GET /ping` with a 200 and a 4-byte body
- **THEN** one Info record carries `server=public`, `method=GET`, `status=200`, `response_size=4`, a duration and the
  client IP

#### Scenario: A status set too late
- **WHEN** a handler flushes its response, so a 200 goes out, and then sets the status 500
- **THEN** one record carries `status=200`

#### Scenario: A proxied response that fails before it starts
- **WHEN** a handler copies an upstream body to its response, the copy fails before its first byte, and the handler then
  answers 502
- **THEN** one record carries `status=502`

#### Scenario: A request refused by other middleware
- **WHEN** an auth middleware of default order on the same server answers a request with a 401
- **THEN** one record carries `status=401`, with no route

#### Scenario: A panic recovered by other middleware
- **WHEN** a recovery middleware on the same server, of order -1000, turns a handler's panic into a 500
- **THEN** one record carries `status=500`

#### Scenario: An error after a hijack
- **WHEN** a handler hijacks its connection, writes a WebSocket handshake to it, and answers 500 once its client has left
- **THEN** one record is logged, and its status isn't 500

#### Scenario: A streamed response
- **WHEN** a handler streams events for a minute and returns
- **THEN** one record is logged when it returns, with a duration of about a minute, and none before

#### Scenario: A traced request
- **WHEN** the server is instrumented and the app's log middleware adds trace ids
- **THEN** the record carries the trace id of the request's span

### Requirement: Only the chosen servers are logged

Requests to a server the middleware wasn't added to SHALL NOT be logged by it.

#### Scenario: Two servers
- **WHEN** an app adds the middleware to `public` and not to `private`, and each handles a request
- **THEN** one record is logged, for `public`

### Requirement: The operator chooses the lowest status logged

With `min_status` set, a request whose status is below it SHALL NOT be logged. Unset, or zero, every request SHALL be
logged. A value that isn't zero or from 100 to 599 SHALL fail startup, naming its key.

#### Scenario: Server errors only
- **WHEN** `min_status` is 500 and a server answers requests with 200, 404 and 503
- **THEN** one record is logged, with `status=503`

#### Scenario: Unset
- **WHEN** `min_status` isn't set and a server answers a request with a 200
- **THEN** it is logged

#### Scenario: An impossible status
- **WHEN** `min_status` is 5
- **THEN** startup fails with an error naming `min_status`

### Requirement: The operator chooses the level

Every record SHALL be logged at the level `level` names, and at Info when it's unset, whatever the request's status. A
value that names no level SHALL fail startup, naming its key.

#### Scenario: Unset
- **WHEN** `level` isn't set and a server answers requests with a 200 and a 500
- **THEN** both are logged at Info

#### Scenario: Hidden in production
- **WHEN** `level` is `debug`, the app logs at Info, and a server answers a request
- **THEN** no record of it is written

#### Scenario: Brought back for one run
- **WHEN** `level` is `debug`, the app is started with its debug flag, and a server answers a request
- **THEN** it is logged, at Debug

#### Scenario: Not a level
- **WHEN** `level` is `loud`
- **THEN** startup fails with an error naming `level`

### Requirement: The route is logged, never the path

A request whose route was reported to httpserver's request record, as httprouter reports each one it matches, SHALL log
the route's template and its path values by name. The request's path itself SHALL NOT be logged, whether or not a route
was.

#### Scenario: A matched route
- **WHEN** `GET /reset/8F3A1C` matches the route `/reset/:token`
- **THEN** the record carries `route=/reset/:token` and `token` as `***` among its params, and `8F3A1C` appears nowhere
  in it

#### Scenario: No route
- **WHEN** `GET /reste/8F3A1C` matches no route
- **THEN** the record carries `status=404`, no route and no params, and `8F3A1C` appears nowhere in it

#### Scenario: A router that reports nothing
- **WHEN** a server's handler is an `http.ServeMux`, and `GET /reset/8F3A1C` matches its pattern `/reset/{token}`
- **THEN** the record carries its status, no route and no params, and `8F3A1C` appears nowhere in it

### Requirement: Values are masked unless their name is listed

Every path value and query value SHALL be logged as `***` unless the developer listed its name as safe to show, for
that server or for the route that served the request. Names SHALL match exactly. Query names SHALL be logged as sent.

#### Scenario: Nothing listed
- **WHEN** a server lists no names and receives `GET /users/42?page=2`, routed as `/users/:id`
- **THEN** the record's params hold `id` as `***`, and its query is `page=***`

#### Scenario: Listed names
- **WHEN** a server lists `id` and `page` and receives `GET /users/42?page=2&email=a@b.c`
- **THEN** the record's params hold `id` as `42`, and its query is `page=2&email=***`

#### Scenario: A mounted handler's path
- **WHEN** a request for `/files/reports/8F3A1C` reaches a handler mounted under `/files`, on a server listing no names
- **THEN** the record carries the route `/files/*`, with the rest of the path as `***`

### Requirement: A handler lists safe names for its own routes

A handler SHALL be able to list names as safe to show for all its Echo routes or for one of them, and any handler SHALL be
able to list them for the request it's serving. They SHALL apply beside the server's own, only to requests that reached
the point where they're listed, and only to the values of the route that was matched there. An empty name SHALL be
ignored.

#### Scenario: Two handlers sharing a name
- **WHEN** one handler lists `id` for its routes and another lists nothing, and a server receives `GET /users/42`, routed
  to the first as `/users/:id`, and `GET /invites/8F3A1C`, routed to the second as `/invites/:id`
- **THEN** the first record's params hold `id` as `42`, and the second's as `***`

#### Scenario: One route
- **WHEN** a handler lists `page` for its route `/users/:id/posts` alone, and requests to that route and to `/users/:id`
  both carry `?page=2`
- **THEN** the first record's query is `page=2`, and the second's is `page=***`

#### Scenario: Beside the server's names
- **WHEN** a server lists `page`, a handler lists `id`, and a request to it carries both and a `token`
- **THEN** the record shows `page` and `id`, and `token` as `***`

#### Scenario: A router inside another
- **WHEN** a handler lists `id` for its route `/tenants/:id/*`, which hands the request to a second router whose route
  `/invites/:id` lists nothing, and the request's invitation is `8F3A1C`
- **THEN** the record carries the route `/invites/:id`, its params hold `id` as `***`, and `8F3A1C` appears nowhere in it

#### Scenario: Refused on the way
- **WHEN** a guard on a route refuses a request before the names listed after it on that route
- **THEN** the record's values of those names are `***`

#### Scenario: A handler outside Echo
- **WHEN** an `http.ServeMux` handler lists `page` for the request it's serving, which carries `?page=2&token=abc`
- **THEN** the record's query is `page=2&token=***`

### Requirement: Listing names never affects a request

Listing names SHALL do nothing on a server with no access log, or one whose level the app's logger doesn't handle, and
SHALL be safe in a handler still running after its request was logged.

#### Scenario: No access log
- **WHEN** a handler that lists `id` serves a request on a server without the middleware
- **THEN** the request is handled as if it listed nothing

#### Scenario: A handler that outlives its timeout
- **WHEN** a timeout middleware answers for a handler, the request is logged, and the handler then lists `id`
- **THEN** neither fails, no data race occurs, and the record written keeps `id` as `***`

### Requirement: An RPC is logged by its procedure and code

A call that reaches a gRPC server's interceptors SHALL log the procedure without its leading slash and the code the
client received, by its gRPC name. Its status SHALL be the code's HTTP equivalent, whichever protocol carried the call,
and `min_status` SHALL apply to it. A call refused before them SHALL be logged as the HTTP response it got.

#### Scenario: A failed gRPC call
- **WHEN** `min_status` is 500 and a gRPC call to `/acme.v1.SitesService/Get` fails with `Internal`, sent as an HTTP 200
- **THEN** one record carries `procedure=acme.v1.SitesService/Get`, `code=INTERNAL` and `status=500`

#### Scenario: A client's fault
- **WHEN** `min_status` is 500 and a gRPC call fails with `NotFound`
- **THEN** nothing is logged

#### Scenario: A successful call
- **WHEN** `min_status` isn't set and a gRPC call succeeds
- **THEN** one record carries `code=OK` and `status=200`

#### Scenario: A call refused before the interceptors
- **WHEN** `min_status` isn't set and a gRPC call arrives with a deadline that has already passed, answered with an HTTP
  200 whose trailers say `DEADLINE_EXCEEDED`
- **THEN** one record carries `status=200`, with no procedure and no code

### Requirement: A line holds nothing else from the request

A record SHALL NOT carry a request or response body, a gRPC message's fields, any header but the user agent, or the text
of an error.

#### Scenario: A request with credentials
- **WHEN** a request with `Authorization`, `Cookie` and `Referer` headers and a JSON body fails with a 500
- **THEN** its record holds none of their values, nor the error's text

### Requirement: An aborted request is logged whatever min_status is

A request whose handling ends in a panic that leaves the middleware SHALL be logged at the operator's level whatever
`min_status` is, marked as aborted, with a status only when one had been sent. The panic SHALL carry on unchanged.

#### Scenario: Aborted before a response
- **WHEN** `min_status` is 500 and a handler panics with `http.ErrAbortHandler` before writing anything
- **THEN** one record carries `aborted=true` and no status, and net/http aborts the response as it would without the
  middleware

#### Scenario: Aborted part-way
- **WHEN** a handler writes part of a body without setting a status, or only flushes, then panics with
  `http.ErrAbortHandler`
- **THEN** one record carries `aborted=true` and `status=200`, the status that was sent

### Requirement: Requests are served as they are without it

The middleware SHALL NOT change what a handler can do with its response or what net/http does after it: flushing,
hijacking, extending deadlines and removing an upload's temporary files SHALL work as without it. Nor SHALL it change
the server span's name or attributes.

#### Scenario: A handler extending its deadline
- **WHEN** a handler sets its write deadline through `http.ResponseController` and flushes part of a response
- **THEN** both succeed, and the client receives the part at once

#### Scenario: An upload's temporary files
- **WHEN** a handler parses a multipart form large enough to spill to disk
- **THEN** its temporary files are gone once the request ends

#### Scenario: The span's name
- **WHEN** a request is routed by `http.ServeMux` on an instrumented server
- **THEN** its span is named after the pattern, as without the middleware

### Requirement: Names are checked at startup

Adding the middleware for a server no one provides SHALL fail startup, naming it, in every command, without building the
server. Adding it twice to one server SHALL fail startup, as SHALL an empty name among those the server's settings list
as safe to show.

#### Scenario: A misspelled server
- **WHEN** the middleware is added for `pubilc` and only `public` is provided
- **THEN** startup fails with an error matching httpserver's unknown-server sentinel, naming `pubilc`

#### Scenario: Added twice
- **WHEN** an app adds the middleware to `public` twice
- **THEN** startup fails

#### Scenario: An invalid server name
- **WHEN** the middleware is added for `Public API`
- **THEN** startup fails once, with an error matching the module's invalid-name sentinel, naming it

#### Scenario: A constructor returning the wrong type
- **WHEN** the constructor given for `public` returns the config rather than the spec
- **THEN** startup fails with an error matching the module's invalid-build sentinel

### Requirement: The middleware works without fx

The middleware SHALL be buildable by hand from its config, settings and a logger, for a server built without fx. Built
without a name, its records SHALL carry no server; built without a logger, it SHALL log nothing.

#### Scenario: Standalone
- **WHEN** the middleware is built with a logger and no name, and put in a chain around a handler served by net/http's
  test server
- **THEN** each request logs one record, with no server attribute
