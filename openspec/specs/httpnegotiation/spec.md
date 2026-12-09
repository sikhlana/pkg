# httpnegotiation Specification

## Purpose

Shared HTTP content negotiation for an fx app's routers and REST clients: request bodies decoded by their Content-Type, responses encoded by the request's Accept header, and codecs such as protobuf plugged in once for the whole app.

## Requirements

### Requirement: Request bodies decode by their Content-Type

A request body SHALL be decoded by the chain of codecs claiming its Content-Type's media type, ignoring parameters such as `charset`. A body whose media type no codec claims SHALL be left to the caller's own binding. A request without a body SHALL decode nothing.

#### Scenario: A JSON body
- **WHEN** the core module is listed, and a request with `Content-Type: application/json; charset=utf-8` and body `{"name":"a"}` is bound into a struct with a `name` JSON field
- **THEN** the field holds `a`

#### Scenario: A type left to the caller
- **WHEN** a request with `Content-Type: application/x-www-form-urlencoded` is bound
- **THEN** no codec decodes it, and the caller's own binding handles it

#### Scenario: JSON without the core module
- **WHEN** no codec is plugged in, and a request with `Content-Type: application/json` is bound
- **THEN** no codec decodes it, and the caller's own binding handles it

#### Scenario: No body
- **WHEN** a request with `Content-Type: application/json` and `Content-Length: 0` is bound
- **THEN** binding succeeds and the target is unchanged

### Requirement: A body the target can't take is unsupported

A body whose claiming codecs all decline the target SHALL fail with an error matching `ErrUnsupportedMediaType` that renders as a 415 problem with code `unsupported_media_type` and a `supported` member listing the media types a codec would decode into that target.

#### Scenario: Protobuf into a plain struct
- **WHEN** the core and protobuf modules are listed, and a request with `Content-Type: application/x-protobuf` is bound into a struct that isn't a proto message
- **THEN** binding fails with `ErrUnsupportedMediaType`, rendered as a 415 problem with code `unsupported_media_type` and `supported` holding `application/json`

### Requirement: A malformed body is a client error

A body its codec can't decode SHALL fail with an error matching `ErrMalformedBody` that renders as a 400 problem with code `malformed_body` and wraps the decoder's error. The decoder's message SHALL NOT appear in the problem.

#### Scenario: Broken JSON
- **WHEN** a request with `Content-Type: application/json` and body `{"name":` is bound
- **THEN** binding fails with `ErrMalformedBody`, rendered as a 400 problem with code `malformed_body` and no decoder message, and the decoder's error is reachable with `errors.Is`

#### Scenario: Trailing data
- **WHEN** a request with `Content-Type: application/json` and body `{"name":"a"} x` is bound
- **THEN** binding fails with `ErrMalformedBody`, rendered as a 400 problem with code `malformed_body`, and the trailing-data error is reachable with `errors.Is`

### Requirement: Text bodies fill the body field

When the core module is listed, a `text/*` body SHALL be copied into the target's field tagged `body`, which SHALL be a `string`, a `[]byte` or an `io.ReadCloser` streaming the body. A target without such a field SHALL be declined, so a `text/*` body no other codec takes fails as unsupported.

#### Scenario: A CSV upload
- **WHEN** a request with `Content-Type: text/csv` and body `a,b` is bound into a struct whose `string` field is tagged `body`
- **THEN** the field holds `a,b`

#### Scenario: A streamed body
- **WHEN** a `text/plain` request is bound into a struct whose `io.ReadCloser` field is tagged `body`
- **THEN** reading the field yields the request body

#### Scenario: No body field
- **WHEN** a request with `Content-Type: text/xml` is bound into a struct without a `body`-tagged field
- **THEN** binding fails with `ErrUnsupportedMediaType`, and the body is unread

### Requirement: Responses encode by the Accept header

A response SHALL be encoded by the codec whose offered media type best matches the request's Accept header, honouring q-values, parameters and the `type/*` and `*/*` ranges, among the codecs that can encode the value. A codec SHALL be offered under its written media type and every other exact type it claims, and the response SHALL carry its written media type as its Content-Type, and the given status.

