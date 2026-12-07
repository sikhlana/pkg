# Design

## Context

See proposal.md for why. The decisions below were settled with Saif in explore on 2026-12-07, while planning `broadcast` and `messagebus`, which both need payload codecs.

What `http/httpnegotiation` (0.3.0) holds today, read from origin/main:

- `codec.go`: `Codec`, `OrderedCodec`, `Ordered`, and unexported helpers for a codec's order, unwrapping `Ordered`, and recognising an absent codec (nil, or a nil pointer, func, map, slice or channel behind the interface).
- `json.go`: `JSON`, on `encoding/json`. Its godoc says `Module` plugs it in.
- `protobuf/`: a package in the same module, holding `Codec` (binary), `JSONCodec` (protojson), `ErrNotMessage` and a `Module` that plugs both into `CodecGroup`. The module already requires `google.golang.org/protobuf`.
- `negotiator.go`: `NewNegotiator` validates and normalises each codec's claims (`claimsOf`, `mime.ParseMediaType`), sorts by order then written media type, fails on overlapping claims at equal order (`checkOverlaps`), and indexes exact and range claims. `decoder` merges the exact and range chains for a media type in order and returns the first codec that can decode the target; `supported` lists what a target decodes from. The rest is HTTP: `Bind`, `Claims`, the body's media type from a request, Accept negotiation through `elnormous/contenttype` offers, and the HTTP failures.
- `errors.go`: `ErrDuplicateMediaType` and `ErrInvalidMediaType`, which only building a chain returns, beside the HTTP sentinels and `Error`, which renders through `httpproblem`.
- `text.go`: `Text`, decode-only for `text/*` into a `body`-tagged field.

`httpnegotiation.Codec` is referenced 277 times across httprouter, httprestclient, httpopenapi, httprouter/pagination and httproutertest, and `protobuf.Codec` and `protobuf.JSONCodec` about 90 times more.

## Goals / Non-Goals

**Goals:**

- One codec interface, one set of codecs and one set of chain rules, importable without HTTP.
- No caller of httpnegotiation changes a line.
- httpnegotiation's behaviour, every requirement in its spec, unchanged.

**Non-Goals:**

- Codec groups or fx wiring in `codec`. Each consumer owns its group, so plugging a codec into an app's HTTP API never changes another consumer's wire format.
- Moving `Text`. It's a decode-only adapter for HTTP text bodies into a `body`-tagged field, which no other consumer needs.
- Streaming, framing or compression. A codec still decodes one value from a reader and encodes one to a writer.
- Migrating httprouter, httprestclient, httpopenapi or httproutertest to import `codec` directly.
- httprestclient's own copy of the chain lookup (`exactClaims`, `chainOf` in `negotiation.go`). Exporting a chain lookup for it is parked until a real codec needs it; `Chain.All` and `Chain.Claimed` are the likely seam when it's picked up. Open follow-up.

## Decisions

### 1. A root module, `codec`, with `codec/protobuf` inside it

`codec` sits at the repo root, as `kernel` and `kernelrun` do: it's a primitive several groups build on (http now, broadcast and messagebus next), so no group directory owns it. `encoding/codec` would start a category directory for a single module.

The protobuf codecs stay a package inside the module, as they are inside httpnegotiation today, rather than a module of their own. The go command builds only imported packages, so an app that never imports `codec/protobuf` doesn't compile protobuf. Its go.mod still lists the requirement, which every app that speaks protobuf at its boundaries carries anyway. A separate module would add a second release tier for no consumer that benefits.

### 2. The chain moves with the codecs

Moving only the interface and the codecs would leave broadcast and messagebus to copy the ordering, overlap and lookup rules, and keep them in step with httpnegotiation's by hand. `codec` gets:

- `NewChain(codecs ...Codec) (Chain, error)`: validates and normalises each codec's claims (lowercased, each once, `ErrInvalidMediaType` for a malformed one), leaves out absent codecs and codecs claiming nothing, sorts by order then written media type (or first claim), fails with `ErrDuplicateMediaType` on overlapping claims at equal order, and indexes exact and range claims. The zero `Chain` has no codecs, and every method works on it.
- `Chain.Codecs()`, in chain order, and `Chain.All() iter.Seq2[Codec, []string]`, each codec with the normalised claims the chain stored, so a consumer building offers reads them without re-validating claims that can no longer fail. The yielded slices are the chain's own, and godoc says they must not be modified: the only consumer reads them once, at build time, so cloning per call would buy nothing.
- `Chain.Claimed(mediaType) bool`: whether any codec claims a media type, exactly or through its range, without asking any codec about a target. httprouter asks this on every request with a body.
- `Chain.Decoder(mediaType, target) (Codec, bool)`, `Chain.Encoder(v) (Codec, bool)` and `Chain.Supported(target) []string`.

