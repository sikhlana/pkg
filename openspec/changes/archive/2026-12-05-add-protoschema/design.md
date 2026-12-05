# Design

## Context

See proposal.md for why. The source is an earlier internal implementation of both packages (61 and 271 lines). Neither package imports anything project-specific outside its tests: protoenum needs only `google.golang.org/protobuf`, and protoschema adds protovalidate's generated types and `github.com/invopop/jsonschema`. Upstream protoschema also imports protoenum; the port doesn't (Decision 2).

This repo already handles proto messages at the HTTP boundary: `httpnegotiation/protobuf` encodes them and `httpvalidation/protobuf` checks their protovalidate rules, naming fields by their proto3 JSON names. Nothing here turns a message into a schema yet, and that's what `http/httpopenapi`, the next change, needs.

## Goals / Non-Goals

**Goals:**
- Port both packages with their behaviour intact, except for the fixes in Decisions 5 and 10, and add comment descriptions (Decision 9).
- Spec what the ported code verifiably does, including the protovalidate rules it leaves out, so closing a gap later is a visible spec change.

**Non-Goals:**
- Closing protoschema's protovalidate gaps (oneof, the remaining numeric kinds, `in`/`const`, formats, map rules). Each is additive once a consumer needs it.
- Struct schemas from go-playground `validate` tags. They belong to `http/httpopenapi`, which reflects structs through kin-openapi's `openapi3gen`.
- LLM-specific schema policy (strict-mode keyword stripping, provider differences). That's a later module built on protoschema.

## Decisions

### 1. Two nested modules under a new `proto/` group

`proto/protoenum` and `proto/protoschema` follow the `<group>/<group><name>` rule, as `tls/tlsconfig` and `url/urlmask` do. They stay separate modules because protoenum's whole dependency tree is protobuf. A consumer that only needs enum names, such as a filter parser, shouldn't build protovalidate's types and invopop.

Alternative: one `proto/protoschema` module holding both packages. Rejected: an enum-only consumer would take protoschema's dependencies.

### 2. protoschema doesn't require protoenum

Upstream's `enum()` calls `protoenum.Names` and then looks each name up again with `ByName` to check whether it's the zero value. Iterating the descriptor's values directly gives both the name and the number in one pass, so the import bought nothing but a release-order constraint. Without it, both modules ship in one pull request. protoenum keeps `Names` for callers that have a descriptor but no Go type.

Alternative: keep the import, so one module owns how an enum becomes names. Rejected: a full proto value name is `EnumValueDescriptor.Name()`, so there's no policy for a second module to own. The cost would be a second pull request that waits for a published release.

### 3. invopop/jsonschema as the output type

`Builder.Message` returns `*jsonschema.Schema` from invopop. It models JSON Schema draft 2020-12, which OpenAPI 3.1 adopts, so the schema stays valid 3.1, `description` beside a `$ref` included. Converting it into kin-openapi isn't lossless: kin's `SchemaRef` marshals only `$ref` and extensions, so a sibling `description` would be dropped. `http/httpopenapi` owns that conversion and has to wrap a described `$ref` in `allOf` (or emit 3.1 itself). protoschema emits the 2020-12 form, which an LLM consumer never meets anyway, because the LLM path inlines messages without a prefix. It's tied neither to OpenAPI nor to an LLM SDK, and it's the type a later LLM schema module reflects Go types into. `github.com/pb33f/ordered-map/v2` is a direct requirement only because invopop's `Properties` field is that ordered map, which the builder constructs to keep field order.

Alternatives: kin-openapi's `openapi3.Schema` would tie an LLM consumer to OpenAPI's dialect. A hand-written schema type would duplicate a maintained one.

### 4. Exclusive integer bounds become inclusive neighbours

`gt: 0` becomes `minimum: 1`. For integers that's exact, and it keeps the output to `minimum` and `maximum`, whose meaning is the same in every JSON Schema draft. `exclusiveMinimum` changed from a boolean (OpenAPI 3.0) to a number (3.1 and draft 2020-12). This is the upstream behaviour, kept as it is.

