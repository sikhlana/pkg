# Design

## Context

- `codec/json.go`: `Decode` is `json.NewDecoder(r).Decode(target)`. `codec/protobuf.JSONCodec` already reads the whole body (protojson rejects trailing data), as does the binary protobuf codec.
- `broadcast/codecs.go:64` and `queue/codecs.go:81` run `json.Valid(body)` before decoding any `application/json` or `+json` body, failing with their own `ErrInvalidJSON`. httpnegotiation streams the request body into the codec and maps a decode error to `ErrMalformedBody` (400).
- `codec/codec.go` has an unexported `unwrap` the chain uses in `ErrInvalidMediaType` and `ErrDuplicateMediaType`; broadcast and queue format `%T` of the wrapped codec in `ErrUnreadableCodec`.

## Goals / Non-Goals

**Goals:** one trailing-data rule, in the codec; codec names that read right in errors.

**Non-Goals:** strictness for other codecs' formats; rejecting unknown JSON fields (a separate policy).

## Decisions

### 1. Read the tail byte-wise after decoding

After `Decode`, the codec reads the rest of the body from `io.MultiReader(dec.Buffered(), r)`, skipping JSON whitespace (space, tab, CR, LF). The first other byte fails with `fmt.Errorf("%w at offset %d", ErrTrailingData, offset)`, the offset being the value's end (`dec.InputOffset()`) plus the whitespace skipped, so it names where the stray data starts and never echoes body content into logs. A bare `io.EOF`, compared with `==` so a wrapped EOF isn't taken for the body's end, is success. Any other read error comes back unchanged: the reader's own `io.ErrUnexpectedEOF` (a chunked body cut before its terminator, a truncated gzip stream, a body shorter than its Content-Length), a body limit's 413, a reset connection, a cancelled context, so httpnegotiation still answers a limit tripped in a whitespace tail with its 413. A stray byte before the limit is found first and answers 400 as `ErrTrailingData`, since a `MaxBytesReader` returns its last allowed bytes together with its error; the body was malformed either way. It stops at the first stray byte rather than decoding the tail, so a huge trailing string isn't buffered and a tail number overflowing float64 can't surface a decode error repeating it. This works on a stream, so httpnegotiation keeps streaming bodies rather than buffering them for `json.Valid`; the cost is reading to the body's end, so `Decode` blocks on a body kept open after a complete value until it ends or its reader fails (an HTTP server's read timeout). A second value, a stray byte and an unterminated tail all fail. `json.Valid` on a buffered body was rejected: it reads every body twice and needs the whole body in memory, which httpnegotiation avoids today. Calling the decoder's `Token` after `Decode` was the first approach and was replaced in review round 2 (below).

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

## Review fixes

Round 1, recorded 2026-12-09:

1. A reader's own `io.ErrUnexpectedEOF` after a complete value was reported as `ErrTrailingData`, because Decision 1 counted that error as trailing data unconditionally. It now counts only when non-whitespace bytes remain buffered; otherwise the reader's error comes back unchanged. Decision 1 is reworded, and `TestJSONReaderFailsAfterValue` covers a cut body straight after the value and after whitespace.
2. The offset was read after `Token` had consumed the next token, so `{"a":1}{"b":2}` reported 8 and `{"a":1} 2` 9. It is now read before `Token`, giving 7, where the tail starts; `TestJSONTrailingDataHoldsOffsetNotBody` asserts the exact message.

Round 2, recorded 2026-12-09:

1. `Token` decoded the tail into `any`, so `{"a":1} 1e999` failed with a `*json.UnmarshalTypeError` repeating the tail rather than `ErrTrailingData`, and a long trailing string was buffered whole. Decision 1 now reads the tail byte-wise, skipping whitespace, and fails at the first stray byte; `tailed` and the `io.ErrUnexpectedEOF` special case from round 1 are gone, and a wrapped `io.EOF` from the reader comes back unchanged. `TestJSONTrailingDataHoldsOffsetNotBody` adds the 1e999 tail and a long trailing string and now expects the first stray byte's offset (`{"a":1} 2` reports 8); `TestJSONReaderFailsAfterValue` adds a wrapped EOF.
2. Reading to the body's end blocks on a body kept open after a complete value; the `JSON.Decode` godoc and README row say so.
3. The `ErrTrailingData` godoc and README row say the offset is that of the first stray byte, where the stray data starts.

Round 3, recorded 2026-12-09 (nits, no code change):

1. A body limit tripped in the tail keeps its 413 only when the bytes before the limit are whitespace; a stray byte before it is reported first as `ErrTrailingData` (400). Decision 1 and task 2.1's planned test are narrowed to a whitespace tail.
2. Task 1.1 and Decision 1's heading named the replaced `Token` check; both now describe the byte-wise whitespace read.

Noted, not acted on: a reader that returns its error together with the value's last bytes and then a clean `io.EOF` loses that error; readers in practice (gzip, chunked, `MaxBytesReader`) repeat their errors.

Pull request 2, round 1, recorded 2026-12-09 (nits):

1. broadcast's and queue's `ErrInvalidJSON` wraps every failed JSON decode, so its text is now "invalid json body" (error.type stays `invalid_json`), and its godoc and README rows list broken JSON, trailing data through the standard JSON or protojson codec, and valid JSON the target can't take (wrong shape, a type's own `UnmarshalJSON` error); the godoc's dangling sentence now ends "carries the codec's error".
2. The broadcast and queue spec deltas gain MODIFIED blocks for "Payloads go through the broadcast codec chain" and "JSON and protobuf payloads decode without extra wiring": the trailing-data scenario is limited to the standard JSON and protojson codecs and a scenario has a streaming third-party `+json` codec decide for itself. The rule lives in the scenarios, not the requirement text, because `openspec validate --strict` warns on requirement text over 500 characters and refuses a MODIFIED block that drops a scenario.
3. broadcast's README and `ErrInvalidJSON` godoc name protojson beside the standard JSON codec as rejecting trailing data, as queue's do.

Noted, not acted on here: httprouter's README `body_limit` row (a stray byte before the limit now answers 400); httprouter isn't in this change, so it's a follow-up.


## Outcome

Shipped in two pull requests: sikhlana/pkg#103 (`codec` 0.2.0, released 2026-12-09) and the pull request that archives this change (httpnegotiation 0.5.0, broadcast 0.3.0, queue 0.2.0, httprestclient 0.4.4).

Deviations from the reviewed proposal, each recorded above: the trailing-data check reads the tail byte-wise instead of with `Token` (two bugs the `Token` approach caused, both reproduced in review); a body limit keeps its 413 only for a whitespace tail; broadcast's and queue's `ErrInvalidJSON` text became "invalid json body", since it now covers every failed JSON decode; the trailing-data rule sits in the broadcast and queue specs' scenarios rather than their requirement text (the strict validator's length limit).

Open follow-ups:

- httprouter's README promises a 413 above `body_limit`; under codec 0.2.0 a stray byte before the limit answers 400. Update it when httprouter moves to httpnegotiation 0.5.0.
- A reader returning its error together with the value's last bytes and a clean EOF afterwards loses that error; no real reader does this.
