# Proposal

## Why

The codecs and the chain that orders them live in `http/httpnegotiation`, but nothing in them is about HTTP: a codec reads an `io.Reader` and writes an `io.Writer`. The planned `broadcast` and `messagebus` modules need the same JSON, protobuf and protojson codecs and the same chain rules to encode payloads, and importing `httpnegotiation` would pull `httpproblem` and an Accept-header parser into every app that broadcasts over Redis.

## What Changes

- New module `codec` with two packages:
  - `codec`: the `Codec` and `OrderedCodec` interfaces, `Ordered`, the standard `JSON` codec, and a `Chain` built from codecs that orders them, fails on malformed or overlapping claims, and answers whether a media type is claimed, which codec decodes a media type into a target, which codec encodes a value, and which media types a target can be decoded from;
  - `codec/protobuf`: the binary protobuf codec, the protojson codec and `ErrNotMessage`.
- `ErrDuplicateMediaType` and `ErrInvalidMediaType` move to `codec`, since building a chain is what returns them.
- `http/httpnegotiation` keeps every export it has: `Codec`, `OrderedCodec` and `JSON` become type aliases of `codec`'s, `Ordered` forwards to `codec.Ordered`, and the two sentinels are re-exported as the same values, so `errors.Is` matches either name. Its `Negotiator` is built on a `codec.Chain` and keeps only the HTTP parts: binding a request, claiming a body, Accept negotiation and the HTTP failures.
- `http/httpnegotiation/protobuf` keeps `Codec`, `JSONCodec` and `ErrNotMessage` as aliases and a re-exported value, and keeps its `Module`, which plugs the codecs into httpnegotiation's group.
- `Text`, `Module`, `CodecGroup`, `ProvideCodec`, `Respond` and every HTTP error stay in `httpnegotiation`. Codec groups belong to the modules that collect them.

## Capabilities

### New Capabilities

- `codec`: encoding and decoding values by media type through ordered chains of codecs, with JSON, protobuf and protojson codecs, independent of any transport.

### Modified Capabilities

- `httpnegotiation`: its codec types, its `Ordered` and its chain-building sentinels are the `codec` module's, so a codec written against either package works with both. Its negotiation behaviour is unchanged, except that startup errors naming the JSON codec name it `codec.JSON`.

## Impact

- `codec`, new at 0.1.0: interfaces, plain types and a plain constructor (`NewChain`); no Module, no Config, no runner. Requires the standard library and `google.golang.org/protobuf` at the version httpnegotiation already pins, the latter only for `codec/protobuf`.
- `http/httpnegotiation`: its exported API keeps every name. `Codec`, `OrderedCodec`, `JSON`, `protobuf.Codec` and `protobuf.JSONCodec` change from defined types to aliases, which the release check may report as incompatible; pre-1.0 that's a minor bump either way, and callers compile unchanged. Its internals move to `codec`, and it gains a requirement on `codec`.
- `http/httprouter`, `http/httprestclient`, `http/httpopenapi` and `testing/httproutertest`: untouched. They keep importing `httpnegotiation` and pick up `codec` indirectly when they next raise their httpnegotiation requirement.
- `codec` is registered in `go.work` and gets a root README row. It ships in its own pull request before httpnegotiation's, since httpnegotiation's go.mod must require a published `codec`.
