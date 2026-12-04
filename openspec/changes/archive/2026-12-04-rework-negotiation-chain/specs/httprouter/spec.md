## ADDED Requirements

### Requirement: Text bodies without a body field are unsupported

When httpnegotiation's core module is listed, a `text/*` body bound into a target without a `body`-tagged field SHALL fail as unsupported, rendering as a 415 problem, `text/xml` included. A body whose media type no codec claims, `application/xml` included, SHALL bind exactly as without negotiation.

#### Scenario: Plain text without a body field
- **WHEN** a handler binds a request with `Content-Type: text/plain` into a struct without a `body`-tagged field, and returns the error
- **THEN** the response is a 415 problem with code `unsupported_media_type`

#### Scenario: text/xml into an xml-tagged struct
- **WHEN** a handler binds a request with `Content-Type: text/xml` into a struct whose `Name` field is tagged `xml:"name"`, and returns the error
- **THEN** the response is a 415 problem

#### Scenario: An application/xml body
- **WHEN** a handler binds a request with `Content-Type: application/xml` and body `<order><name>a</name></order>` into a struct whose `Name` field is tagged `xml:"name"`
- **THEN** the field holds `a`

## MODIFIED Requirements

### Requirement: Request bodies bind through the app's codecs

A body claimed by the app's codecs SHALL be decoded as httpnegotiation specifies, failures rendering as problem details with their status and code. Path values SHALL bind as before, and query values only for GET, DELETE, HEAD and QUERY, as for any other body. A body no codec claims SHALL bind exactly as without negotiation.

#### Scenario: A protobuf body
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a handler binds a `POST` with `Content-Type: application/x-protobuf` into a proto message
- **THEN** the message holds the decoded body

#### Scenario: Path values beside a claimed body
- **WHEN** the app lists httpnegotiation's core module, and a handler of route `/orders/:id` binds a `PUT /orders/7` with `Content-Type: application/json` into a struct with an `id` path field and a `name` JSON field
- **THEN** the struct holds `id` `7` and the decoded `name`

#### Scenario: Query values on a claimed POST
- **WHEN** the app lists httpnegotiation's core module, and a handler binds a `POST /orders?lang=en` with `Content-Type: application/json` and body `{}` into a struct with a `lang` query field
- **THEN** the field stays empty, as it would without negotiation

#### Scenario: Query values on a claimed GET
- **WHEN** the app lists httpnegotiation's core module, and a handler binds a `GET /orders?lang=en` carrying a JSON body `{}` into a struct with a `lang` query field
- **THEN** the field holds `en`

#### Scenario: A malformed body
- **WHEN** the app lists httpnegotiation's core module, and a handler binds a request with `Content-Type: application/json` and body `{"name":`, and returns the error
- **THEN** the response is a 400 problem with code `malformed_body` that doesn't include the decoder's message

#### Scenario: A protobuf body into a plain struct
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a handler binds a request with `Content-Type: application/x-protobuf` into a struct that isn't a proto message, and returns the error
- **THEN** the response is a 415 problem with code `unsupported_media_type` and a `supported` member

#### Scenario: JSON without the core module
- **WHEN** the app lists no codec, and a handler binds a request with `Content-Type: application/json` and body `{"name":"a"}` into a struct with a `name` JSON field
- **THEN** Echo's own binder decodes it, and the field holds `a`

### Requirement: Responses negotiate through the router's codecs

A handler responding through httpnegotiation SHALL negotiate among the app's codecs alone, and a failure it returns SHALL render as problem details with its status and code.

#### Scenario: Protobuf on every server
- **WHEN** the app lists httpnegotiation's core and protobuf modules and declares routers `api` and `admin`, and a handler on each responds with a proto message to `Accept: application/x-protobuf`
- **THEN** both responses are `application/x-protobuf`

#### Scenario: Nothing acceptable
- **WHEN** the app lists httpnegotiation's core module, and a handler responds to `Accept: application/xml` and returns the error
- **THEN** the response is a 406 problem with code `not_acceptable`

#### Scenario: No codecs
- **WHEN** the app lists no codec, and a handler responds and returns the error
- **THEN** the response is a 500 problem

### Requirement: Routers without fx take codecs

A router built without fx SHALL use the codecs it's given, and none when given none. Codecs with equal order whose claims overlap SHALL fail the build with an error matching httpnegotiation's `ErrDuplicateMediaType`.

#### Scenario: Standalone with protobuf
- **WHEN** a router is built without fx with the core and protobuf codecs, and a handler responds with a proto message to `Accept: application/x-protobuf`
- **THEN** the response is `application/x-protobuf`

#### Scenario: A duplicate codec
- **WHEN** a router is built with two codecs claiming `application/x-protobuf` at the same order
- **THEN** the build fails with `ErrDuplicateMediaType`

### Requirement: Handlers validate through the app's validators

`c.Validate` and `c.ValidateCtx` on every router SHALL validate through httpvalidation with the app's validators, the struct validator from httpvalidation's core module among them, with no per-server wiring, and a failure returned from a handler SHALL render as httpvalidation's 422 problem. `c.ValidateCtx` SHALL hand the request's context to custom rules. Binding SHALL NOT validate.

#### Scenario: An invalid body
- **WHEN** the app lists httpvalidation's core module, and a handler binds a JSON body into a struct whose `name` field is tagged `validate:"required"`, calls `c.Validate` and returns its error, and the body has no `name`
- **THEN** the response is a 422 problem with code `validation_failed` and an entry for `name`

#### Scenario: Binding alone
- **WHEN** a handler binds that same body and doesn't call `c.Validate`
- **THEN** the handler runs with `name` empty and no validation failure

#### Scenario: A custom rule on two servers
- **WHEN** the app lists httpvalidation's core module, provides a rule for tag `sku`, declares routers `api` and `admin`, and handlers on both validate a struct whose field fails `sku`
- **THEN** both respond with a 422 problem with an entry with rule `sku`

#### Scenario: The request's context
- **WHEN** the app lists httpvalidation's core module, and a handler calls `c.ValidateCtx` on a struct with a custom rule that reads a value the request's context carries
- **THEN** the rule sees that value

#### Scenario: A duplicate rule
- **WHEN** the app lists httpvalidation's core module, provides two rules for tag `sku` and declares a router
- **THEN** startup fails with an error naming the tag

#### Scenario: Validation without the core module
- **WHEN** the app lists no validator, and a handler validates a struct with a field failing `validate:"required"`
- **THEN** validation passes

### Requirement: Routers without fx take validators and rules

A router built without fx SHALL validate with the validators it's given, a struct validator built from custom rules among them, and with none when given none.

#### Scenario: Standalone with a rule
- **WHEN** a router is built without fx with a struct validator built with a rule for tag `sku`, and a handler validates a struct whose field fails it
- **THEN** the response is a 422 problem with an entry with rule `sku`

#### Scenario: Standalone without rules or validators
- **WHEN** a router is built without fx with no validators, and a handler validates a struct with a field failing `validate:"required"`
- **THEN** validation passes

## REMOVED Requirements

### Requirement: Unclaimed text bodies bind as before
**Reason**: The text codec is a chain member that declines a target without a `body` field, and a body whose claiming codecs all decline is a 415.
**Migration**: See "Text bodies without a body field are unsupported". A handler binding XML sends or accepts `application/xml`, which still binds through Echo, or reads a `body` field and decodes it itself.
