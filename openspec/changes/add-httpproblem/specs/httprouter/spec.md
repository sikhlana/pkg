## MODIFIED Requirements

### Requirement: Errors render as problem details

Errors a handler returns, and the router's own (not found, method not allowed, body too large, timeout, CSRF rejection, panic), SHALL render as RFC 9457 problem details with content type `application/problem+json` and the error's status, or 500 for an error without one, as httpproblem specifies, with the app's extractors' members. A 500's detail SHALL NOT reveal the message of an error that carries no status of its own.

#### Scenario: An error with a status
- **WHEN** a handler returns an HTTP error with status 409 and a message
- **THEN** the response is 409, `application/problem+json`, with that message as its detail

#### Scenario: A plain error
- **WHEN** a handler returns `errors.New("db password rejected")`
- **THEN** the response is a 500 problem-details body whose content doesn't include that message

#### Scenario: An unknown route
- **WHEN** a request matches no route
- **THEN** the response is a 404 problem-details body

#### Scenario: Code and instance
- **WHEN** a request to `/orders/123` matches no route
- **THEN** the problem's code is `not_found` and its instance is `/orders/123`

#### Scenario: An error shaping its own problem
- **WHEN** a handler returns an error carrying status 400, the code `validation_failed` and the extension member `errors`
- **THEN** the response is 400 with that code and `errors` at the problem's top level

## ADDED Requirements

### Requirement: Echo's errors render as before

An error that is or wraps Echo's problem error SHALL render with that problem's members, and one implementing Echo's problem-error interface with the problem it returns, or a 500 when it returns none. An Echo HTTP error SHALL render with its status, and with its message as the detail when it has one; the error it wraps SHALL contribute the problem's other members. The status the span reports SHALL be the one rendered.

#### Scenario: Echo's problem error
- **WHEN** a handler returns Echo's problem error with status 422, the type `https://example.com/problems/stale` and a detail
- **THEN** the response is 422 with that type and detail, and code `unprocessable_entity`

#### Scenario: An HTTP error wrapping a shaped error
- **WHEN** a handler returns an Echo HTTP error with status 400 and the message `invalid request`, wrapping an error that provides the code `validation_failed` and the extension member `errors`
- **THEN** the response is 400 with detail `invalid request`, code `validation_failed` and `errors`

#### Scenario: An HTTP error without a message
- **WHEN** a handler returns an Echo HTTP error with status 400 and no message, wrapping an error that provides the detail `name is required`
- **THEN** the problem's detail is `name is required`

#### Scenario: A problem error inside a recording span
- **WHEN** a handler returns an error implementing Echo's problem-error interface whose problem has status 404, inside a recording span
- **THEN** the response is 404, and the span records the error and its status isn't error

### Requirement: Routers without fx take extractors

A router built without fx SHALL add the members of the extractors it's given to every problem it renders, and none when given none.

#### Scenario: Standalone with an extractor
- **WHEN** a router is built without fx with an extractor returning `region`, and a request matches no route
- **THEN** the 404 problem carries `region`

#### Scenario: Standalone without extractors
- **WHEN** a router is built without fx and without extractors, and a request matches no route
- **THEN** the 404 problem carries no extension members
