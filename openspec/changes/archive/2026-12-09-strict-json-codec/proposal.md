# Proposal

## Why

`codec.JSON.Decode` reads one JSON value and ignores whatever follows it, so `{"a":1}{"b":2}` or `{"a":1} garbage` decodes as if the tail weren't there. broadcast and queue each patch over it with their own `json.Valid` check before decoding; httpnegotiation doesn't, so an HTTP API built on it accepts a request body with trailing data. Separately, a codec wrapped by `codec.Ordered` is named `codec.ordered` in broadcast's and queue's `ErrUnreadableCodec` messages, because the unwrap the chain uses for its own errors isn't exported. Both are follow-ups recorded in the add-broadcast and add-codec archives.

## What Changes

- `codec.JSON.Decode` fails with a new `codec.ErrTrailingData` when anything but whitespace follows the value, so every module decoding JSON through the codec gets the same rule.
- `codec.Unwrap(c)` returns the codec `Ordered` wrapped, or `c` itself, so a module can name the codec it's reporting on.
- httpnegotiation: a request body with trailing data now fails binding as a malformed body (400 `malformed_body`) instead of being accepted.
- broadcast and queue drop their own `json.Valid` checks, now redundant, keep reporting any failed JSON decode as `ErrInvalidJSON`, and name an unreadable codec through `codec.Unwrap`.
- httprestclient: response bodies decode through the same codec, so an upstream response with trailing data now fails to decode (Saif chose one strict rule everywhere); its README says so.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `codec`: the JSON codec rejects trailing data; a wrapped codec can be unwrapped.
- `httpnegotiation`: a body with trailing data is a malformed body.
- `broadcast`: an unreadable codec is named as its own type, not the ordering wrapper.
- `queue`: gains the unreadable-codec requirement broadcast has, naming the codec as written.

Two small visible changes beyond these: broadcast's and queue's `ErrInvalidJSON` no longer applies trailing-data strictness to third-party `+json` codecs that stream their decode (design.md Decision 2), and their startup error text names the wrapped codec's type.

## Impact

- `codec` 0.1.0 to 0.2.0 (minor): new exports `ErrTrailingData` and `Unwrap`, and a behaviour change in `JSON.Decode`.
- `http/httpnegotiation` 0.4.0 to 0.5.0 (minor, since its go.mod raises codec to a new minor): re-exports `ErrTrailingData` beside the codec sentinels it already re-exports (`ErrDuplicateMediaType`, `ErrInvalidMediaType`). A client sending trailing data now gets a 400.
- `broadcast` to the next minor above what's published (0.2.0 if fix-broadcast-frame-path hasn't landed, else 0.3.0) and `queue` 0.1.1 to 0.2.0 (minor, go.mod raises codec): no API change.
- `http/httprestclient` 0.4.3 to 0.4.4 (patch): README note only; its decoding becomes strict through the codec an app's build selects.
- Two pull requests, by release tier: `codec` first; then httpnegotiation, broadcast, queue and httprestclient, requiring the published codec.
