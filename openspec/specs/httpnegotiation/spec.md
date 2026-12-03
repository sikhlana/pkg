# httpnegotiation Specification

## Purpose

Shared HTTP content negotiation for an fx app's routers and REST clients: request bodies decoded by their Content-Type, responses encoded by the request's Accept header, and codecs such as protobuf plugged in once for the whole app.

## Requirements

### Requirement: Request bodies decode by their Content-Type

A request body SHALL be decoded by the codec claiming its Content-Type's media type, ignoring parameters such as `charset`. JSON (`application/json`) SHALL always be claimed. A body whose media type no codec claims SHALL be left to the caller's own binding. A request without a body SHALL decode nothing.

#### Scenario: A JSON body
- **WHEN** a request with `Content-Type: application/json; charset=utf-8` and body `{"name":"a"}` is bound into a struct with a `name` JSON field
- **THEN** the field holds `a`

#### Scenario: A type left to the caller
- **WHEN** a request with `Content-Type: application/x-www-form-urlencoded` is bound
- **THEN** no codec decodes it, and the caller's own binding handles it

#### Scenario: No body
- **WHEN** a request with `Content-Type: application/json` and `Content-Length: 0` is bound
- **THEN** binding succeeds and the target is unchanged

### Requirement: A body the target can't take is unsupported

A body whose codec doesn't support the target SHALL fail with an error matching `ErrUnsupportedMediaType` that carries status 415.

#### Scenario: Protobuf into a plain struct
- **WHEN** protobuf is plugged in, and a request with `Content-Type: application/x-protobuf` is bound into a struct that isn't a protobuf message
- **THEN** binding fails with `ErrUnsupportedMediaType` and status 415

### Requirement: A malformed body is a client error

A body its codec can't decode SHALL fail with an error matching `ErrMalformedBody` that carries status 400 and wraps the decoder's error.

#### Scenario: Broken JSON
- **WHEN** a request with `Content-Type: application/json` and body `{"name":` is bound
- **THEN** binding fails with `ErrMalformedBody` and status 400, and the decoder's error is reachable with `errors.Is`

### Requirement: Text bodies fill the body field

A body whose media type is `text/*` and claimed by no codec exactly SHALL be copied into the target's field tagged `body`, which SHALL be a `string`, a `[]byte` or an `io.ReadCloser` streaming the body. For a target without such a field, the body SHALL be reported unclaimed and left to the caller's own binding.

#### Scenario: A CSV upload
- **WHEN** a request with `Content-Type: text/csv` and body `a,b` is bound into a struct whose `string` field is tagged `body`
- **THEN** the field holds `a,b`

#### Scenario: A streamed body
- **WHEN** a `text/plain` request is bound into a struct whose `io.ReadCloser` field is tagged `body`
- **THEN** reading the field yields the request body

#### Scenario: No body field
- **WHEN** a request with `Content-Type: text/xml` is bound into a struct without a `body`-tagged field
- **THEN** no codec decodes it, the body is unread, and the caller's own binding handles it

### Requirement: Responses encode by the Accept header

A response SHALL be encoded by the codec whose media type best matches the request's Accept header, honouring q-values and the `type/*` and `*/*` ranges, among the codecs that support the value. The response SHALL carry the chosen codec's media type as its Content-Type, and the given status.

#### Scenario: Protobuf requested
- **WHEN** protobuf is plugged in, and a request with `Accept: application/x-protobuf` is answered with a protobuf message and status 200
- **THEN** the response is 200 with `Content-Type: application/x-protobuf` and the message's protobuf encoding

#### Scenario: Preference by q-value
- **WHEN** protobuf is plugged in, and a request with `Accept: application/json;q=0.5, application/x-protobuf` is answered with a protobuf message
- **THEN** the response is protobuf

### Requirement: JSON is the default response

A request without an Accept header, or whose Accept matches every media type equally, as `*/*` does, SHALL be answered in JSON, whatever codecs are plugged in and in whatever order they were registered.

