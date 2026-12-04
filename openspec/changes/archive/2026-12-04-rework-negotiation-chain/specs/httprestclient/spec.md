## MODIFIED Requirements

### Requirement: REST clients encode and decode through the app's codecs

A REST client SHALL encode a request body sent with a media type the app's codecs claim through that media type's chain, and SHALL decode a response carrying one into the request's result or error result through it, `application/json` included. A media type no codec claims SHALL encode and decode as without codecs.

#### Scenario: A protobuf response
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request with a proto message result gets a 200 with `Content-Type: application/x-protobuf`
- **THEN** the result holds the decoded message

#### Scenario: A JSON response into a plain proto message
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request whose result is a proto message implementing neither `json.Marshaler` nor `json.Unmarshaler` gets a 200 with `Content-Type: application/json` and body `{"tenantId":"t1"}`
- **THEN** the result's `tenant_id` holds `t1`

#### Scenario: A problem response
- **WHEN** a request gets a 404 with `Content-Type: application/problem+json`
- **THEN** its error result is decoded as JSON, as before

### Requirement: Accept follows the request's result

When at least one codec can decode the request's result, a REST client SHALL send, unless the request or client sets an Accept header, the first claimed media type of each such codec, in order, each listed once, with q-values falling by 0.1 after the first. A request without a result, or whose result no codec can decode, SHALL carry no Accept header unless the request or client sets one. Decode-only codecs SHALL NOT contribute.

#### Scenario: A protobuf result
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request is sent with a proto message as its result
- **THEN** it carries `Accept: application/x-protobuf, application/json;q=0.9`

#### Scenario: A plain-struct result
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request is sent with a plain struct as its result
- **THEN** it carries `Accept: application/json`

#### Scenario: No result
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request is sent without a result
- **THEN** it carries no Accept header

#### Scenario: Without protobuf
- **WHEN** the app lists only httpnegotiation's core module, and a request is sent with a proto message as its result
- **THEN** it carries `Accept: application/json`, and a JSON response is decoded through the message's JSON unmarshalling

#### Scenario: An Accept set by the caller
- **WHEN** a request sets `Accept: text/csv`
- **THEN** it's sent with `Accept: text/csv`

#### Scenario: An Accept set on the client
- **WHEN** a client's own headers include `Accept: application/json`, and a request with a proto message result is sent
- **THEN** it carries `Accept: application/json`

### Requirement: Content-Type follows the request's body

A REST client SHALL send a body that a codec can encode with the written media type and encoding of the first such codec, in order, unless the request or client sets a Content-Type. A `string`, `[]byte` or `io.Reader` body, and any body no codec can encode, SHALL be sent as without codecs.

#### Scenario: A protobuf body
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request is sent with a proto message body and no Content-Type
- **THEN** it carries `Content-Type: application/x-protobuf` and the message's protobuf encoding

#### Scenario: A Content-Type set by the caller
- **WHEN** the app lists httpnegotiation's core and protobuf modules, and a request with a plain proto message body sets `Content-Type: application/json`
- **THEN** the body is sent with the proto3 JSON mapping

#### Scenario: A plain-struct body
- **WHEN** the app lists httpnegotiation's core module, and a request is sent with a plain struct body and no Content-Type
- **THEN** it carries `Content-Type: application/json; charset=utf-8` and the struct's JSON encoding

#### Scenario: A byte-slice body
- **WHEN** the app lists httpnegotiation's core module, and a request is sent with a `[]byte` PNG image as its body and no Content-Type
- **THEN** it carries the type resty detects, `image/png`, and the bytes as they are

#### Scenario: A string body
- **WHEN** the app lists httpnegotiation's core module, and a request is sent with a string body and no Content-Type
- **THEN** it carries `Content-Type: text/plain; charset=utf-8` and the string as it is

### Requirement: REST clients without fx take codecs

A REST client built without fx SHALL use the codecs it's given, and none when given none, encoding and decoding then as without codecs. Codecs with equal order whose claims overlap SHALL fail the build with an error matching httpnegotiation's `ErrDuplicateMediaType`.

#### Scenario: Standalone with protobuf
- **WHEN** a REST client is built without fx with the core and protobuf codecs, and a request with a proto message result is sent
- **THEN** it carries `Accept: application/x-protobuf, application/json;q=0.9`

#### Scenario: A duplicate codec
- **WHEN** a REST client is built with two codecs claiming `application/x-protobuf` at the same order
- **THEN** the build fails with `ErrDuplicateMediaType`
