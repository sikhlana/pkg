## Why

httpnegotiation assumes every proto message implements `json.Marshaler` and `json.Unmarshaler`, as messages generated with the mfridman go-json plugin do. A consumer using plain protoc-gen-go output gets the wrong JSON with no error: snake_case field names, numeric enums, `{"seconds":…}` timestamps. Correct proto3 JSON bodies then fail to decode or bind nothing, and httpvalidation names fields the client never sent. The fix needs a codec that answers `application/json` for proto messages only, but today's negotiator can't express that: JSON and the text binder are special cases, one media type has exactly one codec, and a codec can't turn a value down and pass it to the next. Validation has the same flaw: every validator runs on every value, and with dig shuffling the group, the first failure reported depends on registration order.

## What Changes

- **BREAKING** `http/httpnegotiation`: codecs form a chain per media type.
  - Every codec, JSON and text included, is an ordinary chain member provided through the codec group. The core package gains a `Module` that provides the standard JSON codec and the text codec. An app that doesn't list it has neither.
  - A codec says, before any body is read, whether it can decode into a target and whether it can encode a value. The negotiator walks the chain for a body's media type, lowest order first, and the first codec that can take the target decodes it. If every codec claiming the type declines, the result is a 415.
  - Codecs take their place from an optional `Order() int` with an `Ordered(n, c)` override, as the constitution's ordered groups do. Unlike middleware, two codecs with equal order claiming an overlapping media type fail startup, naming both. Equal orders on different media types are broken by media type, so the order never depends on dig.
  - A codec claims media types exactly or as `type/*`, and declares the Content-Type it writes, parameters included. A decode-only codec, such as text, declares none and is never offered for a response.
  - Responses are offered by the codecs that can encode the value, in chain order. An absent Accept, `*/*`, or any tie the client leaves open goes to the first such codec. JSON is no longer the default by special case.
  - Negotiation failures render as conformant httpproblem problems, with a code and extension members: 400 `malformed_body`, 415 `unsupported_media_type` with a `supported` member, and 406 `not_acceptable` with an `available` member. Responding with no codecs at all is a 500 (`ErrNoCodec`), not a 406. A decoder's message never reaches the problem.
  - `ErrDuplicateMediaType` now means equal order with an overlapping claim, and names both codecs.
- **BREAKING** `http/httpnegotiation/protobuf`: `Module` provides the binary codec and a new protojson codec. protojson claims `application/json` ahead of the standard JSON codec, and takes proto messages that implement neither `json.Marshaler` nor `json.Unmarshaler`, decoding with unknown fields discarded and merging into the target. Every other value passes on to the standard JSON codec, so messages generated with a JSON plugin encode exactly as before. The binary codec takes a lower order than protojson, so a proto message answered to `*/*` or no Accept goes out as `application/x-protobuf`.
- **BREAKING** `http/httpvalidation`: a validator says which values it supports. Every validator that supports a value runs, and their failures merge into one 422 whose entries are sorted by field path, so the response no longer depends on group order. The struct validator joins the validator group through a new `Module`, built from the rule group, and supports a struct only when it or a type it reaches carries `validate` tags or a struct-level rule, so proto messages skip the go-playground walk. `NewSet` no longer adds the struct validator itself.
- `http/httpvalidation/protobuf`: the validator supports proto messages only.
- **BREAKING** `http/httprouter`: routers bind and respond through the chain. A `text/xml` body into a target without a `body` field becomes a 415 instead of binding as XML through Echo (`application/xml`, which no codec claims, still goes to Echo). `ProviderParams` drops `Rules`, since rules now reach the struct validator through httpvalidation's `Module`.
- **BREAKING** `http/httprestclient`: resty decodes and encodes each claimed media type through the chain, `application/json` included. Accept lists the first claimed media type of every codec that can decode the result, in chain order, with falling q-values. Content-Type is that of the first codec that can encode the body; `string`, `[]byte` and `io.Reader` bodies keep resty's detected type. Plain-struct results now send `Accept: application/json`.
- Documentation: the READMEs of httpnegotiation and httpvalidation, and `docs/http.md`, state that a proto app lists both `protobuf` modules, and that without them, JSON is the field-by-field `encoding/json` encoding and constraints go unchecked, with no error.
- Left out: `+json` suffix claims (`application/vnd.api+json`), parked; a separate client-side preference; a vtprotobuf fast path.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `httpnegotiation`: codec chain per media type, with order, overlap failures and decline-before-read; JSON and text as ordinary codecs from the core `Module`; wildcard claims; decode-only codecs; offers in chain order; httpproblem-conformant 400, 415 and 406; 500 with no codecs; the protojson codec in the protobuf module.
- `httpvalidation`: validators declare support; every supporting validator runs and failures merge in field order; the struct validator comes from the core `Module`.
- `httprouter`: binding and responding follow the chain; `text/xml` without a body field is a 415; validation needs httpvalidation's `Module`.
- `httprestclient`: encoding and decoding through the chain, `application/json` included; Accept and Content-Type from chain order.

## Impact

- **`http/httpnegotiation`:** exported API changes, breaking. `Codec` gains `Order`, `ContentType`, `CanDecode` and `CanEncode` in place of `Supports`. A new `Module`, `Ordered`, an exported JSON codec and text codec, a problem error type, and `ErrNoCodec`. `JSON` loses its built-in status, and the zero `Negotiator` offers nothing.
- **`http/httpnegotiation/protobuf`:** exported API grows (`JSONCodec`). `Module` now provides two codecs, and `Codec` implements the new interface.
- **`http/httpvalidation`:** exported API changes, breaking. `Validator` gains `Supports`, `NewSet` loses its rules parameter, and a new `Module` provides the struct validator.
- **`http/httpvalidation/protobuf`:** exported API grows (`Validator.Supports`). Internals otherwise unchanged.
- **`http/httprouter`:** exported API changes, breaking: `ProviderParams.Rules` goes. Internals: the binder and responder follow the chain, and Echo gets only unclaimed media types.
- **`http/httprestclient`:** exported API unchanged. Internals: per-media-type resty registration through the chain, and header selection.
- **Apps:** every app that binds or responds through httprouter or httprestclient lists `httpnegotiation.Module`, and every app that validates lists `httpvalidation.Module`.
- **New dependencies:** none. `google.golang.org/protobuf/encoding/protojson` is part of the module httpnegotiation/protobuf already requires.
- **Release:** two tiers. httpnegotiation and httpvalidation publish first, then httprouter and httprestclient require their published versions.
