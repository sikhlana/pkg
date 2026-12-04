## Context

See proposal.md for why. Today's negotiator (`http/httpnegotiation/negotiator.go`) keys one codec per media type in `byType`, rejects any codec claiming `application/json` (`NewNegotiator`), hard-wires `JSON{}` in `codec()`, offers JSON first in `negotiate`, and handles `text/*` through a separate text binder. `Codec.Supports` answers for decoding and encoding alike. `Respond` falls back to a zero `Negotiator`, which has the built-ins. httprestclient registers each plugged codec with resty by media type and leaves JSON to resty.

Facts this design rests on, checked during exploration:

- Plain `encoding/json` on protoc-gen-go output writes `{"request_type_url":"x","syntax":2}` where protojson writes `{"requestTypeUrl":"x","syntax":"SYNTAX_EDITIONS"}`, and `{"seconds":…}` for a Timestamp. Decoding a protojson-shaped enum fails. `structpb` messages carry their own `MarshalJSON`, while `timestamppb` doesn't.
- `protojson.UnmarshalOptions` has no `Merge`. `Unmarshal` calls `proto.Reset(m)` first (`encoding/protojson/decode.go:70`).
- contenttype's `GetAcceptableMediaType` picks the highest weight, then the earliest entry in the client's Accept header, then the earliest available offer. So offer order breaks exactly the ties the client leaves open.
- httpproblem's `From` already derives `code` from the status text (`unsupported_media_type`, `not_acceptable`, `bad_request`) and never renders `err.Error()`. What negotiation errors lack today is extension members, and a code that tells a malformed body apart from any other 400.
- resty (v3.0.0-rc.4) looks an encoder or decoder up by the full lowercased Content-Type, parameters included, then by the fallback key `json` for any type containing "json" (`inferContentTypeMapKey`). Its own JSON is registered under that key.

## Goals / Non-Goals

**Goals:**

- No codec has a special status: JSON, text and protobuf come through the same group, interface and chain.
- Codec choice never depends on dig's group order.
- A proto app gets the proto3 JSON mapping without a protoc plugin, and plugin users see the same bytes as today.
- The predicate a codec answers is enough for decoding, offering and client headers, with no trial encoding.

**Non-Goals:**

- `+json` suffix claims on the server (parked).
- A client-side preference separate from codec order.
- A vtprotobuf fast path.
- XML decoding through a codec.

## Decisions

### 1. One `Codec` interface with directional predicates

`Codec` has six methods:

| Method | Answers |
|---|---|
| `MediaTypes() []string` | The media types it claims for decoding: exact, or `type/*` |
| `ContentType() string` | The type it writes, parameters included. Empty means decode-only |
| `CanDecode(target any) bool` | Whether it can decode into the target |
| `CanEncode(v any) bool` | Whether it can encode the value |
| `Decode(io.Reader, any) error` | Decodes a body into the target |
| `Encode(io.Writer, any) error` | Encodes the value |

`Supports` is gone. Its single answer couldn't say "decode only", which text needs. The first claimed media type is what the client lists in Accept.

Alternatives considered:

1. **Return `(handled bool, err)` from `Decode` and pass on when `false`, the shape proposed in exploration.** Rejected for two reasons. A codec that reads the body and then declines leaves the next one an empty stream. And `respond` and the client's Accept need the answer before anything is encoded, with no bytes to try on.
2. **Separate `Decoder` and `Encoder` interfaces with a group each.** Rejected: it means two groups, three `Provide*` helpers, and `ProvideCodec` registering one constructor's result into both. An empty `ContentType` says "decode-only" with one interface and one group.

### 2. Order: the constitution's shape, with one exception for ties

A codec may implement `Order() int`, lower first, 0 when absent. `Ordered(n, c)` replaces that order, and unwraps rather than nests. A nil codec, or a nil behind `Ordered`, is left out. All of this is the constitution's ordered-group rule (`openspec/config.yaml`, `docs/middleware.md`).

