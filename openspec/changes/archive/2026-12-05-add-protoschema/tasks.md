# Tasks

Both modules are new, so each starts at 0.1.0 with no bump task. Neither has a mocked interface. protoschema's test messages are generated with buf (design Decision 8), which is its only go generate step. Code is ported from the earlier internal implementation, at the revision recorded in `.scratch/2026-12-05-protoschema-port/inputs/` (local only, never committed). Godoc and comments are rewritten to this repo's standards rather than copied. Both modules ship in one pull request, since neither requires the other.

## 1. Branch

- [x] 1.1 Branch `add-protoschema` off `origin/main` after `git fetch` (`~/.ai/tools/branch_from_origin.py add-protoschema`), carrying this change's artifacts over. Done when `git log origin/main..` shows only the artifacts commit.

## 2. protoenum module

- [x] 2.1 Create `proto/protoenum/` with:
  - a `go.mod` for `go.saifmahmud.name/pkg/proto/protoenum`, with the go directive from `.go-version`, requiring `google.golang.org/protobuf` at the version `httpnegotiation` uses, and testify for tests;
  - a `VERSION` containing `0.1.0`;
  - `use ./proto/protoenum` in the root `go.work`.
  - Done when `go build ./...` passes in the module.
- [x] 2.2 Port `protoenum.go` (`Enum`, `Vocabulary`, `Project`, `Names`, `Values`, `Lookup`) and `option.go` (`Option[E]`, `IncludingZero[E]`, `Permitting[E]`), with `Values` returning a copy and the options generic over the enum (design Decision 10). Done when it builds, and `go doc` lists exactly those exports, each with godoc.
- [x] 2.3 Port `protoenum_test.go`, adding cases for the scenarios in specs/protoenum/spec.md the upstream tests miss: last option wins, a caller modifying the listed names, and concurrent reads under `-race`. The compile-time scenario is shown by an example in the README, not a test. Done when `go test -race -run . -v ./...` shows each scenario's test running and passing.
- [x] 2.4 Write `proto/protoenum/README.md` in the constitution's order: the overview; Configuration (none, say so); Exported Members; Usage, Standalone (projecting an enum for an OpenAPI enum and for a filter, with `Permitting` as an exhaustive switch); Usage, With fx (none, called directly). No backticks in table cells.
- [x] 2.5 Add the `proto/protoenum` row to the root `README.md` Modules table, in alphabetical order.
- [x] 2.6 Verify `proto/protoenum`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`. Done when all four pass.

## 3. protoschema module

- [x] 3.1 Create `proto/protoschema/` with:
  - a `go.mod` for `go.saifmahmud.name/pkg/proto/protoschema`, with the go directive from `.go-version`, requiring `google.golang.org/protobuf` and protovalidate's generated Go types at the versions `httpvalidation` uses, `github.com/invopop/jsonschema` and `github.com/pb33f/ordered-map/v2`, plus testify for tests. It doesn't require protoenum (design Decision 2);
  - a `VERSION` containing `0.1.0`;
  - `use ./proto/protoschema` in the root `go.work`.
  - Done when `go build ./...` passes and `go.mod` has no replace directive.
- [x] 3.2 Add `testdata/` mirroring `http/httpvalidation/protobuf/testdata` (`buf.yaml` pinning protovalidate, `buf.gen.yaml` with local `protoc-gen-go`), with test messages that cover every scenario in specs/protoschema/spec.md, leading, trailing and detached comments included. Add the `//go:generate` directive to `helpers_test.go`: it runs `buf generate`, moves the output into `messages_test.go`, and runs `buf build -o testdata/descriptors.binpb`. Run `go generate ./...`. Done when `messages_test.go` and `descriptors.binpb` are committed, and a second `go generate ./...` leaves `git status` clean.
- [x] 3.3 Port `protoschema.go`: `Options`, `Builder`, `New`, `Builder.Message`, `Builder.Definitions` and the field, enum, well-known, required and constraint walks. Apply design Decision 5's well-known fixes and Decision 10's fixes (`OmitEnumZero` in place of `EnumZero`, `IGNORE_ALWAYS`, the outside-the-range form), and list enum names straight from the descriptor. Done when it builds and `go doc` lists exactly those exports, each with godoc. The godoc says a builder isn't safe for concurrent use, and that closed objects share invopop's `FalseSchema`, so a consumer editing schemas in place must copy first.
- [x] 3.4 Add `Options.Comments` (design Decision 9). Look each field and message up by full name in the given files, and set `description` from its leading comment, dropping each line's single leading space and trimming surrounding whitespace. A field's comment goes on its property (the array or map schema for repeated and map fields, beside a `$ref` for a message field); a message's comment goes only on definitions and the built object, never on an inlined nested object. Done when the comment tests in 3.5 pass.
- [x] 3.5 Port `protoschema_test.go` onto the generated messages, covering every scenario in specs/protoschema/spec.md. That includes:
  - each well-known type, including the three fixes;
  - maps, oneofs and an empty message;
  - the required cases, `IGNORE_ALWAYS` among them;
  - the bound cases, the outside-the-range form among them;
  - the closed inline cycle;
  - every comment scenario, from `descriptors.binpb`, plus a set without source info;
  - two builders used concurrently under `-race`.

  Done when `go test -race -run . -v ./...` shows each running and passing.