### 5. Well-known types match protojson's output

Upstream wrote `FieldMask` and `Value` as open objects and gave `UInt32Value` format `int32`. protojson writes a `FieldMask` as a comma-separated string and a `Value` as any JSON value, and a `uint32` doesn't fit `int32`. The port uses a string, an unconstrained schema and format `int64`, so each well-known type takes the same shape protojson gives it on the wire. These, together with Decision 10, are the only changes to upstream's existing behaviour; Decision 9 adds an option upstream doesn't have.

### 6. The schema describes what protojson writes

The schema describes the message as protojson encodes it: 64-bit integers as strings, enums by name, the zero enum name included by default (Decision 10). protojson also accepts numbers for both when decoding, so the schema is stricter than the decoder. It's documented, not widened: a published contract that names one form steers clients to the form the server writes back.

### 7. Utility packages, no fx

Both are stateless, or state per call in protoschema's builder, so neither exports a Module, Config or runner. That's the constitution's "plain function" shape for protoenum and a per-document value for protoschema.

### 8. Test messages come from committed testdata protos

protoschema follows its sibling `httpvalidation/protobuf`: committed `testdata/*.proto` with a `buf.yaml` pinning the protovalidate dependency, and a `//go:generate` in `helpers_test.go` that runs `buf generate` with the local `protoc-gen-go` and moves the output into a `_test.go` file. The same directive runs `buf build -o testdata/descriptors.binpb`, a descriptor set that keeps source info, for the comment tests. Real comments then produce real source locations; building `SourceCodeInfo` paths by hand in Go would be fiddly, and could pass while disagreeing with what buf writes. Upstream built descriptors in Go instead.

protoenum needs no protos: its tests use `descriptorpb.FeatureSet_FieldPresence`, a real generated enum.

### 9. Descriptions come from a descriptor set that keeps source info

protoc-gen-go deletes a file's source info before embedding its descriptor (`descProto.SourceCodeInfo = nil` in `cmd/protoc-gen-go/internal_gengo/reflect.go`), so a generated message carries no comments at runtime. `Options.Comments` takes a `*protoregistry.Files` built from a descriptor set that kept its source info (`buf build --as-file-descriptor-set` keeps it by default). The builder finds the descriptor with the same full name in it and reads its leading comment. It's a `*protoregistry.Files` rather than raw bytes or a path, so protoschema never reads files. Parsing the set is three lines of `proto.Unmarshal` and `protodesc.NewFiles`, shown in the README rather than wrapped in a helper.

Where the set lives is the consumer's layout. `go:embed` only sees its own package's directory tree, so the README recommends a `descriptors` package inside the generated Go module, beside the generated code, that embeds the set and returns the parsed files:
- **Protos in the same repo:** `make proto` writes the set into that package next to `buf generate`'s output, and the freshness check covers it.
- **Protos in a separate repo that publishes a generated Go module:** the package ships in that module, at the same version as the messages.
- **Generated code nobody can add files to (BSR generated SDKs), or each consumer generating from a remote ref:** the consumer runs `buf build` against the same input and ref into a package of its own, from the one make variable its `buf generate` reads.

A missing, stale or source-less set only loses descriptions, since lookup is by full name and an unknown name has no comment.

Alternatives:
- A custom field option (`[(…).description = "…"]`) survives code generation, but needs a published `.proto` and generated Go in this repo, writes each description twice beside its comment, and puts prose in string literals.
- Buf's `protoc-gen-jsonschema` (bufbuild/protoschema-plugins) writes comments into static schema files, but it's alpha, has no Go API outside `internal/`, and its files would need post-processing for `$ref` layout and LLM strict modes.
- A plugin of our own that turns comments into Go code avoids the artefact, but can't run on BSR's remote generation, and buf already produces the set.

