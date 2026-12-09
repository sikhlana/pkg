# codec Specification

## Purpose

Encodes and decodes values by media type through ordered chains of codecs, with JSON, protobuf and protojson codecs, so HTTP negotiation, broadcasts and message payloads share one set of codecs and one set of chain rules without depending on any transport.

## Requirements

### Requirement: Codecs claim exact types or type ranges

A codec SHALL claim each media type exactly, or every subtype of a type through `type/*`. A codec's claims SHALL be compared without case, and a claim repeated by one codec SHALL count once.

#### Scenario: A range claim
- **WHEN** a chain holds a codec claiming `text/*`, and a decoder is asked for `text/markdown`
- **THEN** that codec is found

#### Scenario: Case and repeats
- **WHEN** a codec claims `Application/JSON` and `application/json`
- **THEN** its claims are `application/json`, once

### Requirement: Malformed claims fail the chain

Building a chain from a codec claiming a media type that doesn't parse as type/subtype, carries parameters, or has `*` as its type SHALL fail with an error matching `ErrInvalidMediaType` that names the claim and the codec, since no content type could ever match it.

#### Scenario: A claim with parameters
- **WHEN** a chain is built from a codec claiming `application/json; charset=utf-8`
- **THEN** building fails with `ErrInvalidMediaType`, naming the claim and the codec

#### Scenario: The any-type range
- **WHEN** a chain is built from a codec claiming `*/*`
- **THEN** building fails with `ErrInvalidMediaType`

#### Scenario: A claim without a subtype
- **WHEN** a chain is built from a codec claiming `json`
- **THEN** building fails with `ErrInvalidMediaType`

#### Scenario: An unparsable claim
- **WHEN** a chain is built from a codec claiming `application/`
- **THEN** building fails with `ErrInvalidMediaType`

### Requirement: Codecs take their place from their order

A codec SHALL take its place in a chain from the order it declares, 0 when it declares none, lowest first. Wrapping a codec with an explicit order SHALL replace the order it declares, and wrapping an already wrapped codec SHALL replace the order, not nest it. Unwrapping SHALL give back the codec a wrapper holds, and a codec that isn't wrapped as itself.

#### Scenario: An undeclared order comes first
- **WHEN** a chain is built from the standard JSON codec and a codec claiming `application/json` that declares no order, both able to decode a target
- **THEN** the codec without an order decodes it

#### Scenario: Reordering a codec
- **WHEN** the standard JSON codec is wrapped at order -1 and a chain is built from it and a codec claiming `application/json` that declares no order
- **THEN** the standard JSON codec decodes a target both can take

#### Scenario: Rewrapping
- **WHEN** a codec wrapped at order 5 is wrapped again at order 7
- **THEN** it takes order 7, and unwrapping once gives the original codec

#### Scenario: Unwrapping a plain codec
- **WHEN** a codec that was never wrapped is unwrapped
- **THEN** the result is the codec itself

### Requirement: Equal orders on an overlapping claim fail the chain

Building a chain from two codecs of equal order whose claims overlap, through the same media type or a `type/*` range covering the other's, SHALL fail with an error matching `ErrDuplicateMediaType` that names the media type and both codecs. Codecs of equal order with no overlapping claim SHALL be ordered by the media type they write, or their first claim when they write none, then by their first claim.

#### Scenario: Two JSON codecs at one order
- **WHEN** a chain is built from two codecs that both claim `application/json` at order 5
- **THEN** building fails with `ErrDuplicateMediaType`, naming `application/json` and both codecs

#### Scenario: A range and an exact claim at one order
- **WHEN** a chain is built from a codec claiming `text/*` and one claiming `text/csv`, both at order 100
- **THEN** building fails with `ErrDuplicateMediaType`, naming `text/csv` and both codecs

#### Scenario: Order never depends on the arguments
- **WHEN** two chains are built from the same codecs, of equal order and no overlapping claim, given in opposite orders
- **THEN** both list the codecs in the same order

### Requirement: Absent codecs are left out

Building a chain SHALL leave out a nil codec, a codec that is a nil pointer, func, map, slice or channel, either of those wrapped with an order, and a codec claiming no media type.

#### Scenario: A nil pointer behind an order
- **WHEN** a chain is built from the standard JSON codec and a nil pointer codec wrapped at order 1
- **THEN** building succeeds and the chain holds only the JSON codec

### Requirement: A chain reports whether a media type is claimed

A chain SHALL report whether any codec claims a bare media type, exactly or through its type's range, matched without case, without asking any codec whether it can decode a target.

#### Scenario: Claimed through a range
- **WHEN** a chain holds a codec claiming `text/*`, and is asked whether `Text/CSV` is claimed
- **THEN** it is

#### Scenario: Not claimed
- **WHEN** a chain holds only the standard JSON codec, and is asked whether `application/xml` is claimed
- **THEN** it isn't

### Requirement: Decoding finds the first able codec for a media type

