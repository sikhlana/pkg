# httpproblem Specification

## Purpose

Renders Go errors as RFC 9457 problem details for an fx app's routers and plain net/http handlers: errors opt in to what a client sees, carry their own type, code and extension members, and extractors add members to every problem.

## Requirements

### Requirement: Errors render as problem details

An error SHALL render as a problem with content type `application/problem+json`, the members `type`, `title` and `status`, and `code`, `detail` and `instance` when they're set. The status SHALL be the one the error's chain carries, the outermost match winning (the first found unwrapping from the error itself), and 500 for an error carrying none or carrying 0, which means none, as in Echo. The title SHALL default to the status's text.

#### Scenario: An error with a status
- **WHEN** an error carrying status 404 and nothing else is written
- **THEN** the response is 404, `application/problem+json`, with title `Not Found` and status 404

#### Scenario: A wrapped status
- **WHEN** an error carrying status 409 is wrapped with `fmt.Errorf("creating order: %w", err)` and written
- **THEN** the response is 409

#### Scenario: The outer status wins
- **WHEN** an error carrying status 400 wraps an error carrying status 404, and is written
- **THEN** the response is 400

#### Scenario: A zero status
- **WHEN** an error whose status is 0 is written
- **THEN** the response is 500, with title `Internal Server Error`

#### Scenario: An error with a title
- **WHEN** an error carrying status 400 and the title `Invalid order` is written
- **THEN** the problem's title is `Invalid order`

### Requirement: Headers describing the replaced body are cleared

Writing a problem SHALL remove the `Content-Encoding`, `Content-Length` and `Content-Disposition` headers already set on the response, since they described the body the problem replaces. Other headers SHALL be kept, except those the error carries, which replace them.

#### Scenario: A failed download
- **WHEN** a handler sets `Content-Disposition: attachment; filename="report.csv"` and `Content-Length: 2048`, then fails with an error carrying status 500
- **THEN** the problem response carries neither header, and its body is the whole problem

#### Scenario: Other headers kept
- **WHEN** a handler sets `Cache-Control: no-store`, then fails with an error carrying status 404
- **THEN** the problem response still carries `Cache-Control: no-store`

### Requirement: Only text an error opts in to reaches the client

A problem's detail and title SHALL come only from errors that provide them. An error's message SHALL NOT appear in the problem, whatever its status.

#### Scenario: A plain error
- **WHEN** `errors.New("db password rejected")` is written
- **THEN** the response is a 500 problem with title `Internal Server Error`, no detail, and content that doesn't include the message

#### Scenario: A detail
- **WHEN** an error carrying status 404 and the detail `order 123 was not found` is written
- **THEN** the problem's detail is `order 123 was not found`

### Requirement: The type is the error's own

A problem's `type` SHALL be the URI reference the error's chain provides, written as given, and `about:blank` when it provides none.

#### Scenario: A typed error
- **WHEN** an error providing the type `https://example.com/problems/out-of-stock` is written
- **THEN** the problem's type is `https://example.com/problems/out-of-stock`

#### Scenario: An untyped error
- **WHEN** an error carrying status 404 and no type is written
- **THEN** the problem's type is `about:blank`

### Requirement: The code names the problem for clients

A problem's `code` SHALL be the code the error's chain provides. Without one, it SHALL be the status's text in lowercase with spaces as underscores, and it SHALL be left out for a status without text. The type SHALL NOT change the code.

#### Scenario: An error's own code
- **WHEN** an error carrying status 400 and the code `validation_failed` is written
- **THEN** the problem's code is `validation_failed`

#### Scenario: A code from the status
- **WHEN** an error carrying status 404 and no code is written
- **THEN** the problem's code is `not_found`

#### Scenario: An unknown status
- **WHEN** an error carrying status 599 and no code is written
- **THEN** the problem has no code member

#### Scenario: A typed error without a code
- **WHEN** an error providing a type and no code, carrying status 409, is written
- **THEN** the problem's code is `conflict`

### Requirement: The instance defaults to the request's escaped path