#### Scenario: Protobuf requested
- **WHEN** the core and protobuf modules are listed, and a request with `Accept: application/x-protobuf` is answered with a proto message and status 200
- **THEN** the response is 200 with `Content-Type: application/x-protobuf` and the message's protobuf encoding

#### Scenario: Preference by q-value
- **WHEN** the core and protobuf modules are listed, and a request with `Accept: application/json;q=0.5, application/x-protobuf` is answered with a proto message
- **THEN** the response is protobuf

#### Scenario: A plain struct beside protojson
- **WHEN** the core and protobuf modules are listed, and a request with `Accept: application/json` is answered with a struct that isn't a proto message
- **THEN** the response is `application/json; charset=utf-8`

#### Scenario: A charset in the Accept header
- **WHEN** the core module is listed, and a request with `Accept: application/json; charset=utf-8` is answered with a plain struct
- **THEN** the response is `application/json; charset=utf-8`

### Requirement: Only encoders able to encode the value are offered

A codec that doesn't support the response value SHALL NOT be chosen, so an Accept header that also accepts a supporting codec SHALL get that one instead.

#### Scenario: A plain struct with a JSON fallback
- **WHEN** protobuf is plugged in, and a request with `Accept: application/x-protobuf, application/json;q=0.9` is answered with a struct that isn't a protobuf message
- **THEN** the response is `application/json`

### Requirement: Nothing acceptable is a 406

A request whose Accept header matches no codec that can encode the value, or can't be parsed, SHALL fail with an error matching `ErrNotAcceptable` that renders as a 406 problem with code `not_acceptable` and an `available` member listing the media types the value could be encoded in, and nothing SHALL be written.

#### Scenario: An unsupported type
- **WHEN** the core module is listed, and a request with `Accept: application/xml` is answered with a plain struct
- **THEN** responding fails with `ErrNotAcceptable`, rendered as a 406 problem with code `not_acceptable` and `available` holding `application/json; charset=utf-8`, and no response is written

#### Scenario: Protobuf without the codec
- **WHEN** only the core module is listed, and a request with `Accept: application/x-protobuf` is answered
- **THEN** responding fails with `ErrNotAcceptable` and status 406

### Requirement: An encoding failure writes nothing

A value its chosen codec fails to encode SHALL return the encoder's error, and nothing SHALL have been written to the response.

#### Scenario: A value JSON can't encode
- **WHEN** a request is answered in JSON with a value holding a channel
- **THEN** responding fails, and the response has no status or body yet

### Requirement: The protobuf codec

When the protobuf module is listed, the protobuf codec SHALL decode bodies with Content-Type `application/x-protobuf`, `application/protobuf` or `application/vnd.google.protobuf` into a proto message, and SHALL write responses as `application/x-protobuf`, ahead of every JSON codec in order. It SHALL take proto messages only, and SHALL merge a decoded body into the target, keeping fields the body doesn't set.

#### Scenario: Each claimed type
- **WHEN** a request with `Content-Type: application/vnd.google.protobuf` carrying a protobuf encoding is bound into a matching message
- **THEN** the message holds the decoded fields

#### Scenario: Merging into a set field
- **WHEN** a protobuf body setting only field `name` is decoded into a message whose field `id` is already set
- **THEN** the message holds the decoded `name` and keeps its `id`

#### Scenario: The written type
- **WHEN** a request with `Accept: application/protobuf` is answered with a proto message
- **THEN** the response's Content-Type is `application/x-protobuf`

### Requirement: Codecs plug in once for the whole app

A codec provided into the codec group, as the core and protobuf modules do, SHALL reach every router and every REST client in the app, without naming a server or client. An app that plugs in no codec SHALL have none, JSON included. A nil codec, or a nil pointer behind one, wrapped with an order or not, SHALL be left out.

#### Scenario: Two servers, one module
- **WHEN** an app lists the core and protobuf modules and declares routers `api` and `admin`
- **THEN** both bind and answer protobuf and JSON

#### Scenario: Not listed
- **WHEN** an app lists the core module but not the protobuf module
- **THEN** no router or REST client binds or answers protobuf