Enum value comments are ignored. An enum property is a list of names, with nowhere to describe each value short of `oneOf` with `const` and `description` per value, which strict LLM modes and OpenAPI renderers handle unevenly. That's additive later.

### 10. Behaviour and API fixed while porting

Seven upstream behaviours contradicted protovalidate, the wire, or the packages' own guarantees, so the port changes them:
- **Rules ignored always (`IGNORE_ALWAYS`) add nothing.** protovalidate enforces none of them, but upstream still applied their constraints and still listed a `required` field as required. Rules ignored at the zero value are still carried, which makes the schema reject a zero value the server accepts; the spec states this. Expressing "zero, or else these constraints" would need an `anyOf` that LLM strict modes handle unevenly.
- **An outside-the-range bound (`gt: 10, lt: 5`) carries nothing.** protovalidate reads it as "outside 5–10", but upstream wrote `minimum: 11, maximum: 4`, which nothing satisfies.
- **Enum schemas list the zero value by default.** protojson writes the zero name for an `optional` enum, a repeated element, a map value and a oneof member, and the server accepts it unless `defined_only` or `not_in` says otherwise. Upstream left it out by default, so its default schema rejected what the wire carries. `OmitEnumZero` replaces upstream's `EnumZero`; the LLM schema module sets it, since a model must never be offered the unset value.
- **protoenum's options are generic over the enum.** Upstream's `Option` wasn't, so `Project[pb.Status](Permitting(isPublicKind))` with a `func(pb.Kind) bool` compiled and converted one enum's numbers into the other's, defeating the exhaustive switch `Permitting` exists for. `Option[E]` makes the mismatch a compile error, and `IncludingZero[E]()` takes the type parameter like the rest. 0.1.0 is the cheap moment for it.
- **`Vocabulary.Values` returns a copy.** Upstream returned its internal slice with a "don't modify" comment, and a caller that modified it changed a projection other callers share. Projections are built once and listed rarely, so the copy costs nothing worth measuring.
- **Only the types protojson encodes specially are well-known.** Upstream matched the `google.protobuf.` prefix, so any message there it didn't list (`SourceContext`, `Type`, `DescriptorProto`) became an open object. protojson special-cases exactly `Any`, `Timestamp`, `Duration`, the nine wrappers, `Struct`, `ListValue`, `Value` and `FieldMask`, and encodes every other message by its fields; `Empty` has no special mapping, so it's built as an ordinary message with no fields. The port matches that set by full name, keeps `Struct` and `Any` open objects, and builds every other `google.protobuf` message as an ordinary one (fields, `Closed`, comments, `$ref`), as a field or as the root.
- **`google.protobuf.NullValue` is null.** protojson writes it as JSON `null`, but upstream listed it as the enum `["NULL_VALUE"]`. The port gives it `{"type": "null"}`, as a singular field or a oneof member such as a "clear" option, and `OmitEnumZero` doesn't touch it.

## Risks / Trade-offs