A problem's `instance` SHALL be the instance the error's chain provides, and otherwise the escaped path of the request it answers, as the client sent it, so it stays a URI reference.

#### Scenario: From the request
- **WHEN** an error without an instance is written in answer to `GET /orders/123?expand=items`
- **THEN** the problem's instance is `/orders/123`

#### Scenario: An escaped path
- **WHEN** an error without an instance is written in answer to `GET /files/My%20Doc`
- **THEN** the problem's instance is `/files/My%20Doc`

#### Scenario: From the error
- **WHEN** an error providing the instance `/orders/123/attempts/7` is written in answer to `POST /orders/123/retry`
- **THEN** the problem's instance is `/orders/123/attempts/7`

### Requirement: Extension members beside the defined ones

A problem SHALL carry, at its top level, the extension members its extractors return and the ones the error's chain provides, the error's winning on a shared name. An extension member SHALL NOT replace `type`, `code`, `title`, `status`, `detail` or `instance`.

#### Scenario: An error's members
- **WHEN** an error providing the member `errors` with a list of field violations is written
- **THEN** the problem carries `errors` at its top level beside the defined members

#### Scenario: An extractor's members
- **WHEN** an extractor returns `trace_id` from the request's context and a plain error is written
- **THEN** the problem carries that `trace_id`

#### Scenario: The error wins
- **WHEN** an extractor and the error both provide `trace_id`
- **THEN** the problem carries the error's value

#### Scenario: A defined member can't be replaced
- **WHEN** an error carrying status 404 provides the extension member `status` with the value 200
- **THEN** the problem's status is 404 and it carries no second status

### Requirement: Members come in a fixed order

A problem's defined members SHALL come first, in the order `type`, `code`, `title`, `status`, `detail`, `instance`, followed by its extension members sorted by name, so the same error always encodes to the same bytes.

#### Scenario: The same error twice
- **WHEN** an error providing extension members `b` and `a` is written twice
- **THEN** both bodies are identical, with `a` before `b` and both after the defined members

### Requirement: A problem that can't be encoded is still answered

When an extension member can't be encoded as JSON, the problem SHALL be written without its extension members, so the response still carries the problem's status and defined members.

#### Scenario: An unencodable member
- **WHEN** an error carrying status 400 provides an extension member holding a channel
- **THEN** the response is a 400 problem with the defined members and no extension members

### Requirement: Problems render outside a router

A plain net/http handler or middleware SHALL be able to write a problem for an error, with the same members a router writes, without Echo or fx.

#### Scenario: Auth middleware
- **WHEN** a net/http middleware rejects a request by writing an error carrying status 401
- **THEN** the response is a 401 problem with code `unauthorized` and the request's escaped path as its instance

### Requirement: Extractors plug in once for the whole app

An extractor provided into the extractor group SHALL add its members to the problems of every router in the app, without naming a server. An extractor returning no members SHALL add nothing, and a nil extractor SHALL be left out.

#### Scenario: Two servers, one extractor
- **WHEN** an app provides an extractor returning `region` and declares routers `api` and `admin`
- **THEN** problems from both carry `region`

#### Scenario: Nothing to add
- **WHEN** an extractor returns no members for a request
- **THEN** the problem carries only the members it would carry without the extractor

### Requirement: A problem body decodes back into a problem
Decoding a problem body SHALL replace every member of the problem: the defined members (type, code, title, status, detail, instance) by name, and every other member into the extensions, decoded as encoding/json decodes into `any` (numbers as float64), or none when there are none. A problem whose extensions use no defined member's name and hold values as encoding/json decodes them SHALL decode to the same members once encoded, except that an empty type comes back as about:blank.

#### Scenario: Round trip
- **GIVEN** a problem with type, code, title, status 409, detail, instance and an extension member `site` holding an object
- **WHEN** it's encoded and the bytes are decoded
- **THEN** the decoded problem has the same defined members, and `site` in its extensions with the same JSON value

#### Scenario: Missing members
- **WHEN** a body holding only title and status is decoded into a problem that already has a code and an extension
- **THEN** the type is about:blank, the other defined members are empty, and the extensions are nil