### Requirement: Codecs claiming a media type form a chain

The codecs claiming a body's media type SHALL be tried in order, lowest first, and the first that can decode into the target SHALL decode the body. A codec SHALL decide whether it can take the target before the body is read, so a codec that declines leaves the body whole for the next.

#### Scenario: protojson declines a plain struct
- **WHEN** the core and protobuf modules are listed, and a request with `Content-Type: application/json` and body `{"name":"a"}` is bound into a struct that isn't a proto message
- **THEN** protojson declines it, the standard JSON codec decodes it, and the field holds `a`

#### Scenario: protojson takes a plain proto message
- **WHEN** the core and protobuf modules are listed, and a request with `Content-Type: application/json` and body `{"tenantId":"t1"}` is bound into a proto message that implements neither `json.Marshaler` nor `json.Unmarshaler`
- **THEN** the message's `tenant_id` holds `t1`

### Requirement: Codecs take their place from their order

A codec SHALL take its place in every chain from the order it declares, 0 when it declares none, and wrapping it with an explicit order SHALL replace the order it declares. Wrapping an already wrapped codec SHALL replace the order, not nest it.

#### Scenario: An app reorders a codec
- **WHEN** an app plugs in a codec claiming `application/json` that declares no order, and the standard JSON codec, wrapped to run before it
- **THEN** a JSON body bound into a struct both can take is decoded by the standard JSON codec

### Requirement: Equal orders on an overlapping claim fail startup

Building a negotiator from two codecs with equal order whose claims overlap, through the same media type or a `type/*` range covering the other's, SHALL fail with an error matching `ErrDuplicateMediaType` that names the media type and both codecs. Codecs with equal order and no overlapping claim SHALL be ordered by the media type they write, or by their first claimed media type when they write none, then by their first claimed media type, so the order never depends on registration.

#### Scenario: Two JSON codecs at one order
- **WHEN** an app plugs in two codecs that both claim `application/json` and both declare order 5
- **THEN** startup fails with `ErrDuplicateMediaType`, naming `application/json` and both codecs

#### Scenario: A wildcard and an exact claim at one order
- **WHEN** an app plugs in a codec claiming `text/csv` at the text codec's order
- **THEN** startup fails with `ErrDuplicateMediaType`, naming `text/csv` and both codecs

#### Scenario: Two codecs writing one type
- **WHEN** an app plugs in two codecs at one order that both write `application/json` and claim disjoint types, in either registration order
- **THEN** both orders answer an open Accept with the same codec

### Requirement: Malformed claims fail startup

Building a negotiator from a codec claiming a media type that doesn't parse as type/subtype, carries parameters, or has `*` as its type SHALL fail with an error matching `ErrInvalidMediaType` that names the claim and the codec, since no body could ever match it.

#### Scenario: A claim with parameters
- **WHEN** an app plugs in a codec claiming `application/json; charset=utf-8`
- **THEN** startup fails with `ErrInvalidMediaType`, naming the claim and the codec

#### Scenario: The any-type range
- **WHEN** an app plugs in a codec claiming `*/*`
- **THEN** startup fails with `ErrInvalidMediaType`

#### Scenario: An unparsable claim
- **WHEN** an app plugs in a codec claiming `application/`
- **THEN** startup fails with `ErrInvalidMediaType`

#### Scenario: A claim without a subtype
- **WHEN** an app plugs in a codec claiming `json`
- **THEN** startup fails with `ErrInvalidMediaType`

### Requirement: Codecs claim exact types or type ranges

A codec SHALL claim a media type exactly, or every subtype of a type through `type/*`. A body SHALL be matched against claims by its bare media type, ignoring parameters.

#### Scenario: A range claim
- **WHEN** the core module is listed, and a request with `Content-Type: text/markdown` is bound into a struct whose `string` field is tagged `body`
- **THEN** the text codec decodes it, and the field holds the body

### Requirement: Decode-only codecs are never offered

A codec that declares no written media type SHALL decode bodies but SHALL NOT be offered for responses or contribute to an Accept or Content-Type header.

