# Tasks

One tier (design Migration Plan). `llm/llmschema` and `llm/llmprompt` are new and start at 0.1.0.

## 1. Scaffolding

- [ ] 1.1 Create `llm/llmschema/` with a `go.mod` for `go.saifmahmud.name/pkg/llm/llmschema` and a `VERSION` of 0.1.0. The go directive comes from `.go-version`. It requires `github.com/invopop/jsonschema` at the version protoschema uses, `github.com/santhosh-tekuri/jsonschema/v6` at its latest release, the published `proto/protoschema`, `google.golang.org/protobuf` and testify. Add a `Makefile` that includes `make/module.mk`. Done when `go build ./...` passes.
- [ ] 1.2 Create `llm/llmprompt/` with a `go.mod` for `go.saifmahmud.name/pkg/llm/llmprompt` requiring `github.com/Masterminds/sprig/v3` at its latest release and testify, a `VERSION` of 0.1.0, and a `Makefile` including `make/module.mk`. Run `make gowork`. Done when `go build ./...` passes in both modules and `go.work` lists them.

## 2. llmschema: generation and runtime constraints

- [ ] 2.1 Write tests first for "Schemas from Go types are strict when built", "Open objects are refused", "Recursive types are refused", "Declared constraints are kept" and "Every call returns an independent schema". Then implement:
  - `Reflect[T]()` with no cache;
  - the type-cycle check;
  - the strict pass over `*jsonschema.Schema`;
  - `ErrOpenObject` and `ErrRecursiveType` in `errors.go`.

  Files are `llmschema.go`, `strict.go` and `errors.go` (design decisions 2 and 4). Done when the tests run and pass, including an `omitempty` field coming back required and nullable, a `*string` without `omitempty` staying required and non-null, a map field, a `map[int]T` field, an `any` field and an array with no item schema each failing with its pointer, a self-referencing struct failing, and a struct using `time.Time` or another type twice side by side passing.
- [ ] 2.2 Write tests first for "Runtime constraints". Then implement `SetEnum`, `Describe`, `SetProperty`, `Object` and `ErrUnknownPath` in `constrain.go`, with the signatures in design decision 1. `Object` keeps each strict fragment as raw JSON in `Extras`, which the strict pass and the path walk treat as opaque (design decisions 2 and 5). Done when the tests run and pass, including an enum on a nullable property keeping null allowed, an unknown path leaving the schema unchanged, a property added through `Object` keeping a keyword invopop doesn't model, and a nested object's property order inside an `Object` fragment surviving `Wire`.
- [ ] 2.3 Write tests first for "Published fragments are made strict". Then implement `StrictFragment` over `jsontext.Value`, keeping the fragment's property order, with the same strict rule as 2.1, from one shared table of cases run over both representations (design decision 2). Done when the shared table passes against both, the original fragment is unchanged afterwards (compared with deterministic marshalling), and `"b": null` validates against the strict copy once 3.2 lands.
- [ ] 2.4 Set up the proto test fixtures the way `proto/protoschema` does: a `testdata/` buf module, generated test messages and `descriptors.binpb`, behind a `//go:generate` line. The test messages carry:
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
- [ ] 2.5 Write tests first for "Schemas from proto messages follow the same rules" in package `protobuf`. Then implement `FromProto(desc, files)` in `llm/llmschema/protobuf/` over protoschema (`Closed`, `OmitEnumZero`, `Comments`), with presence-based nullability matched by `JSONName`, skipping fields protoschema lists as required, and the oneof description (design decision 3). Done when the tests run and pass, and `go list -deps go.saifmahmud.name/pkg/llm/llmschema` lists no `google.golang.org/protobuf` package.

## 3. llmschema: wire forms and validation

