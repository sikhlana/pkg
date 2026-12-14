# Tasks

One tier (design Migration Plan). `llm/llmschema` and `llm/llmprompt` are new and start at 0.1.0.

## 1. Scaffolding

- [x] 1.1 Create `llm/llmschema/` with a `go.mod` for `go.saifmahmud.name/pkg/llm/llmschema` and a `VERSION` of 0.1.0. The go directive comes from `.go-version`. It requires `github.com/invopop/jsonschema` at the version protoschema uses, `github.com/santhosh-tekuri/jsonschema/v6` at its latest release, the published `proto/protoschema`, `google.golang.org/protobuf` and testify. Add a `Makefile` that includes `make/module.mk`. Done when `go build ./...` passes.
- [x] 1.2 Create `llm/llmprompt/` with a `go.mod` for `go.saifmahmud.name/pkg/llm/llmprompt` requiring `github.com/Masterminds/sprig/v3` at its latest release and testify, a `VERSION` of 0.1.0, and a `Makefile` including `make/module.mk`. Run `make gowork`. Done when `go build ./...` passes in both modules and `go.work` lists them.

## 2. llmschema: generation and runtime constraints

- [x] 2.1 Write tests first for "Schemas from Go types are strict when built", "Open objects are refused", "Recursive types are refused", "Declared constraints are kept" and "Every call returns an independent schema". Then implement:
  - `Reflect[T]()` with no cache;
  - the type-cycle check;
  - the strict pass over `*jsonschema.Schema`;
  - `ErrOpenObject` and `ErrRecursiveType` in `errors.go`.

  Files are `llmschema.go`, `strict.go` and `errors.go` (design decisions 2 and 4). Done when the tests run and pass, including an `omitempty` field coming back required and nullable, a `*string` without `omitempty` staying required and non-null, a map field, a `map[int]T` field, an `any` field and an array with no item schema each failing with its pointer, a self-referencing struct failing, and a struct using `time.Time` or another type twice side by side passing.
- [x] 2.2 Write tests first for "Runtime constraints". Then implement `SetEnum`, `Describe`, `SetProperty`, `Object` and `ErrUnknownPath` in `constrain.go`, with the signatures in design decision 1. `Object` keeps each strict fragment as raw JSON in `Extras`, which the strict pass and the path walk treat as opaque (design decisions 2 and 5). Done when the tests run and pass, including an enum on a nullable property keeping null allowed, an unknown path leaving the schema unchanged, a property added through `Object` keeping a keyword invopop doesn't model, and a nested object's property order inside an `Object` fragment surviving `Wire`.
- [x] 2.3 Write tests first for "Published fragments are made strict". Then implement `StrictFragment` over `jsontext.Value`, keeping the fragment's property order, with the same strict rule as 2.1, from one shared table of cases run over both representations (design decision 2). Done when the shared table passes against both, the original fragment is unchanged afterwards (compared with deterministic marshalling), and `"b": null` validates against the strict copy once 3.2 lands.
- [x] 2.4 Set up the proto test fixtures the way `proto/protoschema` does: a `testdata/` buf module, generated test messages and `descriptors.binpb`, behind a `//go:generate` line. The test messages carry:
  - an enum;
  - an `optional string`;
  - an `optional string` with protovalidate `required`;
  - a oneof of two fields;
  - a string with a protovalidate `max_len`;
  - an `int64`;
  - a commented field;
  - a map field;
  - a self-referencing message.

  Done when `make -C llm/llmschema generate` reproduces them and `make check-generated` passes.
- [x] 2.5 Write tests first for "Schemas from proto messages follow the same rules" in package `protobuf`. Then implement `FromProto(desc, files)` in `llm/llmschema/protobuf/` over protoschema (`Closed`, `OmitEnumZero`, `Comments`), with presence-based nullability matched by `JSONName`, skipping fields protoschema lists as required, and the oneof description (design decision 3). Done when the tests run and pass, and `go list -deps go.saifmahmud.name/pkg/llm/llmschema` lists no `google.golang.org/protobuf` package.