#### Scenario: No Accept
- **WHEN** protobuf is plugged in, and a request without an Accept header is answered with a protobuf message
- **THEN** the response is `application/json`, encoded through the message's JSON marshalling

#### Scenario: A browser
- **WHEN** a request with `Accept: text/html,application/xhtml+xml,*/*;q=0.8` is answered
- **THEN** the response is `application/json`

### Requirement: Only encoders able to encode the value are offered

A codec that doesn't support the response value SHALL NOT be chosen, so an Accept header that also accepts a supporting codec SHALL get that one instead.

#### Scenario: A plain struct with a JSON fallback
- **WHEN** protobuf is plugged in, and a request with `Accept: application/x-protobuf, application/json;q=0.9` is answered with a struct that isn't a protobuf message
- **THEN** the response is `application/json`

### Requirement: Nothing acceptable is a 406

A request whose Accept header matches no codec that supports the value SHALL fail with an error matching `ErrNotAcceptable` that carries status 406, and nothing SHALL be written.

#### Scenario: An unsupported type
- **WHEN** a request with `Accept: application/xml` is answered
- **THEN** responding fails with `ErrNotAcceptable` and status 406, and no response is written

#### Scenario: Protobuf without the codec
- **WHEN** protobuf isn't plugged in, and a request with `Accept: application/x-protobuf` is answered
- **THEN** responding fails with `ErrNotAcceptable` and status 406

### Requirement: An encoding failure writes nothing

A value its chosen codec fails to encode SHALL return the encoder's error, and nothing SHALL have been written to the response.

#### Scenario: A value JSON can't encode
- **WHEN** a request is answered in JSON with a value holding a channel
- **THEN** responding fails, and the response has no status or body yet

### Requirement: Responding outside a router uses the built-in codecs

Responding to a request whose context carries no negotiator SHALL negotiate among the built-in codecs alone.

#### Scenario: A plain net/http handler
- **WHEN** a handler served by net/http without a router responds to a request with `Accept: application/json`
- **THEN** the response is `application/json`

### Requirement: The protobuf codec

When plugged in, the protobuf codec SHALL decode bodies with Content-Type `application/x-protobuf`, `application/protobuf` or `application/vnd.google.protobuf` into a protobuf message, SHALL be offered for responses under those three media types, and SHALL write responses as `application/x-protobuf`. It SHALL support protobuf messages only, and SHALL merge a decoded body into the target, keeping fields the body doesn't set.

#### Scenario: Each claimed type
- **WHEN** a request with `Content-Type: application/vnd.google.protobuf` carrying a protobuf encoding is bound into a matching message
- **THEN** the message holds the decoded fields

#### Scenario: Merging into a set field
- **WHEN** a protobuf body setting only field `name` is decoded into a message whose field `id` is already set
- **THEN** the message holds the decoded `name` and keeps its `id`

#### Scenario: The written type
- **WHEN** a request with `Accept: application/protobuf` is answered with a protobuf message
- **THEN** the response's Content-Type is `application/x-protobuf`

### Requirement: Codecs plug in once for the whole app

A codec provided into the codec group, as the protobuf module does, SHALL reach every router and every REST client in the app, without naming a server or client. An app that plugs in no codec SHALL have JSON and the text binder alone. A nil codec SHALL be left out.

#### Scenario: Two servers, one module
- **WHEN** an app lists the protobuf module and declares routers `api` and `admin`
- **THEN** both bind and answer protobuf

#### Scenario: Not listed
- **WHEN** an app doesn't list the protobuf module
- **THEN** no router or REST client binds or answers protobuf

### Requirement: A media type is claimed once

Building a router or REST client whose codecs claim the same media type twice, a plugged-in codec and a built-in one included, SHALL fail with an error matching `ErrDuplicateMediaType` that names the media type.

#### Scenario: A second JSON codec
- **WHEN** an app plugs in a codec claiming `application/json`
- **THEN** startup fails with `ErrDuplicateMediaType` naming `application/json`