### Requirement: Only a JSON object or null decodes as a problem
A null body SHALL leave the problem unchanged. A body that isn't a JSON object or null SHALL fail to decode, with an error naming the problem type, and leave the problem unchanged.

#### Scenario: Not an object
- **WHEN** a body is a JSON array, string, number or boolean
- **THEN** decoding fails with a type error naming the problem type, and the problem is unchanged

#### Scenario: Null error field
- **GIVEN** a struct with a non-pointer problem field `error` that already holds a code and a status
- **WHEN** a body whose `error` is `null` is decoded into it
- **THEN** decoding succeeds and the field is left as it was

### Requirement: Defined members decode as RFC 9457 asks
When decoding, a defined member that's JSON null SHALL count as absent, and a defined member of the wrong JSON type SHALL be ignored, leaving its field empty, while every other member still decodes. An absent, empty, null or ignored type SHALL decode as about:blank.

#### Scenario: Wrong type
- **WHEN** a body holds a type, a title, an extension member `balance` and a status that's the string `"403"`
- **THEN** decoding succeeds, the status is ignored and left at 0, and the type, title and `balance` decode

#### Scenario: Absent type
- **WHEN** a body has no type member, or a type that's empty, `null` or a number
- **THEN** the decoded type is about:blank

#### Scenario: Integral status with a fraction or exponent
- **WHEN** a body's status is `409.0` or `4.09e2`
- **THEN** the decoded status is 409, while a status of `409.5` is ignored and left at 0

### Requirement: An error can carry response headers

An error SHALL be able to carry headers its problem is written with. Writing a problem SHALL set the headers of the
outermost error in the chain that carries them on the response before its status, each name, whatever its case,
replacing any value already set. A name the writer owns, `Content-Type`, `Content-Encoding`, `Content-Length` or
`Content-Disposition`, SHALL be ignored. An error carrying none SHALL leave the response's headers as they were.

#### Scenario: A retry header

- **WHEN** an error carrying status 503 and the header `Retry-After: 30` is written
- **THEN** the 503 problem response carries `Retry-After: 30`

#### Scenario: A wrapped error's headers

- **WHEN** an error carrying `WWW-Authenticate: Bearer` is wrapped with `fmt.Errorf("checking token: %w", err)` and
  written
- **THEN** the response carries `WWW-Authenticate: Bearer`

#### Scenario: The outer headers win

- **WHEN** an error carrying `Retry-After: 10` wraps an error carrying `Retry-After: 60` and `X-Reason: upstream`, and
  is written
- **THEN** the response carries `Retry-After: 10` and no `X-Reason`

#### Scenario: An error can't change the content type

- **WHEN** an error carrying `Content-Type: text/html` and `Retry-After: 5` is written
- **THEN** the response's content type is `application/problem+json` and it carries `Retry-After: 5`

#### Scenario: A header set earlier is replaced

- **WHEN** a handler sets `Retry-After: 120`, then fails with an error carrying `retry-after: 5`
- **THEN** the response carries `Retry-After: 5` only

### Requirement: Repeating headers are replaced too

A name an error carries SHALL replace every value already set under it, repeating headers such as `Set-Cookie` and
`Vary` included, so an error carrying one SHALL leave none of the values middleware set; an error carries only headers
it means to own.

#### Scenario: An error carrying Set-Cookie

- **WHEN** middleware sets `Set-Cookie: _csrf=abc` and `Vary: Origin`, then a handler fails with an error carrying
  `Set-Cookie: session=; Max-Age=0`
- **THEN** the response carries `Set-Cookie: session=; Max-Age=0` only, and still `Vary: Origin`

### Requirement: An error can remove a response header

A name an error carries with no values SHALL remove that header from the problem response, under the same rules as
the headers an error carries: the outermost error carrying headers counts, and a name the writer owns is ignored.

#### Scenario: A name with no values removes the header

- **WHEN** a handler sets `Cache-Control: max-age=60`, then fails with an error carrying `Cache-Control` with no values
- **THEN** the response carries no `Cache-Control`