## 3. llmschema: wire forms and validation

- [x] 3.1 Write tests first for "Wire forms per provider", "Removed constraints stay visible to the model" and "Wire conversion failures are explicit". Then implement in `wire.go` (design decision 6):
  - the dated, unexported policy table of removed keywords and allowed formats;
  - the `OpenAI` and `Anthropic` constants;
  - `ErrUnknownProvider`, `ErrRootNotObject`, `ErrUnsupportedKeyword`, `ErrOneOfWithAnyOf` and `ErrAnyOfWithSiblings` in `errors.go`;
  - `Wire(provider, schema)` as an ordered `jsontext` walk that appends each removed limit to the description in words.

  Done when the tests run and pass, including:
  - `FromProto`'s `int64` field losing its format on both providers while `date-time` stays;
  - declared property order surviving from a type and from a fragment, identical across calls;
  - a nullable property's limit appended on its non-null branch;
  - a fragment's `allOf` failing for openai, and `not` and `if` failing for both;
  - `anyOf` beside `type` failing for anthropic;
  - the input unchanged afterwards (compared with deterministic marshalling).
- [x] 3.2 Write tests first for "Answers are validated against the full schema" and "A schema that won't compile is an error, not a bad answer". Then implement `Validate`, `ValidationError`, its violations and `ErrInvalidSchema` in `validate.go` and `errors.go`, over santhosh-tekuri/jsonschema/v6 with `AssertFormat()` (design decision 7). The tests cover:
  - a too-long optional string giving exactly one violation that doesn't mention null;
  - a malformed `date-time` failing;
  - a missing required property and an unknown member reported together;
  - non-JSON as one violation at `""`;
  - a matching answer passing;
  - a `type: banana` schema failing with `ErrInvalidSchema`.

  Done when the tests run and pass.
- [x] 3.3 Write `llm/llmschema/README.md`:
  - `## Configuration` saying "None";
  - `## Exported Members` covering both packages;
  - `## Usage` with `### Standalone` and `### With fx`. The latter shows building the schema once in a constructor the fx graph provides.

  The standalone example runs a struct with a `maxLength` tag through `Reflect`, then `SetEnum` from a runtime list, then `Wire` for the configured provider, then `Validate` on the answer, then one retry with the violation text, then decoding with `encoding/json/v2`. It also shows `FromProto` with decoding through `protojson`. Done when every exported symbol has a row and both examples compile as written, checked by copying them into a test file under `.scratch/`.

## 4. llmprompt

- [x] 4.1 Write tests first for "Prompt files form one set", "Rendering is hermetic" and "Missing data fails", over an `fstest.MapFS`. Then implement `Parse`, `(*Set).Render`, the allowlisted function map, and `ErrNoPrompts` and `ErrUnknownPrompt` in `llmprompt.go` and `errors.go` (design decision 8). Done when the tests run and pass, including:
  - a table asserting `env`, `now`, `ago`, `randInt`, `shuffle`, `uuidv4` and `genPrivateKey` each fail to parse;
  - a subdirectory's `.md` being ignored;
  - an FS holding only `prompts/` failing with `ErrNoPrompts`.
- [x] 4.2 Write `llm/llmprompt/README.md`:
  - `## Configuration` saying "None";
  - `## Exported Members`, listing the allowlisted functions;
  - `## Usage` with `### Standalone` and `### With fx`.

  Usage shows a package that embeds `prompts/*.md` with `//go:embed`, takes `fs.Sub(prompts, "prompts")`, parses once in its constructor, and renders with a struct. Done when every exported symbol has a row and the example compiles as written, checked by copying it into a test file under `.scratch/`.

## 5. Docs