- [x] 3.6 Write `proto/protoschema/README.md` in the constitution's order: the overview; Configuration (none, say so); Exported Members; Usage, Standalone (inline output for a tool input, `$ref` output with `Definitions` for a document); Usage, With fx (none, one builder per document). It also says:
  - 64-bit bounds are documentation only;
  - patterns are copied as RE2;
  - the schema describes what protojson writes;
  - the complete list of protovalidate rules that aren't carried;
  - recursive messages want a `RefPrefix`, since an inline cycle ends in an open object.

  A Descriptions section shows the `buf build --as-file-descriptor-set` step, an example `descriptors` package that embeds the set and returns `*protoregistry.Files`, and where that package lives when the protos sit in a separate repo (Decision 9). No backticks in table cells.
- [x] 3.7 Add the `proto/protoschema` row to the root `README.md` Modules table, in alphabetical order.
- [x] 3.8 Verify `proto/protoschema`: `modernize -fix ./...`, `golangci-lint run --fix ./...` (and again without `--fix` if it changed files), the full `go test ./...`, then `govulncheck ./...`. Done when all four pass.

## 4. Repo-wide check

- [x] 4.1 Run `go test -short ./...` across every module in `go.work`. If it fails, fix it and repeat 2.6, 3.8 and 4.1.

## 5. Review fixes, round 1

- [x] 5.1 `Builder.Message` returns a well-known type's protojson shape at the root, with or without a `RefPrefix`, adding no definition and not closed. Done when a test building `Timestamp`, `Struct` and `Empty` as roots, inline and by reference with `Closed`, passes.
- [x] 5.2 `Vocabulary.Values` returns a non-nil empty slice when nothing is admitted. Done when a test marshalling it to `[]` passes.
- [x] 5.3 The protoschema README's With fx example returns the document it assembles.
- [x] 5.4 Re-run 2.6, 3.8 and 4.1.

## 6. Review fixes, round 2

- [x] 6.1 The protoschema README's "What the schema describes" says float and double fields, and FloatValue and DoubleValue, are typed as number while protojson writes NaN and the infinities as strings the schema doesn't admit. Done when `openspec validate add-protoschema --strict` passes.

## 7. Review fixes, round 3

- [x] 7.1 `wellKnown` matches protojson's exact set by full name; every other `google.protobuf` message is built as an ordinary message, as a field or the root. Done when a test with a `google.protobuf.SourceContext` field and root, inline and by reference, passes.
- [x] 7.2 A `google.protobuf.NullValue` field, singular or a oneof member, is `{"type": "null"}` with or without `OmitEnumZero`. Done when its test passes.
- [x] 7.3 Add both test fields to `testdata/acme/v1/messages.proto` and re-run `go generate ./...`; a second run changes nothing.
- [x] 7.4 Update the spec, design.md Decision 10, the review-fix record and the README's "What the schema describes".
- [x] 7.5 Re-run 3.8 and 4.1, and `openspec validate add-protoschema --strict`.

## 8. Review fixes, round 4

- [x] 8.1 `google.protobuf.Empty` is built as an ordinary message, as a field or the root: closed under `Closed`, a `$ref` with a definition under a `RefPrefix`. Update the spec's well-known list and root scenario, design.md Decision 10 and the review-fix record, and the README. Done when its test passes, 3.8 and 4.1 pass again, and `openspec validate add-protoschema --strict` passes.

## 9. Review fixes, round 5

- [x] 9.1 Mark `*.binpb` binary and both generated `messages_test.go` files `linguist-generated` in the root `.gitattributes`. Done when `git check-attr` reports them.
- [x] 9.2 Compile and run the README's `descriptors` package example outside the repo against a copy of `testdata/descriptors.binpb`, fixing the README if it fails.
- [x] 9.3 State in the spec, proposal and README that proto2 `required` and editions `LEGACY_REQUIRED` presence don't make a field required. Done when `openspec validate add-protoschema --strict` passes.

## Workflow follow-up

- At archive, move design Decisions 4, 6 and 9, and the note on the opposite zero-value defaults, into a new `docs/proto.md`, linked from both READMEs, as design.md's "Docs rollup at archive" says.