`Claimed` and `Decoder` take a bare media type, matched without case, not a full content type. Every caller has already parsed its header or envelope field once, for its own use (the negotiator needs the bare type for its no-body check and `Error.MediaType`), so parsing again inside the chain would add a `mime.ParseMediaType` call, and its params map, per request body. A content type that doesn't parse is the caller's to treat as unclaimed, as the negotiator does today. `Encoder` is new: the negotiator's open-Accept path picks the first able codec through contenttype's offer order, and broadcast and messagebus have no Accept header at all, so they need the plain "first writing codec that can encode this" rule.

`Negotiator` holds a `codec.Chain` by value, built in `NewNegotiator`; it never changes after it's built, so copying is safe, and the zero `Negotiator` keeps its zero-value guarantees (claims nothing, binds nothing, has no codecs). It keeps its offers, `Bind`, `Claims`, `Respond` and errors. Its offers come from `Chain.All`, `Claims` from `Chain.Claimed`, decoding from `Chain.Decoder`, its 415 `supported` member from `Chain.Supported`.

The alternative of a `Chain` beside an unchanged `Negotiator` would keep two copies of the rules. Rejected.

### 3. Aliases keep httpnegotiation's API

httpnegotiation keeps every exported name:

- `type Codec = codec.Codec`, `type OrderedCodec = codec.OrderedCodec`, `type JSON = codec.JSON`, and in its protobuf package `type Codec = protobuf.Codec` and `type JSONCodec = protobuf.JSONCodec`;
- `var ErrDuplicateMediaType = codec.ErrDuplicateMediaType`, the same for `ErrInvalidMediaType` and `protobuf.ErrNotMessage`, so the values are identical and `errors.Is` matches either name;
- `func Ordered(order int, c Codec) OrderedCodec`, forwarding to `codec.Ordered`. A function can't be aliased, and a `var` holding the function would change the export's kind.

Migrating the 277 references instead would touch five modules for no behaviour change, and every one would need its own release. The aliases are the whole compatibility layer; godoc on each says to prefer the `codec` name in new code.

### 4. codec has no Module, no group

`codec` is a utility package of interfaces, plain types and one constructor, so per the constitution it exports no `Module`. `CodecGroup`, `ProvideCodec`, `Module` and `protobuf.Module` stay in httpnegotiation, where its consumers collect them. Broadcast will add its own group (`broadcast:codec`) when it lands, and the wire format replicas agree on can't shift because someone added a codec to the app's HTTP API.

### 5. Messages and godoc move as they are

The error texts (`duplicate media type: "application/json" claimed by T and U at order 5`) and the codecs' behaviour move unchanged, so httpnegotiation's existing tests are the regression check, with one edit. The messages name codecs with `%T`, which prints a type's defining package, so once `JSON` is an alias the startup errors name `codec.JSON` where they named `httpnegotiation.JSON`. The two expected names in `TestNegotiatorEqualOrdersOverlap` ("same type" and "cased") change accordingly, and no other test is edited. `protobuf.Codec` and `Text` print as before: the first's printed name is `protobuf.Codec` in both packages, and the second doesn't move. Godoc that mentions httpnegotiation (`JSON`'s "Module plugs it in", protobuf's mentions of routers and REST clients) is reworded for a transport-neutral package.

## Risks / Trade-offs

- [The release check may call defined-type-to-alias incompatible] → pre-1.0 that's a minor bump for httpnegotiation, which the change takes anyway; callers compile unchanged.
- [A behaviour change hides in carving `Chain` out of `negotiator.go`] → httpnegotiation's tests must pass with only the two `%T` names edited (Decision 5); the codec spec's scenarios are tested in `codec` itself.
- [Startup errors naming the JSON codec now say `codec.JSON`] → only a message changes; nothing matches on it but the two tests Decision 5 names.
- [Two names for one type confuse readers] → godoc on each alias names the `codec` type, and the httpnegotiation README says the codecs live in `codec`.
- [httpnegotiation requires an unpublished `codec`] → two pull requests, one per tier: `codec` first, httpnegotiation once `codec/v0.1.0` is tagged.