- [Bounds on a 64-bit field sit on a string schema, which JSON Schema validators don't apply] → The spec and README say they're documentation only. Typing those fields as string-or-integer would change what clients are told to send (Decision 6).
- [protovalidate patterns are RE2, JSON Schema patterns are ECMA-262] → Patterns are copied as written. The common subset is the same; an RE2-only construct (`\z`, `(?P<name>…)`) can validate differently in a JSON Schema validator. The README says so; translating patterns would mean a regex dialect converter no library provides.
- [Silent gaps: an unsupported rule leaves the schema looser than the server] → The server still enforces every rule through `httpvalidation/protobuf`. The schema undersells the contract rather than misstating it, and the spec lists each gap. The one exception is rules ignored at the zero value, where the schema rejects a zero value the server accepts (Decision 10).
- [A builder shared across goroutines races on its definitions] → It's documented as one builder per document, and `http/httpopenapi` builds one per document.
- [Every closed object points at invopop's package-level `jsonschema.FalseSchema`] → Harmless until a consumer edits schemas in place, as an LLM strict-mode pass might. The godoc says emitted schemas share that value, so a consumer that edits them must copy first.
- [Requiredness comes from a narrow set of rules] → A field protovalidate rejects when empty through some other rule (`int32.gt: 0`, `string.len`) isn't listed as required. The spec states the exact set, and the server still rejects the empty field.
- [The earlier implementation keeps evolving] → There's no obligation to track it. The pinned revision is kept locally, and a later sync is a normal change.

## Migration Plan

New modules, so nothing to migrate.
One pull request adds both modules, each with VERSION 0.1.0, a README, a go.work entry and a root README row. Neither requires the other, so merging publishes `proto/protoenum/v0.1.0` and `proto/protoschema/v0.1.0` together.

Rollback before a consumer exists is deleting the module in a later pull request. A tag, once published, stays.

## Review fixes

- Removed an unreachable scenario: gt/gte and lt/lte are protovalidate oneofs. The protoschema spec no longer has "Inclusive bound wins" or the clause about an inclusive bound winning when both are set.
- Review round 1:
  - `Builder.Message` on a well-known type (a body of `google.protobuf.Empty` or `Struct`) returned the type's raw descriptor fields. It now returns the protojson shape a field of that type gets, with or without a `RefPrefix`, adding no definition and never closed. The README states the behaviour, and the spec gained the scenario "Well-known type built as the root".
  - `Vocabulary.Values` returned nil when nothing was admitted, so it marshalled to `null`. It now uses `slices.Clone`, giving a non-nil empty slice that marshals to `[]`.
  - The protoschema README's With fx example had no return statement. It now assembles and returns the document, and was compiled against stub types.
- Review round 2: the protoschema README states that float and double fields (and `FloatValue`, `DoubleValue`) are typed as number, while protojson writes NaN and the infinities as the strings `"NaN"`, `"Infinity"` and `"-Infinity"`, which the schema doesn't admit. Docs only; the code is unchanged.
- Review round 3:
  - `wellKnown` matched the `google.protobuf.` prefix, turning unlisted messages such as `SourceContext` into open objects. It now matches protojson's exact set, and every other `google.protobuf` message is an ordinary message. The spec states the set, and a new requirement, split out to keep the well-known one under openspec's length limit, says other `google.protobuf` messages are ordinary, with the `SourceContext` scenario (Decision 10).
  - A `google.protobuf.NullValue` field was the enum `["NULL_VALUE"]`; it's now `{"type": "null"}`, whatever `OmitEnumZero` says. The spec adds the bullet and a scenario (Decision 10).
- Review round 4: `google.protobuf.Empty` has no special protojson mapping, so it's no longer an open object: it's built as an ordinary message with no fields, closed under `Closed` and a `$ref` with a definition under a `RefPrefix`, as a field or the root. The spec's well-known list now says `Struct` and `Any` are open objects, its root scenario uses `Struct` as the example, and Decision 10 lists protojson's set exactly.
- Review round 5:
  - The root `.gitattributes` marks `*.binpb` binary, rather than relying on git's NUL heuristic, and marks both generated `messages_test.go` files `linguist-generated`.
  - The README's `descriptors` package example was compiled and run outside the repo against a copy of `testdata/descriptors.binpb`; it worked as written, so the README is unchanged.
  - The spec, proposal and README state that proto2 `required` and editions `LEGACY_REQUIRED` field presence don't make a field required, although protojson rejects input that omits one.

## Docs rollup at archive

Decisions 4, 6 and 9 (inclusive integer bounds, schemas describing protojson's output, and the descriptor-set layout for comments), plus why protoenum withholds the zero value by default while protoschema lists it (a vocabulary offers values a client should choose; a schema describes what the wire may carry), are cross-module rationale `http/httpopenapi` will lean on too. At archive they moved into a new `docs/proto.md`, with the well-known type list and the protojson-shape reasoning, linked from both READMEs.