The exception, agreed in exploration: equal orders on overlapping claims fail startup with `ErrDuplicateMediaType` naming the media type and both codecs (`%T`). Two claims overlap when they're equal, or one is `type/*` and the other shares its type. For middleware, a tie only changes where a link sits, which most middleware doesn't care about. For codecs, a tie decides which codec decodes a body or answers `*/*`, a behaviour change from one start to the next. Equal orders on claims that don't overlap are broken by the codec's `ContentType`, or by its first claimed type for a decode-only codec, so offers are deterministic too. Order across types only matters for offers and Accept, which include only codecs that write, so the fallback key exists only to make the sort total.

Orders shipped:

| Codec | Order |
|---|---|
| Plugged codec without an order | 0 |
| `protobuf.Codec` (binary) | 10 |
| `protobuf.JSONCodec` | 20 |
| `httpnegotiation.JSON` | 100 |
| `httpnegotiation.Text` | 100 |

JSON and Text don't overlap. A codec that declares nothing lands ahead of the core ones, the useful default for a codec an app writes to take over a type. Each README documents its numbers.

Alternatives considered:

1. **A "priority" number, higher first.** Rejected: the constitution already names the shape.
2. **Two levels, built-in and plugged.** Rejected once the built-ins became ordinary group members.

### 3. Chains are built once; lookups don't cache client input

`NewNegotiator` sorts codecs into a chain per exact claim and per `type/*` claim. A body's chain is its exact chain merged with its type's range chain by order. Overlaps at equal order are already rejected, so the merge is deterministic. It walks two short sorted slices, with no allocation.

Claims are checked as the chains are built: one that doesn't parse with `mime.ParseMediaType`, has no `/` (which `mime.ParseMediaType` accepts), carries parameters, or has `*` as its type fails with `ErrInvalidMediaType`, naming the claim and the codec, since bodies match by bare type and only `type/*` ranges are looked up, so such a claim would never match.

Chains aren't cached per media type seen: media types come from client headers, so such a cache would grow with whatever clients send.

- **Per-request cost:** one merge walk and one `CanDecode` call per codec until one accepts.
- **On respond:** one `CanEncode` per offer, as today with `Supports`, filling a stack-sized offer array (a fixed-size array sliced to length, spilling to the heap only past its capacity), so the hot path doesn't allocate for the offer list. The 406 `available` member is built from the same filtered list, only on the failure path.

### 4. `Bind`: claimed, declined, unclaimed

A body is claimed when its chain is non-empty. The first codec that accepts the target decodes it. A decoding failure becomes `ErrMalformedBody`, wrapping the decoder's error. If every codec declines, the result is `ErrUnsupportedMediaType`. An unclaimed body is left to the caller, which is Echo's binder in httprouter.

Text in the chain makes `text/xml` without a `body` field a 415, agreed in exploration. `application/xml` stays unclaimed. Without the core module, `application/json` is unclaimed, so httprouter's Echo binder still decodes it.

### 5. Offers and the open Accept

`NewNegotiator` builds the candidate offers once, in chain order. A codec that writes is offered under its `ContentType`, parameters included, and under every other exact type it claims. So `protobuf.Codec` is offered as `application/x-protobuf`, `application/protobuf` and `application/vnd.google.protobuf`, as today's negotiator does (`TestProtobufRespond` asserts all three). contenttype compares type and subtype literally and knows no aliases. Range claims are never offered, and a decode-only codec isn't offered at all. Whichever offer matches, the response carries the codec's `ContentType`.

Per request, `negotiate` first filters the candidates by `CanEncode(v)`, then deduplicates by media type, keeping the first in chain order, and hands the result to contenttype. The order matters. Deduplicating once at build time would keep only `protobuf.JSONCodec` (order 20) for `application/json`, and since it turns down plain structs, every plain struct would get a 406 once the protobuf module is listed, while `httpnegotiation.JSON` (order 100) sat dropped. Filtering first leaves `JSON` as the `application/json` offer for a plain struct, and `JSONCodec` for a plain proto message.

contenttype's tie-break (see Context) then makes an absent Accept or `*/*` go to the first codec that can encode the value, while the client's q-values and listing order still come first.

An encoder's `ContentType` is parsed with its parameters, so `application/json; charset=utf-8` still matches an Accept naming that charset. That replaces the hard-wired charset offer.

A negotiator with no codecs fails `Respond` with `ErrNoCodec`, a plain error that httpproblem renders as a generic 500. That's the server's fault, so it gets no client-facing code. `Respond` without a negotiator on the context behaves as an empty one.