- [x] 5.1 Write `docs/llm.md` from design decisions 1, 2, 4, 6 and 7:
  - one full schema with the wire form cut from it;
  - strict when built, open objects and recursion refused, nullability by `omitempty`;
  - why there's no cache;
  - the provider table with each entry's checked date, and removed limits moved into descriptions;
  - validation and the single retry.

  Link it from the root README's docs list, and add root README Modules rows for both modules. Done when the links resolve.
- [x] 5.2 Correct `docs/http.md:197`: on Go 1.27, `encoding/json/v2` is enabled by default and needs no `GOEXPERIMENT`. Done when the line no longer claims otherwise.

## 6. Verification

- [x] 6.1 Verification on `llm/llmschema`: `make fix`, `make lint`, `make test` (race), `make vulncheck`, then `make check-generated` at the repo root for the proto fixtures. Done when all five pass.
- [x] 6.2 Verification on `llm/llmprompt`: `make fix`, `make lint`, `make test` (race), `make vulncheck`. Done when all four pass.
- [x] 6.3 `make sweep` across every module. If it fails, fix it and repeat 6.1–6.3 until it passes.

## 7. Review fixes (round 1)

- [x] 7.1 Refuse an allOf whose branches carry properties in the strict pass, over both representations, with ErrUnsupportedKeyword naming the allOf. Note it in design decision 2 and docs/llm.md.
- [x] 7.2 Refuse a fragment holding $ref, $dynamicRef, $defs or definitions in `Object`, with ErrUnsupportedKeyword naming the pointer.
- [x] 7.3 Give `Validate`'s compiler a loader that loads nothing, so an external $ref is ErrInvalidSchema, and correct the schemaURL comment.
- [x] 7.4 Follow `JSONSchemaAlias` types in the recursion check, stopping only at `JSONSchema` providers.
- [x] 7.5 Leave a whitespace-wrapped boolean fragment unchanged by `StrictFragment`.
- [x] 7.6 Copy each schema a type's `JSONSchema` method returns before invopop, the strict pass or a runtime constraint changes it; concurrent `Reflect` calls pass under -race.
- [x] 7.7 Keep proto2 required fields non-null in `FromProto`, with a proto2 fixture; `make check-generated` passes.
- [x] 7.8 Drop the null branch's leaf under oneOf as well as anyOf in `Validate`.
- [x] 7.9 Drop a final CRLF from prompt files.
- [x] 7.10 Require golang.org/x/crypto at its latest release in llmprompt so vulncheck's required-module list is clean.
- [x] 7.11 Record the deviations and review fixes in design.md, update both READMEs, and rerun 6.1–6.3.

## 8. Review fixes (round 2)

- [x] 8.1 Refuse every allOf, and $ref beside properties, in the strict pass for fragments and Go types, with ErrUnsupportedKeyword naming the keyword; update decision 2, the review record, docs/llm.md and the README.
- [x] 8.2 Always write a fragment's required from its property names, dropping it when there are none.
- [x] 8.3 Copy Examples and the slices in Extras when copying a provided schema; concurrent Reflects pass under -race.
- [x] 8.4 Sort violations by pointer then message and split multi-property messages, so 50 validations give one text; say so in the godoc and README.
- [x] 8.5 Make SetProperty work on a copy, leaving the value unchanged on failure.
- [x] 8.6 Refuse a false fragment in Object with ErrUnsupportedKeyword naming its property.
- [x] 8.7 Give a one-member oneof no exclusivity description, with fixtures for one and three members; make check-generated passes.
- [x] 8.8 Record the round 2 fixes in design.md and rerun 6.1–6.3.

## 9. Review fixes (round 3)

