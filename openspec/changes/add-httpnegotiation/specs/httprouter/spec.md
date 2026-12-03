# Spec Delta

## ADDED Requirements

### Requirement: Request bodies bind through the app's codecs

A body claimed by the app's codecs, or by the text binder for a target with a `body` field, SHALL be decoded as httpnegotiation specifies, failures rendering as problem details with their status. Path values SHALL bind as before, and query values only for GET, DELETE, HEAD and QUERY, as for any other body.

#### Scenario: A protobuf body
- **WHEN** the app lists the protobuf module, and a handler binds a `POST` with `Content-Type: application/x-protobuf` into a protobuf message
- **THEN** the message holds the decoded body

#### Scenario: Path values beside a claimed body
- **WHEN** a handler of route `/orders/:id` binds a `PUT /orders/7` with `Content-Type: application/json` into a struct with an `id` path field and a `name` JSON field
- **THEN** the struct holds `id` `7` and the decoded `name`

#### Scenario: Query values on a claimed POST
- **WHEN** a handler binds a `POST /orders?lang=en` with `Content-Type: application/json` and body `{}` into a struct with a `lang` query field
- **THEN** the field stays empty, as it would without negotiation

#### Scenario: Query values on a claimed GET
- **WHEN** a handler binds a `GET /orders?lang=en` carrying a JSON body `{}` into a struct with a `lang` query field
- **THEN** the field holds `en`

#### Scenario: A malformed body
- **WHEN** a handler binds a request with `Content-Type: application/json` and body `{"name":`, and returns the error
- **THEN** the response is a 400 problem-details body that doesn't include the decoder's message

#### Scenario: A protobuf body into a plain struct
- **WHEN** the app lists the protobuf module, and a handler binds a request with `Content-Type: application/x-protobuf` into a struct that isn't a protobuf message, and returns the error
- **THEN** the response is a 415 problem-details body

### Requirement: Unclaimed text bodies bind as before

A `text/*` body bound into a target without a `body`-tagged field SHALL bind exactly as without negotiation: XML media types into `xml`-tagged fields, and any other text type failing with a 415.

#### Scenario: An XML body
- **WHEN** a handler binds a request with `Content-Type: text/xml` and body `<order><name>a</name></order>` into a struct whose `Name` field is tagged `xml:"name"`
- **THEN** the field holds `a`

#### Scenario: Plain text without a body field
- **WHEN** a handler binds a request with `Content-Type: text/plain` into a struct without a `body`-tagged field, and returns the error
- **THEN** the response is a 415 problem-details body

### Requirement: Form bodies bind as before

A urlencoded or multipart body SHALL bind into `form`-tagged fields, with a multipart body's files reachable through the request, exactly as without negotiation.

#### Scenario: A signup form
- **WHEN** a handler binds a request with `Content-Type: application/x-www-form-urlencoded` and body `email=a%40b.c` into a struct whose `Email` field is tagged `form:"email"`
- **THEN** the field holds `a@b.c`

#### Scenario: A multipart upload
- **WHEN** a handler binds a multipart request with a field `name` and a file `avatar`
- **THEN** the `form:"name"` field holds the value, and the file is readable as the `avatar` form file

### Requirement: Responses negotiate through the router's codecs

A handler responding through httpnegotiation SHALL negotiate among the app's codecs and the built-in ones, and a failure it returns SHALL render as problem details with its status.

#### Scenario: Protobuf on every server
- **WHEN** the app lists the protobuf module and declares routers `api` and `admin`, and a handler on each responds with a protobuf message to `Accept: application/x-protobuf`
- **THEN** both responses are `application/x-protobuf`

#### Scenario: Nothing acceptable
- **WHEN** a handler responds to `Accept: application/xml` and returns the error
- **THEN** the response is a 406 problem-details body

### Requirement: Routers without fx take codecs

A router built without fx SHALL use the codecs it's given, and the built-in ones alone when given none. Codecs claiming a media type twice SHALL fail the build with an error matching httpnegotiation's `ErrDuplicateMediaType`.

#### Scenario: Standalone with protobuf
- **WHEN** a router is built without fx with the protobuf codec, and a handler responds with a protobuf message to `Accept: application/x-protobuf`
- **THEN** the response is `application/x-protobuf`

#### Scenario: A duplicate codec
- **WHEN** a router is built with two codecs claiming `application/x-protobuf`
- **THEN** the build fails with `ErrDuplicateMediaType`
