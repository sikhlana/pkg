# Design

## Context

See proposal.md for why. Both modules are ported from mercator-v2's `shared/go/llmschema` and `shared/go/llmprompt` at origin/master `924863c2`, about 500 and 45 lines, and reshaped to this repo's rules.

Mercator's llmschema:
- memoizes schemas in a package-level map behind a mutex (`Build`), so callers must not modify the shared result;
- leaves strictness to invopop's reflector defaults plus a test-time check (`llmschematest.AssertStrict`), which forbids length and range keywords in reflected schemas;
- strips keywords only for Anthropic (`AnthropicWire`);
- never validates answers.

This repo already has `proto/protoschema`, which converts proto messages to `*jsonschema.Schema`:
- options `Closed`, `OmitEnumZero` and `Comments`;
- protovalidate constraints carried over as keywords;
- `format` values `int32`, `int64`, `float`, `double` and `byte` on numeric and bytes fields;
- an open object ending an inline message cycle.

With `DoNotReference: true`, invopop recurses into a self-referencing type without end.

## Goals / Non-Goals

**Goals:**
- One full schema per answer type, which the wire form is cut from and the answer is validated against, so no constraint is enforced by neither the model nor the code.
- Every schema handed to a provider is one that provider accepts, or generation fails at startup rather than on the first call.
- No package-level state.

**Non-Goals:**
- `testing/llmschematest`. It depends on llmschema, so siblings-released-first puts it in the next tier, with llmclient.
- A combined validate-and-decode helper. Callers decode Go types with `encoding/json/v2` and proto messages with `protojson` after `Validate`.
- Business-rule validation. It stays in the caller's code.
- Schema caching.

## Decisions

### 1. One full schema; the wire form is cut from it

```
 Go type ----llmschema.Reflect[T]()-----------+
 proto msg --protobuf.FromProto(d, f)---+--> full schema: strict, every declared constraint
 fragment ---llmschema.StrictFragment(m)------+    and format kept, open objects refused
                                                    |                          |
                                      llmschema.Wire(provider, s)   llmschema.Validate(s, answer)
                                                    v                          v
                              ordered JSON sent to the model,     nil, or *ValidationError:
                              removed limits in descriptions      every violation, by pointer
```

The signatures:
- `Reflect[T any]() (*jsonschema.Schema, error)`. The `build` callback is gone: it only keyed mercator's cache, so the caller now modifies the returned schema directly.
- `protobuf.FromProto(desc protoreflect.MessageDescriptor, files *protoregistry.Files) (*jsonschema.Schema, error)`, where a nil `files` means no comments.
- `StrictFragment(fragment jsontext.Value) (jsontext.Value, error)`. It takes and returns JSON text, so a published fragment keeps its declared property order.
- `SetEnum(s *jsonschema.Schema, values []string, path ...string) error`, `Describe(s *jsonschema.Schema, description string, path ...string) error` and `SetProperty(s *jsonschema.Schema, name string, value *jsonschema.Schema) error`.
- `Object(fragments map[string]jsontext.Value) (*jsonschema.Schema, error)`.
- `Wire(provider string, schema any) (jsontext.Value, error)`, where the schema is a `*jsonschema.Schema` or a `jsontext.Value`; any other type is marshalled with `json.Deterministic(true)`.
- `Validate(schema any, answer []byte) error`, taking the same schema types.

Alternative considered: mercator's way, forbidding stripped keywords in the schema and checking those limits by hand at each call site. It splits one constraint between a struct tag that can't be used and code each caller must remember to write.

### 2. Strict when built

After invopop reflects the type (`DoNotReference: true`, with `$schema` and `$id` cleared), one strict pass walks the schema:
- it closes every object;
- it lists every property in `required`;
- it wraps a property that wasn't required, meaning tagged `omitempty` or `omitzero`, as `anyOf: [<schema>, {"type": "null"}]`. The description and every limit stay on the non-null branch, and the wrapper and the null branch carry none, so runtime constraints and `Wire`'s appended limits land on the same node.

Nullability follows `omitempty` and `omitzero` only, the tags invopop reads as optional. A `*string` without either stays required and non-null. The reflected schema no longer knows which fields were pointers, and recovering that would mean a second walk over the type that repeats invopop's field naming. (Saif chose this in review.)

