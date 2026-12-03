# Spec Delta

## ADDED Requirements

### Requirement: REST clients encode and decode through the app's codecs

A REST client SHALL encode a request body sent with a plugged-in codec's media type through that codec, and SHALL decode a response carrying one into the request's result or error result through it. JSON SHALL encode and decode as before.

#### Scenario: A protobuf response
- **WHEN** the app lists the protobuf module, and a request with a protobuf message result gets a 200 with `Content-Type: application/x-protobuf`
- **THEN** the result holds the decoded message

#### Scenario: A problem response
- **WHEN** a request gets a 404 with `Content-Type: application/problem+json`
- **THEN** its error result is decoded as JSON, as before

### Requirement: Accept follows the request's result

When at least one plugged-in codec supports the request's result, a REST client SHALL send, unless the request or client sets an Accept header, the written media types of those codecs followed by `application/json;q=0.9`. A request without a result, or whose result no plugged-in codec supports, SHALL carry no Accept header unless the request or client sets one.

#### Scenario: A protobuf result
- **WHEN** the app lists the protobuf module, and a request is sent with a protobuf message as its result
- **THEN** it carries `Accept: application/x-protobuf, application/json;q=0.9`

#### Scenario: A plain-struct result
- **WHEN** the app lists the protobuf module, and a request is sent with a plain struct as its result
- **THEN** it carries no Accept header

#### Scenario: No result
- **WHEN** the app lists the protobuf module, and a request is sent without a result
- **THEN** it carries no Accept header

#### Scenario: Without protobuf
- **WHEN** the app doesn't list the protobuf module, and a request is sent with a protobuf message as its result
- **THEN** it carries no Accept header, and a JSON response is decoded through the message's JSON unmarshalling

#### Scenario: An Accept set by the caller
- **WHEN** a request sets `Accept: text/csv`
- **THEN** it's sent with `Accept: text/csv`

#### Scenario: An Accept set on the client
- **WHEN** a client's own headers include `Accept: application/json`, and a request with a protobuf message result is sent
- **THEN** it carries `Accept: application/json`

### Requirement: Content-Type follows the request's body

A REST client SHALL send a body that a plugged-in codec supports with that codec's written media type and encoding, unless the request or client sets a Content-Type. Any other body SHALL be sent as before.

#### Scenario: A protobuf body
- **WHEN** the app lists the protobuf module, and a request is sent with a protobuf message body and no Content-Type
- **THEN** it carries `Content-Type: application/x-protobuf` and the message's protobuf encoding

#### Scenario: A Content-Type set by the caller
- **WHEN** the app lists the protobuf module, and a request with a protobuf message body sets `Content-Type: application/json`
- **THEN** the body is sent as JSON, through the message's JSON marshalling

#### Scenario: A plain-struct body
- **WHEN** a request is sent with a plain struct body and no Content-Type
- **THEN** it's sent as `application/json`, as before

### Requirement: REST clients without fx take codecs

A REST client built without fx SHALL use the codecs it's given, and JSON alone when given none. Codecs claiming a media type twice SHALL fail the build with an error matching httpnegotiation's `ErrDuplicateMediaType`.

#### Scenario: Standalone with protobuf
- **WHEN** a REST client is built without fx with the protobuf codec, and a request with a protobuf message result is sent
- **THEN** it carries `Accept: application/x-protobuf, application/json;q=0.9`

#### Scenario: A duplicate codec
- **WHEN** a REST client is built with two codecs claiming `application/x-protobuf`
- **THEN** the build fails with `ErrDuplicateMediaType`
