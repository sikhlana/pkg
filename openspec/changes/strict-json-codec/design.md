# Design

## Context

- `codec/json.go`: `Decode` is `json.NewDecoder(r).Decode(target)`. `codec/protobuf.JSONCodec` already reads the whole body (protojson rejects trailing data), as does the binary protobuf codec.
- `broadcast/codecs.go:64` and `queue/codecs.go:81` run `json.Valid(body)` before decoding any `application/json` or `+json` body, failing with their own `ErrInvalidJSON`. httpnegotiation streams the request body into the codec and maps a decode error to `ErrMalformedBody` (400).
- `codec/codec.go` has an unexported `unwrap` the chain uses in `ErrInvalidMediaType` and `ErrDuplicateMediaType`; broadcast and queue format `%T` of the wrapped codec in `ErrUnreadableCodec`.

## Goals / Non-Goals

**Goals:** one trailing-data rule, in the codec; codec names that read right in errors.

**Non-Goals:** strictness for other codecs' formats; rejecting unknown JSON fields (a separate policy).

## Decisions

### 1. Check after decoding, on the same decoder

After `Decode`, the codec calls the same decoder's `Token`: `io.EOF` means only whitespace followed; a token, a `*json.SyntaxError` or `io.ErrUnexpectedEOF` fails with `fmt.Errorf("%w at offset %d", ErrTrailingData, dec.InputOffset())`, which never echoes body content into logs; any other error (a body limit's 413, a reset connection, a cancelled context) is returned unchanged, so httpnegotiation still answers a limit tripped in the tail with its 413. This works on a stream, so httpnegotiation keeps streaming bodies rather than buffering them for `json.Valid`, and costs one extra read at the end. A second value, a stray byte and an unterminated tail all fail. `json.Valid` on a buffered body was rejected: it reads every body twice and needs the whole body in memory, which httpnegotiation avoids today.

### 2. Dependents drop their checks

broadcast and queue keep `ErrInvalidJSON` as a sentinel. Without `json.Valid`, their `decode` wraps any failed decode of an `application/json` or `+json` body: `fmt.Errorf("%w: decoding %q into %T: %w", ErrInvalidJSON, mt, target, err)`. So broken JSON, trailing data through `codec.JSON` (matching `codec.ErrTrailingData` too) and protojson's own failures all keep matching `ErrInvalidJSON` and keep their `error.type` `invalid_json` label; settlement is unchanged (queue dead-letters an undecodable body; broadcast counts it as the subscriber's failure). What goes is their trailing-data check over third-party `+json` codecs that stream their decode: such a codec decides its own strictness, so `{"id":1} 2` through one now decodes. The two tests asserting the old coverage (`queue/codecs_test.go`'s `TestCodecsPlusJSONTrailingData`, the `+json` subtest of `broadcast/codecs_test.go`'s `TestTrailingDataFailsEverySubscriber`) are inverted, and the `ErrInvalidJSON` godoc, README rows and the `decode` comments about streaming decoders are reworded.

### 3. Unwrap

`codec.Unwrap(c Codec) Codec` exports the existing helper unchanged. broadcast and queue format `%T` of `codec.Unwrap(c)`, and their `ErrUnreadableCodec` godoc says the codec is named as written.

### 4. httprestclient

It decodes responses through the same `codec.JSON`, so it becomes strict without a code change once an app's build selects codec 0.2.0 (Saif chose strict everywhere over a lenient path for responses). Its README notes that a response with trailing data now fails to decode.

## Risks / Trade-offs

- [An HTTP client relying on trailing data being ignored now gets a 400] → that body was malformed; the httpnegotiation README and release notes say so. Pre-1.0 minor.
- [An upstream API sending trailing data breaks httprestclient calls] → accepted for one rule; the httprestclient README names it.
- [broadcast is also touched by fix-broadcast-frame-path] → whichever merges second bumps from the first's published version; the tasks say to check.

## Migration Plan

1. Pull request 1: `codec` 0.2.0.
2. Pull request 2, once `codec/v0.2.0` is tagged: httpnegotiation, broadcast, queue and httprestclient requiring it, and the archive.