A chain SHALL find the codec to decode a bare media type into a target as the first, in order, among the codecs claiming it exactly or through its type's range, that can decode into the target, and SHALL report whether any codec claims the media type. The media type SHALL be matched without case.

#### Scenario: Case ignored
- **WHEN** a chain holds the standard JSON codec, and a decoder is asked for `Application/JSON` into a struct
- **THEN** the JSON codec is found

#### Scenario: protojson declines a plain struct
- **WHEN** a chain holds the standard JSON codec and the protojson codec, and a decoder is asked for `application/json` into a struct that isn't a proto message
- **THEN** the standard JSON codec is found

#### Scenario: Claimed but declined
- **WHEN** a chain holds only the binary protobuf codec, and a decoder is asked for `application/x-protobuf` into a struct that isn't a proto message
- **THEN** no codec is found, and the media type is reported as claimed

#### Scenario: Unclaimed
- **WHEN** a chain holds only the standard JSON codec, and a decoder is asked for `application/xml`
- **THEN** no codec is found, and the media type is reported as unclaimed

### Requirement: Encoding finds the first able codec that writes

A chain SHALL find the codec to encode a value as the first, in order, that writes a media type and can encode the value. A codec that writes no media type SHALL decode only and SHALL never be found to encode.

#### Scenario: A proto message
- **WHEN** a chain holds the standard JSON codec and both protobuf codecs, and an encoder is asked for a proto message
- **THEN** the binary protobuf codec is found, writing `application/x-protobuf`

#### Scenario: A plain struct
- **WHEN** the same chain is asked for an encoder for a struct that isn't a proto message
- **THEN** the standard JSON codec is found, writing `application/json; charset=utf-8`

#### Scenario: A decode-only codec
- **WHEN** a chain holds only a codec that writes no media type, and an encoder is asked for any value
- **THEN** no codec is found

### Requirement: A chain lists what a target decodes from

A chain SHALL report the media types claimed by the codecs that can decode into a target, in chain order, each once.

#### Scenario: A plain struct beside protobuf
- **WHEN** a chain holds the standard JSON codec and both protobuf codecs, and is asked what a struct that isn't a proto message decodes from
- **THEN** it reports `application/json` alone

### Requirement: The JSON codec

The standard JSON codec SHALL claim `application/json`, write `application/json; charset=utf-8` at order 100, take any value, honour a type's own JSON methods, and merge a decoded body into what the target already holds. Decoding SHALL fail with the module's trailing-data error when anything but whitespace follows the value, without repeating the body in the error.

#### Scenario: Merging into a set field
- **WHEN** `{"name":"a"}` is decoded into a struct whose `id` field is already set
- **THEN** the struct holds `name` `a` and keeps its `id`

#### Scenario: A type's own method
- **WHEN** a value implementing `json.Marshaler` is encoded
- **THEN** the output is what its `MarshalJSON` returns

#### Scenario: A second value
- **WHEN** `{"name":"a"}{"name":"b"}` is decoded
- **THEN** decoding fails with the trailing-data error

#### Scenario: A stray byte
- **WHEN** `{"name":"a"} x` is decoded
- **THEN** decoding fails with the trailing-data error

#### Scenario: Trailing whitespace
- **WHEN** `{"name":"a"}` followed by a newline is decoded
- **THEN** decoding succeeds

#### Scenario: A body that fails after its value
- **WHEN** the reader returns an error of its own after `{"name":"a"}`
- **THEN** decoding fails with that error, not the trailing-data error

### Requirement: The protobuf codec

The binary protobuf codec SHALL claim `application/x-protobuf`, `application/protobuf` and `application/vnd.google.protobuf`, write `application/x-protobuf` at order 10, take proto messages only, and merge a decoded body into the target. Given a value or target that isn't a proto message, encoding and decoding SHALL fail with `ErrNotMessage` naming its type.

#### Scenario: Merging into a set field
- **WHEN** a protobuf body setting only `name` is decoded into a message whose `id` is already set
- **THEN** the message holds the decoded `name` and keeps its `id`

#### Scenario: Not a message
- **WHEN** a struct that isn't a proto message is encoded with the protobuf codec
- **THEN** encoding fails with `ErrNotMessage`, naming the struct's type

### Requirement: The protojson codec

The protojson codec SHALL claim `application/json` and write `application/json; charset=utf-8` at order 20, taking proto messages that implement neither `json.Marshaler` nor `json.Unmarshaler`, with the proto3 JSON mapping. It SHALL discard unknown fields and merge a decoded body into the target.

#### Scenario: The proto3 JSON mapping
- **WHEN** a plain proto message whose `tenant_id` is `t1` is encoded
- **THEN** the output names the field `tenantId`

#### Scenario: A message with its own JSON methods
- **WHEN** the protojson codec is asked whether it can encode a proto message implementing `json.Marshaler`
- **THEN** it can't, so a chain passes the message to the standard JSON codec

#### Scenario: Unknown fields
- **WHEN** a body with a field the message doesn't define is decoded into a plain proto message
- **THEN** decoding succeeds, and the unknown field is ignored