### 6. Problem-conformant errors

An exported `*Error` in `errors.go` carries:

- the sentinel;
- the media type;
- the list of types for the extension member: `supported` for a 415 (types whose chain has a codec accepting the target), `available` for a 406 (offers that can encode the value);
- the decoder's error, for a 400.

It implements `StatusCode`, `Code`, `Extensions` and `Unwrap() []error` (the sentinel and the cause), so `errors.Is` matches both. Codes: `malformed_body` for 400, and `unsupported_media_type` and `not_acceptable` for the others, matching what httpproblem derives today so nothing a client sees changes for them.

It implements no `Detailer`, so the decoder's message, which can name Go types (`cannot unmarshal string into Go struct field Method.syntax of type typepb.Syntax`), never reaches the problem. The core still doesn't import httpproblem: it implements httpproblem's interfaces by shape, as httpvalidation does.

### 7. Core codecs come through the group, from a core `Module`

`httpnegotiation.Module` (`fx.Module("httpnegotiation", ...)`) provides `JSON` and `Text` through `ProvideCodec`. The routers and clients don't include it, and an app that doesn't list it has no JSON, agreed in exploration. The symptoms are loud:

- every `Respond` returns a 500;
- unclaimed JSON still binds through Echo.

Plain net/http users build `NewNegotiator(httpnegotiation.JSON{}, httpnegotiation.Text{})`.

### 8. protojson in the protobuf subpackage

`protobuf.JSONCodec` claims `application/json` and writes `application/json; charset=utf-8`:

- **`CanDecode`:** a proto message that isn't a `json.Unmarshaler`.
- **`CanEncode`:** a proto message that isn't a `json.Marshaler`.
- **`Decode`:** reads the body, unmarshals with `protojson.UnmarshalOptions{DiscardUnknown: true}` into `m.ProtoReflect().New()`, and `proto.Merge`s that into the target. That's one extra message allocation, needed because protojson resets its target and the merge guarantee says both codecs treat a pre-filled target alike. `DiscardUnknown` matches `encoding/json`'s leniency, so adding a field never 400s older clients.
- **`Encode`:** `protojson.Marshal`.

Deferring to the message's own JSON methods keeps go-json users byte-for-byte unchanged, plugin options included. `protobuf.Module` provides both codecs. Both stay exported, so an app replacing the binary codec lists `httpnegotiation.ProvideCodec` for `JSONCodec` alone.

No new dependency: `encoding/protojson` is part of `google.golang.org/protobuf`, which the subpackage already requires.

### 9. httprestclient walks the chain through resty's registry

For every exact claimed media type, the client registers one encoder and one decoder function that walk that type's chain: `CanEncode` on the body, `CanDecode` on the target. When a codec claims `application/json`, it also registers that chain under resty's fallback key `json`. Without such a codec, as in an app without the core module, nothing is registered there and `application/json` stays with resty's own JSON, matching the server-side scenario "JSON without the core module". Otherwise responses written as `application/json; charset=utf-8`, which our own routers now send, would miss the exact key and reach resty's JSON, skipping protojson.

As a result, every content type resty already treated as JSON, `application/problem+json` included, decodes through the JSON chain. Problem bodies decode into plain structs, so the standard JSON codec takes them as before.

Range claims aren't registered: resty keys by concrete type, and the only range codec, `Text`, is decode-only.

Headers, unless the caller sets them:

- **Accept:** the first claimed type of each codec with a `ContentType` whose `CanDecode(result)` holds, in order, deduplicated, with q falling by 0.1 from 1.
- **Content-Type:** the `ContentType` of the first codec whose `CanEncode(body)` holds, except for `string`, `[]byte` and `io.Reader` bodies, which the middleware leaves alone. resty writes those as they are, without calling any encoder (`handleRequestBody`'s switch on `r.Body`), and without our header detects their type itself (`detectContentType`: a string is `text/plain`, a `[]byte` is sniffed with `http.DetectContentType`, an `io.Reader` defaults to `text/plain`). `JSON.CanEncode` accepts any value, so without this exception file uploads and raw payloads would go out labelled `application/json`. JSON stays a general codec; the exception mirrors resty's own switch.

Order is the client's preference too. With the shipped orders, a proto result asks for `application/x-protobuf, application/json;q=0.9`, today's header, now derived rather than hard-coded.

### 10. Validators declare support; failures merge

`Validator` gains `Supports(v any) bool`. `Set.Validate` runs every validator that supports `v`:

1. Any non-`*Error` error wins and is returned as it is (a 500).
2. Otherwise the `*Error`s' entries merge into one `*Error`, stably sorted by field path (entries without a field first), then rule.
3. With no failures, the value passes.

The merged result doesn't depend on dig's order. A priority isn't needed, because validation doesn't pick one validator.

`StructValidator.Supports` reports whether the value's type is a struct, or a pointer to one, that reaches a `validate` tag or a struct-rule type through fields, pointers, slices, arrays or maps, or has a field that is, after those, an interface, since go-playground walks an interface's dynamic value and the type can't say what it holds. A field tagged `protobuf_oneof`, protoc-gen-go's oneof marker, doesn't count, so proto messages keep skipping go-playground; the tag is checked, so the core still doesn't import protobuf. It's computed once per `reflect.Type`, with a visited set for recursive types, and cached in a `sync.Map` on the validator instance. Types come from the app's code, not from clients, so the cache is bounded. Over-approximating is safe, because go-playground passes what it finds nothing to check on.

Proto messages carry `protobuf` tags, not `validate` tags, so they skip go-playground unless an app registers a struct rule on their type. In that case both validators run and their entries merge.

`httpvalidation.Module` (`fx.Module("httpvalidation", ...)`) provides the struct validator into the validator group from the rule group, through a Params-taking constructor. `NewSet(validators ...Validator) *Set` loses its rules and its error. httprouter drops `ProviderParams.Rules` and passes `Validators` straight to `NewSet`. `protobuf.Validator.Supports` is a `proto.Message` assertion.

### 11. Documenting the proto gap

Without the protobuf modules, a proto message's JSON is plain `encoding/json`'s field-by-field encoding, and its constraints go unchecked, both silently. The core packages can't recognise a proto message without importing protobuf.

The httpnegotiation and httpvalidation READMEs, and `docs/http.md`, say a proto app lists both `protobuf` modules. They also say what the app gets without them, and that `httpnegotiation.Module` and `httpvalidation.Module` are required for JSON and struct validation at all.

### Rollup into docs at archive

These are durable rationale for `docs/http.md` (the httpnegotiation and httpvalidation sections):

- Decision 1 (directional predicates, not trial decoding).
- Decision 2 (codec ties fail; the exception to `docs/middleware.md`).
- Decisions 5 and 9 (offer and Accept order; resty's `json` key).
- Decision 10 (merge, not first failure).
- Decision 11 (the gap).

`docs/middleware.md`'s "Equal orders don't fail startup" gets a pointer to the codec exception.

## Review fixes (code review, 2026-12-04, at 95bf93c)

1. **Interface fields reach validate tags (httpvalidation).** `StructValidator.Supports` didn't walk interface-typed fields, so a struct whose only route to `validate` tags was an `any` field was skipped, where 0.1.0 validated it (go-playground v10.30.6 reports `Outer.Payload.Name` failing `required`, as a value and as a pointer). An interface field now counts as reaching, except one tagged `protobuf_oneof`. Tests: `TestStructInterfaceField`, `TestStructProtoOneofSkipped`. Decision 10 and the spec's "The struct validator owns tagged structs" updated.
2. **Malformed claims fail startup (httpnegotiation).** A claim with parameters, the `*/*` range, or one that doesn't parse built without error and never matched a body, confirmed with a probe before fixing. `NewNegotiator` now fails with the new `ErrInvalidMediaType`. Test: `TestNegotiatorInvalidClaim`. Decision 3 and the new requirement "Malformed claims fail startup" added.
3. **Claims without a subtype fail startup (httpnegotiation).** `mime.ParseMediaType` accepts a value with no `/`, so a codec claiming `json` or `application` still built and never matched a body, confirmed with a probe. `claimsOf` now also rejects a parsed claim without a `/`. Test: the `no subtype` case of `TestNegotiatorInvalidClaim`. Scenario "A claim without a subtype" added under "Malformed claims fail startup".

## Outcome

### Tier 1: shipped as #62

httpnegotiation v0.2.0 and httpvalidation v0.2.0, with their protobuf subpackages, merged as #62 (`2ad4156`), with the review fixes above. Deviations from the decisions:

- `Negotiator.Claims` takes only the request. Under Decision 4 a body is claimed when its chain is non-empty, so the target went unused.
- `Ordered` returns an exported `OrderedCodec`, as httpserver's, httpclient's and log's middleware `Ordered` return theirs.
- `*Error` carries its sentinel, media type, list and cause as exported fields (`Err`, `MediaType`, `Types`, `Cause`), as `httpvalidation.Error` exports `Fields`.
- `Respond` fails with `ErrNoCodec` for a negotiator with codecs that only decode, such as Text alone, not only for one with none: it has nothing to write with.
- A `Set` breaks ties after field and rule by in, param and message, so a merged failure is identical on every start even when two validators report one field and rule.
- `Set` implements `Supports`, reporting true, so it still satisfies `Validator`.
- `Text.Encode` fails with `errors.ErrUnsupported` rather than a new sentinel.

### Tier 2: httprouter v0.7.0 and httprestclient v0.3.0

Built as Decisions 4, 5, 9 and 10 describe, on the published tier-1 versions. Deviations:

- When no codec in a media type's chain can take a value, httprestclient's chain encoder and decoder hand it to the chain's first codec, so the caller gets that codec's own error, such as protobuf's `ErrNotMessage`, as before, rather than a new sentinel.
- httprouter's standalone rule-failure test moved out: routers no longer build the struct validator, so duplicate and invalid rules are httpvalidation's to report, and a duplicate rule under fx fails startup from `httpvalidation.Module`, without httprouter's `building validator:` prefix.

### Open follow-up

httprestclient's `exactClaims` and `chainOf` (`http/httprestclient/negotiation.go`) re-derive the claim-to-chain mapping the `Negotiator` already holds, lowercasing claims where the negotiator parses them with `mime.ParseMediaType`, so the two could drift. The fix is an exported chain lookup on httpnegotiation, a v0.3.0 release and a third tier. Parked until a real codec needs it.

## Risks / Trade-offs

- [Every app must now list `httpnegotiation.Module`, and `httpvalidation.Module` to validate] → It's a breaking release with a migration note. Forgetting the negotiation module fails loudly (500s). Forgetting the validation module doesn't, so the README puts it first.
- [A proto message answered to `*/*` or no Accept is binary; curl prints bytes, and `fetch()` without an Accept gets protobuf] → This was accepted in exploration as the protobuf-first stance. Clients wanting JSON send `Accept: application/json`, and an app can reorder the codecs with `Ordered`.
- [`text/xml` into xml-tagged structs stops binding] → Accepted in exploration. `application/xml` still binds through Echo.
- [protojson output has deliberately unstable whitespace] → Tests compare JSON semantically, never byte for byte.
- [A proto message implementing only one of `json.Marshaler` and `json.Unmarshaler` goes through protojson one way and its own method the other] → JSON plugins generate both. Noted, not acted on.
- [Two validators both returning faults for one value: which fault is returned depends on order] → Both render as the same 500. Noted, not acted on.
- [More than ten codecs able to decode one result would push Accept's q below 0.1] → No realistic app has that. Noted, not acted on.
- [resty's `SetJSONEscapeHTML(false)` returns resty's own JSON encoding for JSON-like content types before looking up registered encoders (resty v3.0.0-rc.4 `middleware.go`, the `jsonEscapeHTML` check ahead of `inferContentTypeEncoder`), so protojson is bypassed for request bodies on a client that sets it] → It's resty's behaviour, and the httprestclient README says so. Noted, not acted on.
- [The client's `json` key routes every JSON-like response through the chain] → resty already treated them as JSON, and only proto results without JSON methods see a difference, which is the point.

## Migration Plan

1. **Release in two tiers.** `httpnegotiation` (with `protobuf`) and `httpvalidation` (with `protobuf`) publish first. httprouter and httprestclient then require their published versions in a second pull request.
2. **Apps** add `httpnegotiation.Module`, plus `httpvalidation.Module` if they validate, beside the protobuf modules they already list. Standalone users pass the core codecs and a struct validator explicitly. The READMEs' fx and standalone examples show both.
3. **Rollback** is pinning the previous module versions. Nothing is persisted.