#### Scenario: Text isn't a response type
- **WHEN** the core module is listed, and a request with `Accept: text/plain` is answered with a struct whose field is tagged `body`
- **THEN** responding fails with `ErrNotAcceptable`

### Requirement: An open Accept goes to the first able codec

A request without an Accept header, or whose Accept leaves several media types equally acceptable, as `*/*` does, SHALL be answered by the first codec, in order, that can encode the value. Among media types the client lists at equal q-value, the client's own listing order SHALL decide first.

#### Scenario: A proto message to curl
- **WHEN** the core and protobuf modules are listed, and a request with `Accept: */*` is answered with a proto message
- **THEN** the response is `application/x-protobuf`

#### Scenario: A plain struct to curl
- **WHEN** the core and protobuf modules are listed, and a request without an Accept header is answered with a struct that isn't a proto message
- **THEN** the response is `application/json; charset=utf-8`

#### Scenario: The client's listing order at equal q
- **WHEN** the core and protobuf modules are listed, and a request with `Accept: application/json, application/x-protobuf` is answered with a proto message
- **THEN** the response is JSON

### Requirement: Responding with no codecs is the server's fault

Responding through a negotiator with no codecs, or to a request whose context carries no negotiator, SHALL fail with an error matching `ErrNoCodec` that renders as a 500 problem, and nothing SHALL be written.

#### Scenario: The core module not listed
- **WHEN** an app lists no codec, and a handler responds to `Accept: application/json`
- **THEN** responding fails with `ErrNoCodec`, rendered as a 500 problem

#### Scenario: A plain net/http handler without a negotiator
- **WHEN** a handler served by net/http responds to a request whose context carries no negotiator
- **THEN** responding fails with `ErrNoCodec`, and no response is written

### Requirement: The protojson codec

When the protobuf module is listed, a codec SHALL claim `application/json` ahead of the standard JSON codec, taking proto messages that implement neither `json.Marshaler` nor `json.Unmarshaler`, encoded and decoded with the proto3 JSON mapping. It SHALL discard unknown fields and merge a decoded body into the target. Every other value SHALL pass to the next codec.

#### Scenario: The proto3 JSON mapping
- **WHEN** the core and protobuf modules are listed, and a request with `Accept: application/json` is answered with a plain proto message whose `tenant_id` is `t1` and whose enum field holds its second value
- **THEN** the body names the field `tenantId` and the enum by its value name

#### Scenario: A message with its own JSON methods
- **WHEN** the core and protobuf modules are listed, and a request with `Accept: application/json` is answered with a proto message implementing `json.Marshaler`
- **THEN** the body is what its `MarshalJSON` returns

#### Scenario: Unknown fields
- **WHEN** a request with `Content-Type: application/json` and a body with a field the message doesn't define is bound into a plain proto message
- **THEN** binding succeeds, and the unknown field is ignored

#### Scenario: Merging into a set field
- **WHEN** a JSON body setting only `name` is bound into a plain proto message whose `id` is already set
- **THEN** the message holds the decoded `name` and keeps its `id`

### Requirement: Codecs are the codec module's

httpnegotiation's codec interfaces, its JSON codec and its protobuf and protojson codecs SHALL be the codec module's, so a codec written against either package plugs in through either. Its chain-building sentinels and the protobuf codecs' not-a-message sentinel SHALL be the codec module's values, so `errors.Is` matches either name, and wrapping a codec with an order through either package SHALL give the same result.

#### Scenario: A codec written against the codec module
- **WHEN** an app plugs a codec implementing the codec module's interface into the codec group
- **THEN** a negotiator built from the codec group binds and answers through it

#### Scenario: A duplicate claim matched by either name
- **WHEN** an app plugs in two codecs that both claim `application/json` at order 5
- **THEN** startup fails with an error matching httpnegotiation's `ErrDuplicateMediaType` and the codec module's alike

#### Scenario: The protobuf codec by either name
- **WHEN** a negotiator is built from the codec module's protobuf codec, and a request with `Accept: application/x-protobuf` is answered with a proto message
- **THEN** the response is `application/x-protobuf`, as with httpnegotiation's protobuf codec