Where the pass meets a node it can't close without changing its meaning, it fails with `ErrOpenObject`, naming the JSON Pointer. That means `additionalProperties` being a schema or `true`, any `patternProperties` (invopop's `map[int]T`), an empty subschema, or an array with no `items` (protoschema's `ListValue`). Those are what maps, `any`, `Struct`, `Value` and `ListValue` produce. Anthropic and OpenAI both need closed objects, and closing a map would make `{}` its only valid answer.

Before reflecting, `Reflect` walks the Go type graph and fails with `ErrRecursiveType`, naming the type, on a cycle. Otherwise invopop overflows the stack. The walk:
- follows only exported, JSON-visible fields (not `json:"-"`), slice, array and map elements, and pointers;
- stops at types that supply their own schema (`JSONSchema` or `JSONSchemaAlias` methods) and at the types invopop maps itself (`time.Time`, `url.URL`, and the like);
- flags a type only when it repeats on the current path, so a type used twice side by side still passes.

The strict pass accepts only an allowlist of keywords and fails on any other with `ErrUnsupportedKeyword`, naming it (Saif chose an allowlist over keyword denylists in review round 6, after each round found another keyword slipping past). The allowlist is structure (`type`, `properties`, `required`, `additionalProperties`, `items`, `prefixItems`, `enum`, `const`, `anyOf`, `oneOf`, and for fragments `$defs`, `definitions` and `$ref`); annotations (`description`, `title`, `default`, and `examples`, `$comment`, `deprecated`, `readOnly`, `writeOnly`, `$schema` and `$id`, which Wire drops silently); removable limits and `format` (`minLength`, `maxLength`, `pattern`, `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `multipleOf`, `minItems`, `maxItems`, `uniqueItems`, `minProperties`, `maxProperties`, `format`); and `x-` vendor extensions, kept in the full schema and dropped silently by Wire. So `allOf`, `not`, `if`/`then`/`else`, the dependent keywords, `contains`, `propertyNames`, the unevaluated keywords, `$dynamicRef` and content keywords all fail, `patternProperties` as an open object first. `allOf` is out on purpose: closing each branch on its own makes every branch refuse the properties the others declare, so no answer could fit, and a branch can reach its object through `$ref` or nesting, where no local check sees it. Branches aren't merged. A `$ref`, `anyOf` or `oneOf` beside `properties` in one node fails the same way, naming that keyword, since parent and branches would each be closed alone (a nullable wrapper never sits beside properties). An object node with no `properties` loses any `required`. On a schema built from Go types, which is fully inlined, any `$ref` and any `$defs` below the root fail too, since a type's own `JSONSchema` method could otherwise leave one dangling; a fragment keeps its root `$defs` and the local refs into them, which resolve from its root, and a fragment node holding a `$ref` isn't open for lacking properties or items, since its definition is checked on its own. The pass renames `oneOf` to `anyOf`, failing with `ErrOneOfWithAnyOf` when a node holds both, so the full schema and the wire form mean the same and `Validate` never enforces oneOf's exactly-one rule the model wasn't told. Object nodes are recognised by having nothing but `Extras`, so a schema a type supplies with raw extras is still checked.

`StrictFragment` applies the same rule, from one shared table of cases, to a `jsontext.Value` fragment published elsewhere. Its result is the full schema for that fragment, with nothing stripped, so answers validate against it, nulls included.

Runtime additions keep the shape. `SetProperty` lists the property as required. `Object` builds a closed, all-required object, properties in sorted name order, whose property schemas are the fragments made strict. Each fragment is kept in the node's `Extras`, one entry per top-level keyword of the strict fragment, each a `jsontext.Value`. It isn't unmarshalled into `jsonschema.Schema`, which would drop keywords invopop doesn't model, or into nested maps, which invopop's v1 marshalling would re-sort; `jsontext.Value` marshals byte for byte. The strict pass and the path walk treat such a node as already strict and opaque: they don't descend into it.

Alternative considered: keeping strictness as a test-time assertion only, as mercator does. An answer type someone forgot to test would go out non-strict, and the provider would drop whole elements instead of failing.

### 3. Proto messages: protobuf

`FromProto` builds with `protoschema.New(protoschema.Options{Closed: true, OmitEnumZero: true, Comments: files})`. It then makes every field required, and nullable only when the field descriptor `HasPresence()` (an `optional` scalar, a message or a oneof member) and protoschema didn't already list it as required, which it does for a protovalidate `required` rule. Fields are matched by `JSONName`. Implicit-presence scalars, enums, repeated and map fields stay non-null, so a `null` enum can't decode through protojson to the `_UNSPECIFIED` zero that `OmitEnumZero` exists to hide. Map fields and protoschema's cycle-ending open object fail with `ErrOpenObject` under decision 2.

A oneof's exclusivity isn't expressed in the schema. Each member is a nullable property, and each member's description says to set at most one of the group and leave the others null. JSON Schema can only express "at most one non-null" through `not` over each pair, which both wire forms refuse (decision 6). An answer that sets two members passes `Validate` and then fails `protojson.Unmarshal` with "oneof field is already set". The README says that decode error is the retry text for oneofs.

It lives in its own package so a Go-types-only caller doesn't compile protobuf, protoschema or protovalidate. (Saif chose this in review.) Tests build their messages the way protoschema's do: buf-generated test messages plus a `testdata/descriptors.binpb` for comments, behind a `//go:generate` line, with `make check-generated` covering them.

### 4. No cache

Every `Reflect` call reflects afresh, so `Build`, `Derive` and the variant key go. Reflection costs microseconds, against an LLM call that takes seconds. Dropping the cache also removes the package-level map, which breaks the no-global-state rule, and the "must not modify" trap that `SetEnum` used to fall into.

### 5. Runtime constraints by path

A path is a list of property names. Walking it passes through an array's `items` and a nullable wrapper's non-null branch. `SetEnum`, `Describe` and `SetProperty` fail with `ErrUnknownPath` when the path doesn't resolve, rather than doing nothing silently, since a mistyped path would otherwise drop a runtime constraint unseen.

`SetEnum` on an array constrains its elements. On a nullable property it constrains the non-null branch and keeps null allowed. An empty values list stays a no-op, because strict mode reads an empty enum as "nothing is valid".

The file is `constrain.go`.

### 6. Wire forms

`Wire` walks the schema's JSON as `jsontext` tokens, so the output keeps the declared property order. OpenAI keeps property order in its answers, and callers rely on that to put reasoning fields first. A `map[string]any` round trip would lose it. The input is never modified.

The per-provider policy is an unexported table of keywords and allowed `format` values, each entry dated with when it was checked against the provider's docs:

| | removed keywords | allowed `format` values |
|---|---|---|
| openai | `minLength`, `maxLength`, `pattern`, `uniqueItems`, `minProperties`, `maxProperties`, `default` (and `oneOf` renamed `anyOf`) | `date-time`, `time`, `date`, `duration`, `email`, `hostname`, `ipv4`, `ipv6`, `uuid` |
| anthropic | `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `multipleOf`, `minLength`, `maxLength`, `minItems`, `maxItems`, `uniqueItems`, `minProperties`, `maxProperties` (and `oneOf` renamed `anyOf`) | `date-time`, `time`, `date`, `duration`, `email`, `hostname`, `uri`, `ipv4`, `ipv6`, `uuid` |

Only limits are removed: keywords that bound a value the answer already has, and can be said in words. OpenAI documents length and pattern as supported. Removing them is policy: its strict mode cuts text to meet `maxLength`, which leaves junk, as mercator's 2026-10-06 probe found. Every other entry is a keyword or value the provider refuses.

A keyword that shapes the answer is never removed, because the model couldn't then produce what the full schema demands. `Wire` applies the same allowlist as the strict pass, for schemas that never went through it: a keyword outside it fails with `ErrUnsupportedKeyword`, naming its pointer, annotations it drops are dropped silently, and `x-` extensions are dropped silently.

A removed constraint or format is appended to the property's description in words (for example "At most 80 characters."), so the model still sees the limit. This is what anthropic-sdk-go's own transform does. The table stays here, not delegated to that SDK, so llmschema carries no vendor SDK and both providers follow one rule. (Saif chose this in review.)

A root that isn't an object fails with `ErrRootNotObject`, since OpenAI refuses one. A node holding `oneOf` beside `anyOf` fails with `ErrOneOfWithAnyOf` on either provider, since both rename `oneOf` to `anyOf`, the only union keyword their strict modes take. Schemas built through the strict pass already carry `anyOf`; the rename in `Wire` is for schemas that weren't. For anthropic, `anyOf` beside `type` or `properties` fails with `ErrAnyOfWithSiblings`. Each names its pointer. Anthropic's limitations list that second combination as unsupported. An unknown provider fails with `ErrUnknownProvider`. The provider names `OpenAI` and `Anthropic` are exported constants, which llmclient's config will reuse.

### 7. Validation

`Validate`:
- marshals the schema with `encoding/json/v2`;
- compiles it with `github.com/santhosh-tekuri/jsonschema/v6` (draft 2020-12) with `AssertFormat()` on, so a malformed `date-time` fails while unknown formats such as `int64` are ignored;
- checks the answer.

Violations are flattened from the library's error tree to its leaves. Where an `anyOf` has a null branch and another branch produced leaves, the null branch's "want null" leaf is dropped, so a too-long optional string reports its length, not that it should be null. Each violation is an RFC 6901 JSON Pointer (`""` for the root) and a message. `*ValidationError`'s `Error()` lists them one per line, in text meant to go back to the model as the single retry. An answer that isn't JSON is one violation at `""`. A schema that won't compile is a programming error and returns `ErrInvalidSchema`, never a `*ValidationError`.

The library is maintained (v6.0.3, August 2026, last commit December 2026), implements the full draft, and reports each violation's location. Writing a JSON Schema validator by hand is the solved, fiddly problem the constitution sends to a library. Compiling on every call matches decision 4.

### 8. llmprompt

`Parse(fs.FS) (*Set, error)` reads the root `*.md` files into one `text/template` set with `missingkey=error`, dropping each file's single final newline. An FS with no root `.md` file fails with `ErrNoPrompts`, which catches the common `//go:embed prompts/*.md` mistake of passing the FS without `fs.Sub`. `(*Set).Render(name, data)` executes one prompt; an unknown name fails with `ErrUnknownPrompt`.

Functions come from an explicit allowlist taken from sprig's `TxtFuncMap`. sprig's `HermeticTxtFuncMap` isn't hermetic despite its name: it keeps `ago`, `toDate`'s local time zone, `shuffle`, `randInt`, `bcrypt`, `htpasswd`, `encryptAES` and the key and cert generators. The allowlist is:
- strings: `trim`, `trimPrefix`, `trimSuffix`, `upper`, `lower`, `title`, `replace`, `repeat`, `contains`, `hasPrefix`, `hasSuffix`, `quote`, `squote`, `indent`, `nindent`, `trunc`, `wrap`, `join`, `split`, `splitList`;
- lists: `list`, `first`, `last`, `rest`, `initial`, `append`, `uniq`, `has`, `compact`, `sortAlpha`;
- math: `add`, `sub`, `mul`, `div`, `mod`, `max`, `min`;
- defaults: `default`, `empty`, `coalesce`, `ternary`;
- conversion: `toString`, `toJson`, `toPrettyJson`.

Map-iterating functions such as `keys` are excluded, because their order is random. A test asserts that every function the spec names as refused fails to parse.

There's no fx Module: a package embeds its prompts and parses them once in its constructor. sprig (`github.com/Masterminds/sprig/v3`) was last released in August 2024. Helm depends on it and it isn't archived. The maintained fork `go-sprout/sprout` is the way out if a vulnerability appears with no fix.

### 9. JSON

Both modules use `encoding/json/v2` and `encoding/json/jsontext`. Go 1.27 enables that experiment by default, as httppagination already relies on.

## Risks / Trade-offs

- **Provider rules drift.** The table in decision 6 is dated knowledge. → Each entry and `docs/llm.md` carry the date it was checked. A provider that starts refusing another keyword surfaces as a 400 on the first call, and the fix is one table entry.
- **Validation cost.** Compiling a schema on every call costs more than reflecting it. → It's still far below the LLM call it follows. If profiling ever shows otherwise, an exported compiled form can be added then.
- **Strictness changes what mercator ports would see.** An `omitempty` field mercator sent as optional is now required and nullable, and a map field now fails generation. → This is the shape strict mode needs anyway. Non-strict output drops whole elements, and a closed map only ever comes back `{}`.
- **sprig's age.** → As in decision 8.

## Migration Plan

New modules, nothing to migrate. Both release as 0.1.0 in one PR. testing/llmschematest and llmclient follow in the next change, once `llm/llmschema/v0.1.0` is published.

At archive, the durable rationale rolls into `docs/llm.md`: decisions 1, 2, 4, 6 and 7, and the provider table with its dates. The tasks write that page, so the archive only checks it.

## Deviations

What the implementation did that the decisions above don't say, each accepted in review:

- **golang.org/x/text is a direct require of llmschema.** santhosh-tekuri/jsonschema renders a violation's message only through an x/text message printer; the module was already in the graph through that library.
- **members.go** holds the helpers that split a JSON object or array into its members and write it back in order, shared by the strict pass, `Wire` and `Object`. It isn't in decision 2's file list.
- **Provider dates.** Both policy entries carry 2026-12-12, the date this proposal was written and reviewed; the implementer didn't re-check the providers' docs.
- **FromProto reuses StrictFragment.** It lists the non-null fields as required on protoschema's output, then runs the JSON through `StrictFragment` and reads it back, so proto messages and Go types share one strict rule without a new export.
- **SetProperty stores a strict copy of its value**, so it can fail with `ErrOpenObject` or `ErrUnsupportedKeyword`, leaving both the schema and the value unchanged.
- **Object-built properties are opaque to SetEnum and Describe**, which fail with `ErrUnknownPath` on them.
- **No double wrap.** A property the strict pass would make nullable that already accepts null (an anyOf or oneOf null branch, or a null type) isn't wrapped again.
- **Docs extras.** docs/llm.md also covers llmprompt's rendering policy (decision 8). The docs/http.md line now says Go 1.27 enables `encoding/json/v2` by default.
- **protovalidate pin.** The generated protovalidate package is pinned to protoschema's version, which matches the fixture's buf.lock commit, rather than the newer one go mod tidy picked.

## Review fixes

Round 1, each with a test that failed first:

1. `StrictFragment` and the strict pass over Go-type schemas refuse an `allOf` whose branches carry properties with `ErrUnsupportedKeyword` (decision 2).
2. `Object` refuses a fragment holding `$ref`, `$dynamicRef`, `$defs` or `definitions`, with `ErrUnsupportedKeyword` naming the pointer, since nesting breaks local references.
3. `Validate`'s compiler uses a loader that loads nothing, so a relative or `file:` `$ref` is `ErrInvalidSchema` instead of reading a host file.
4. The recursion check follows a `JSONSchemaAlias` type as invopop does, stopping only at `JSONSchema` providers, so a cycle through an alias is `ErrRecursiveType`, not a stack overflow.
5. `StrictFragment` clones its result before compacting, so a whitespace-wrapped boolean fragment is left byte-identical.
6. `Reflect` gives invopop a `Mapper` that deep-copies each schema a type's `JSONSchema` method returns, so a shared schema is never rewritten (invopop writes field tags into it, then the strict pass and runtime constraints do) and concurrent `Reflect` calls don't race.
7. `FromProto` keeps a proto2 `required` field (editions `LEGACY_REQUIRED`) non-null; a proto2 fixture covers it.
8. `Validate` drops the null branch's "want null" under `oneOf` as well as `anyOf`.
9. llmprompt drops a final CRLF as well as a final LF.
10. llmprompt requires golang.org/x/crypto v0.61.0 over sprig's v0.26.0, so govulncheck finds no vulnerabilities in required modules. sprig's own suite fails `TestShuffle` and `TestRound` under both versions; neither function is on the allowlist.

Round 2, each with a test that failed first:

1. The strict pass refuses every `allOf`, for fragments and Go types, with `ErrUnsupportedKeyword` naming it, replacing round 1's check for properties written directly in a branch: `allOf` over `$ref`s passed that check and produced a schema no answer fits. It also refuses `$ref` beside `properties` in one node.
2. A fragment's `required` is always rewritten from its property names, and dropped when there are none, as the Go-type pass already did.
3. Copying a provided schema also copies `Examples` and the slices in `Extras`, which invopop appends field tags to.
4. `Validate` sorts violations by pointer, then message, and splits a message naming several properties (required, additionalProperties) into one violation per property, sorting the names of dependent-required messages, so the same answer always gives the same text.
5. `SetProperty` runs the strict pass on a copy and stores it only on success, so a failure leaves the caller's value unchanged.
6. `Object` refuses a fragment that is `false` with `ErrUnsupportedKeyword` naming its property, rather than an error matching no sentinel.
7. A one-member oneof gets no exclusivity description; two members say "the other", more say "the others". The fixture gains a one- and a three-member oneof.

Round 3, each with a test that failed first:

1. The strict pass over Go-type schemas refuses any `$ref` or `$dynamicRef`, and `$defs` below the root, with `ErrUnsupportedKeyword`, so a type whose `JSONSchema` method uses `$ref` fails `Reflect` instead of returning a dangling reference. The refusal is scoped to Go types, accepted in review: the spec's "fully inlined" covers them, while fragments keep their root `$defs` and the local refs into them, which resolve from their root (Object already refuses references).
2. `SetEnum` fails with a new sentinel, `ErrNotString`, when the values it would constrain aren't strings, leaving the schema unchanged.
3. llmprompt wraps an execution error as "rendering <prompt>: ...", so a missing key in an included partial still names the prompt rendered.
4. `omitzero` makes a field nullable as `omitempty` does, as invopop reads both as optional; the godoc, README, docs/llm.md, this design and the spec now say so, and a test covers it.
5. The strict pass refuses `contains` and `propertyNames`, for fragments and Go types, with `ErrUnsupportedKeyword`.
6. `Wire` and `Validate` take JSON text as `[]byte` too, besides `jsontext.Value` (which `json.RawMessage` is an alias of on Go 1.27), so a schema read with `os.ReadFile` works.

Round 4, each with a test that failed first:

1. `Wire` renames `oneOf` to `anyOf` for openai as for anthropic, since anyOf is the only union keyword OpenAI's strict mode takes either, and invopop emits oneOf for a `nullable` tag and a proto enum Go type. `ErrOneOfWithAnyOf` applies to both providers. Decision 6's table, the spec's OpenAI scenario and failure bullets, docs/llm.md and the README follow.
2. The recursion check mirrors invopop's field walk: a struct's `JSONSchemaProperty` alias type is checked in place of the field's, and a field tagged `inline` is followed whether exported or not, so both cycles are `ErrRecursiveType` instead of a stack overflow.
3. `SetEnum` resolves the path and refuses an Object-built property before the empty-list return, so the same path fails the same way whatever the values.
4. llmprompt's `Parse` fails with a new sentinel, `ErrDuplicatePrompt`, naming both files, when a `{{define}}` in one file is named like another prompt file, rather than silently replacing it.
5. `readObject` and `readArray` return the decoder's error as it is, so a malformed schema reads "reading schema: jsontext: ..." once.

Round 5, each with a test that failed first:

1. The strict pass refuses `anyOf` or `oneOf` beside `properties`, for fragments and Go types, with `ErrUnsupportedKeyword`: a discriminated union closed parent and branches separately and no answer fit.
2. llmprompt's `Parse` records every defined name across files and fails with `ErrDuplicatePrompt`, naming both files, when a name is defined twice, not only when a define matches a prompt file.
3. An Object node is one whose modelled fields are all zero besides raw `Extras`, so a schema a type's `JSONSchema` method supplies with a raw vendor extra still goes through the strict pass.
4. A fragment node holding `$ref` or `$dynamicRef` isn't refused as an open object for lacking properties or items; the definition is checked on its own.
5. The strict pass renames `oneOf` to `anyOf` in the full schema, and refuses `oneOf` beside `anyOf` with `ErrOneOfWithAnyOf`, so validation means what the wire form says. `Wire` keeps its rename for schemas not built through the strict pass.
6. `Object`'s reference check walks every token of a fragment, so a `$ref`, `$dynamicRef`, `$defs` or `definitions` under any keyword is refused; a property named like one is refused too.
7. A removed `minLength`, `minItems` or `minProperties` of 0 adds no sentence to the description.

Round 6, each with a test that failed first. Saif decided this round that the strict pass and `Wire` accept an allowlist of keywords rather than refusing named ones (decision 2), since every round had found another keyword slipping past a denylist.

1. The allowlist replaces the named refusals in the strict pass (for Go types and fragments) and in `Wire`. `x-` vendor extensions are kept in the full schema and dropped silently by `Wire`; the annotations `examples`, `$comment`, `deprecated`, `readOnly`, `writeOnly`, `$schema` and `$id` are dropped silently by `Wire` too. `minProperties` and `maxProperties` join both providers' removed lists with description sentences. A `[]byte` field, which invopop reflects with `contentEncoding`, now fails `Reflect` with `ErrUnsupportedKeyword`.
   The policy entries were checked on 2026-12-12 against OpenAI's structured-outputs guide (developers.openai.com) and Anthropic's (platform.claude.com):
   - Confirmed for OpenAI: its format list; length, pattern, numeric bounds and minItems/maxItems documented as supported; `anyOf`, `$defs` and `$ref` supported; `allOf`, `not`, `dependentRequired`, `dependentSchemas`, `if`, `then` and `else` unsupported. Not confirmed, since the guide doesn't mention them: `oneOf`, `uniqueItems`, `minProperties`, `maxProperties`, `title`, `default` and `examples`. `uniqueItems`, `minProperties` and `maxProperties` are now removed for openai as the safe side; `title` and `default` are still sent.
   - Confirmed for Anthropic: its format list; `oneOf` and `not` unsupported; `anyOf` beside `type` or `properties` unsupported; `$ref`, `$defs`, `definitions`, `enum`, `const` and `default` supported; minimum, maximum, minLength, maxLength and multipleOf removed by its own SDKs; `minItems` limited to 0 or 1 (removed here outright). Not confirmed, since the visible page was cut short: `exclusiveMinimum`, `exclusiveMaximum`, `maxItems`, `uniqueItems`, `minProperties`, `maxProperties`, `title` and `examples`; the limits are removed as the safe side and `title` is still sent. Anthropic lists recursive schemas as unsupported; a fragment that recurses through `$ref` isn't refused here.
2. An object node with `required` but no `properties` loses the `required`, in both passes.
3. llmprompt lists prompt files with `fs.ReadDir`, skipping a directory named like a prompt.
4. A field tagged `jsonschema:"required"` stays required and non-null even with `omitempty`; documented in the godoc, README and docs/llm.md, with a test.
5. docs/http.md keeps the reason the JSON codec stays on encoding/json v1 (v1's leniency, which consumers rely on) beside the corrected `GOEXPERIMENT` fact.
   Three calls made this round were accepted in review: `[]byte` fields are refused (documented), `uniqueItems` is removed for openai as the safe side, and `x-` extensions are dropped silently by `Wire` while the full schema keeps them.
6. Godocs link other packages' symbols (`[jsonschema.Schema]`, `[jsontext.Value]`, `[encoding/json.RawMessage]`, `[protoregistry.Files]` and the like).

Round 7, the final round, each with a test that failed first:

1. A type with a MarshalText method and no `JSONSchema` or `JSONSchemaAlias` method reflects as a string, through the reflector's `Mapper`, and the recursion walk stops there. A type with `MarshalJSON` or `MarshalJSONTo` and no schema method fails `Reflect` with a new sentinel, `ErrCustomMarshaler`, naming the type. Deviation from the review's wording: a type with both methods counts as a JSON marshaler, not a string, since encoding/json prefers MarshalJSON (big.Int writes a number); `time.Time` and `net.IP` keep the formats invopop gives them. `json.RawMessage` now fails with `ErrCustomMarshaler` rather than `ErrOpenObject`.
2. Array-valued `items` and boolean `exclusiveMinimum` or `exclusiveMaximum`, older drafts' forms Validate's draft 2020-12 compiler refuses, fail the strict pass and `Wire` with `ErrUnsupportedKeyword`.
3. `default` is removed for openai, as its docs don't confirm it, and described as "Defaults to <JSON value>."; anthropic, whose docs confirm it, keeps it.
4. `SetProperty` refuses the schema true or false with `ErrUnsupportedKeyword`, and `SetEnum` and `Describe` return `ErrUnknownPath` on a boolean schema node, so invopop's shared `FalseSchema` and `TrueSchema` are never modified.
5. `Validate` reads the answer with jsontext first, which refuses a repeated member name, and reports the repeat as a violation at the member's pointer, since the validator would keep the last value while protojson and encoding/json/v2 refuse the answer.
6. The removed-pattern sentence quotes the regular expression with `strconv.Quote`.


## What happened

- Shipped as planned in one tier: llm/llmschema (with its `protobuf` subpackage) and llm/llmprompt at 0.1.0.
- The proposal review ran three rounds. The implementation review ran the full seven rounds the process allows, with every finding fixed and tested. Round 6 switched the strict pass and `Wire` from keyword denylists to an allowlist (Saif's decision), after each round had found another keyword slipping past.
- Open follow-ups, not started:
  - **Live-call check:** a live call against both providers, to confirm they accept the wire forms. It belongs with the llmclient change.
  - **Provider rules:** re-check the entries the round-6 docs check couldn't confirm.
  - **Recursive fragments:** refuse fragments that recurse through `$ref`, which Anthropic doesn't support.
  - **testing/llmschematest:** it moves to the llmclient tier.