- [x] 9.1 Refuse $ref, $dynamicRef and nested $defs in the strict pass over Go-type schemas with ErrUnsupportedKeyword.
- [x] 9.2 Fail SetEnum with a new ErrNotString when the constrained values aren't strings; document it in the godoc and README.
- [x] 9.3 Wrap llmprompt render errors with the prompt's name, so a partial's missing key names the prompt.
- [x] 9.4 Say "omitempty or omitzero" in the godoc, README, docs/llm.md, design decision 2 and the spec, with a test.
- [x] 9.5 Refuse contains and propertyNames in the strict pass; update decision 2 and docs/llm.md.
- [x] 9.6 Accept []byte (and json.RawMessage) as JSON text in Wire and Validate; document it.
- [x] 9.7 Record the round 3 fixes in design.md and rerun 6.1–6.3.

## 10. Review fixes (round 4)

- [x] 10.1 Rename oneOf to anyOf in the openai wire form too, with ErrOneOfWithAnyOf on both providers; update the spec delta, decision 6, docs/llm.md and the README.
- [x] 10.2 Follow JSONSchemaProperty aliases and inline-tagged fields, exported or not, in the recursion check.
- [x] 10.3 Resolve the path and refuse Object-built properties in SetEnum before the empty-list return.
- [x] 10.4 Fail llmprompt's Parse with a new ErrDuplicatePrompt, naming both files, when a define is named like another prompt file; document it.
- [x] 10.5 Drop the repeated "reading schema:" prefix from readObject and readArray.
- [x] 10.6 Record the round 3 scoping and the round 4 fixes in design.md and rerun 6.1–6.3.

## 11. Review fixes (round 5)

- [x] 11.1 Refuse anyOf and oneOf beside properties in the strict pass for fragments and Go types.
- [x] 11.2 Fail llmprompt's Parse with ErrDuplicatePrompt when a template name is defined in two files.
- [x] 11.3 Recognise Object nodes only when every modelled field is zero, so raw vendor extras don't skip the strict pass.
- [x] 11.4 Skip the open-object check for a fragment node holding $ref or $dynamicRef.
- [x] 11.5 Rename oneOf to anyOf in the strict pass, refusing oneOf beside anyOf; update decisions 2 and 6, docs/llm.md and the README.
- [x] 11.6 Refuse references and definitions anywhere in an Object fragment with a token walk.
- [x] 11.7 Add no sentence for a removed minLength, minItems or minProperties of 0.
- [x] 11.8 Record the round 5 fixes in design.md and rerun 6.1–6.3.

## 12. Review fixes (round 6)

- [x] 12.1 Replace the keyword denylists with Saif's allowlist in the strict pass and Wire, add minProperties and maxProperties to both removed lists, check and date the policy against both providers' docs, and decide x- extensions; update decisions 2 and 6, the spec delta, docs/llm.md and the README.
- [x] 12.2 Drop required from an object node without properties.
- [x] 12.3 Skip directories named like prompts in llmprompt's Parse.
- [x] 12.4 Document that a jsonschema:"required" tag keeps a field non-null, with a test.
- [x] 12.5 Keep the reason for the v1 JSON codec in docs/http.md.
- [x] 12.6 Link other packages' symbols in the new godocs.
- [x] 12.7 Record the allowlist decision and the round 6 fixes in design.md and rerun 6.1–6.3.

## 13. Review fixes (round 7)

- [x] 13.1 Reflect MarshalText types as strings and refuse MarshalJSON types with a new ErrCustomMarshaler, through the Mapper and the recursion walk; document it.
- [x] 13.2 Refuse array-valued items and boolean exclusive bounds in the strict pass and Wire.
- [x] 13.3 Remove default for openai into the description; update the policy table, decision 6, docs/llm.md and the README.
- [x] 13.4 Refuse boolean schemas in SetProperty and boolean nodes in SetEnum and Describe.
- [x] 13.5 Report a repeated member name in an answer as a violation.
- [x] 13.6 Quote removed patterns with strconv.Quote.
- [x] 13.7 Record the round 6 calls and the round 7 fixes in design.md and rerun 6.1–6.3.

## Workflow follow-up

- Archive the change on its branch, recording deviations and review fixes in design.md and checking `docs/llm.md` against the flagged rationale.