- [ ] 3.1 Write tests first for "Wire forms per provider", "Removed constraints stay visible to the model" and "Wire conversion failures are explicit". Then implement in `wire.go` (design decision 6):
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
- [ ] 3.2 Write tests first for "Answers are validated against the full schema" and "A schema that won't compile is an error, not a bad answer". Then implement `Validate`, `ValidationError`, its violations and `ErrInvalidSchema` in `validate.go` and `errors.go`, over santhosh-tekuri/jsonschema/v6 with `AssertFormat()` (design decision 7). The tests cover:
  - a too-long optional string giving exactly one violation that doesn't mention null;
  - a malformed `date-time` failing;
  - a missing required property and an unknown member reported together;
  - non-JSON as one violation at `""`;
  - a matching answer passing;
  - a `type: banana` schema failing with `ErrInvalidSchema`.

  Done when the tests run and pass.
- [ ] 3.3 Write `llm/llmschema/README.md`:
  - `## Configuration` saying "None";
  - `## Exported Members` covering both packages;
  - `## Usage` with `### Standalone` and `### With fx`. The latter shows building the schema once in a constructor the fx graph provides.

  The standalone example runs a struct with a `maxLength` tag through `Reflect`, then `SetEnum` from a runtime list, then `Wire` for the configured provider, then `Validate` on the answer, then one retry with the violation text, then decoding with `encoding/json/v2`. It also shows `FromProto` with decoding through `protojson`. Done when every exported symbol has a row and both examples compile as written, checked by copying them into a test file under `.scratch/`.

## 4. llmprompt

- [ ] 4.1 Write tests first for "Prompt files form one set", "Rendering is hermetic" and "Missing data fails", over an `fstest.MapFS`. Then implement `Parse`, `(*Set).Render`, the allowlisted function map, and `ErrNoPrompts` and `ErrUnknownPrompt` in `llmprompt.go` and `errors.go` (design decision 8). Done when the tests run and pass, including:
  - a table asserting `env`, `now`, `ago`, `randInt`, `shuffle`, `uuidv4` and `genPrivateKey` each fail to parse;
  - a subdirectory's `.md` being ignored;
  - an FS holding only `prompts/` failing with `ErrNoPrompts`.
- [ ] 4.2 Write `llm/llmprompt/README.md`:
  - `## Configuration` saying "None";
  - `## Exported Members`, listing the allowlisted functions;
  - `## Usage` with `### Standalone` and `### With fx`.

  Usage shows a package that embeds `prompts/*.md` with `//go:embed`, takes `fs.Sub(prompts, "prompts")`, parses once in its constructor, and renders with a struct. Done when every exported symbol has a row and the example compiles as written, checked by copying it into a test file under `.scratch/`.

## 5. Docs

- [ ] 5.1 Write `docs/llm.md` from design decisions 1, 2, 4, 6 and 7:
  - one full schema with the wire form cut from it;
  - strict when built, open objects and recursion refused, nullability by `omitempty`;
  - why there's no cache;
  - the provider table with each entry's checked date, and removed limits moved into descriptions;
  - validation and the single retry.

  Link it from the root README's docs list, and add root README Modules rows for both modules. Done when the links resolve.
- [ ] 5.2 Correct `docs/http.md:197`: on Go 1.27, `encoding/json/v2` is enabled by default and needs no `GOEXPERIMENT`. Done when the line no longer claims otherwise.

## 6. Verification

- [ ] 6.1 Verification on `llm/llmschema`: `make fix`, `make lint`, `make test` (race), `make vulncheck`, then `make check-generated` at the repo root for the proto fixtures. Done when all five pass.
- [ ] 6.2 Verification on `llm/llmprompt`: `make fix`, `make lint`, `make test` (race), `make vulncheck`. Done when all four pass.
- [ ] 6.3 `make sweep` across every module. If it fails, fix it and repeat 6.1–6.3 until it passes.

## Workflow follow-up

- Archive the change on its branch, recording deviations and review fixes in design.md and checking `docs/llm.md` against the flagged rationale.