## Migration Plan

1. Pull request 1: the `codec` module at 0.1.0, registered in `go.work`, with its README row. Merging publishes `codec/v0.1.0`.
2. Pull request 2: httpnegotiation requires `codec` v0.1.0, gains the aliases and the chain-backed `Negotiator`, and bumps its minor version; docs updated; the change archived on the same branch.

Rolling back is reverting pull request 2; `codec` stays published, unused.

`codec`'s spec reaches `openspec/specs/` when pull request 2 archives the change, so between the two merges the published module has no main spec. That's accepted: pull request 2 follows as soon as `codec/v0.1.0` is tagged, and hand-syncing one delta early would mean archiving with `--skip-specs` and syncing httpnegotiation's by hand too.

## Docs rollup at archive

The reason codecs sit outside http, and the "each consumer owns its group" rule, belong in docs/: a short `docs/codec.md`, linked from the httpnegotiation section of `docs/http.md`, whose claim that the core package imports only the standard library and contenttype changes to name `codec` too, and whose claim that the protobuf codec lives in httpnegotiation's subpackage changes to say the codecs live in `codec/protobuf` and only their `Module` stays there.

## Review fixes

Round 1 (2026-12-07), on the codec module:

1. `NewChain` sorted by order, then by the written media type (or first claim), so two codecs of equal order writing the same media type with disjoint claims stayed in argument order, breaking "order never depends on the arguments". The sort now breaks that tie on the first claim, which always differs there, since overlapping claims at equal order already fail the chain. The codec spec's overlap requirement names the extra tie-break; `NewChain`'s and `Chain`'s godoc and the README do too, and `TestChainOrderIndependentOfArguments` covers two codecs at order 0 writing application/json.
2. `protobuf.ErrNotMessage`'s godoc said a chain never hands a non-message to a codec, but a `Chain` only returns codecs and never calls Decode or Encode. It now says a caller using the codec `Chain.Decoder` or `Chain.Encoder` returned, with the same target or value it asked about, never sees it.

Section 2, round 1 (2026-12-07), on httpnegotiation:

- The codec chain's first-claim tie-break reaches httpnegotiation through `codec.Chain`, so the httpnegotiation delta gains a MODIFIED "Equal orders on an overlapping claim fail startup" requirement naming it, with the scenario "Two codecs writing one type". `NewNegotiator`'s godoc names it too.

1. No negotiator test covered the new scenario. `TestOrderTiesSameWrittenTypeBrokenByFirstClaim` builds a negotiator from two codecs at order 0, both writing application/json and claiming application/merge-patch+json and application/problem+json, in both registration orders, and checks that the same codec answers no Accept and `*/*`. It fails with the tie-break removed.
2. The httpnegotiation README's Orders section and docs/http.md's codec-order paragraph named only the written type as the tie-break; both now add "then by the first it claims".
3. The protobuf aliases' godoc said "Prefer that name in new code" after mentioning httpnegotiation.JSON, which read as recommending it. Both now name codec/protobuf's type outright.
4. docs/http.md said the core package imports only the standard library, contenttype and codec; it imports fx too, which the sentence now names.


## Outcome

Shipped in two pull requests, as the Migration Plan said: sikhlana/pkg#94 (`codec` 0.1.0, released 2026-12-07) and the httpnegotiation pull request (0.4.0) that archives this change.

Deviations from the reviewed proposal:

- The first-claim tie-break (Review fixes, round 1) is new behaviour for both `codec` and httpnegotiation, recorded as a codec spec sentence and a MODIFIED httpnegotiation requirement.
- `http/httpnegotiation/protobuf` keeps its Bind, Respond and open-Accept tests, since they cover httpnegotiation's own protobuf requirements; only the five tests that called the codecs directly moved.

Open follow-ups:

- httprestclient's own chain lookup (`exactClaims`, `chainOf`) stays parked until a real codec needs an exported lookup (Non-Goals).
- For broadcast and messagebus, where payloads are whole blobs and the content type travels with them: `JSON.Decode` ignores bytes after the first value, and `NewChain` doesn't check that a codec's written media type is one it claims. Both are unchanged behaviour here; their designs decide.
- `codec/README.md` doesn't link docs/codec.md yet; it gets the link with the next `codec` release rather than a release of its own.
