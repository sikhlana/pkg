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
- it wraps a property that wasn't required, meaning tagged `omitempty`, as `anyOf: [<schema>, {"type": "null"}]`. The description and every limit stay on the non-null branch, and the wrapper and the null branch carry none, so runtime constraints and `Wire`'s appended limits land on the same node.

Nullability follows `omitempty` only. A `*string` without `omitempty` stays required and non-null. The reflected schema no longer knows which fields were pointers, and recovering that would mean a second walk over the type that repeats invopop's field naming. (Saif chose this in review.)

Where the pass meets a node it can't close without changing its meaning, it fails with `ErrOpenObject`, naming the JSON Pointer. That means `additionalProperties` being a schema or `true`, any `patternProperties` (invopop's `map[int]T`), an empty subschema, or an array with no `items` (protoschema's `ListValue`). Those are what maps, `any`, `Struct`, `Value` and `ListValue` produce. Anthropic and OpenAI both need closed objects, and closing a map would make `{}` its only valid answer.

Before reflecting, `Reflect` walks the Go type graph and fails with `ErrRecursiveType`, naming the type, on a cycle. Otherwise invopop overflows the stack. The walk:
- follows only exported, JSON-visible fields (not `json:"-"`), slice, array and map elements, and pointers;
- stops at types that supply their own schema (`JSONSchema` or `JSONSchemaAlias` methods) and at the types invopop maps itself (`time.Time`, `url.URL`, and the like);
- flags a type only when it repeats on the current path, so a type used twice side by side still passes.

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
| openai | `minLength`, `maxLength`, `pattern` | `date-time`, `time`, `date`, `duration`, `email`, `hostname`, `ipv4`, `ipv6`, `uuid` |
| anthropic | `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `multipleOf`, `minLength`, `maxLength`, `minItems`, `maxItems`, `uniqueItems` (and `oneOf` renamed `anyOf`) | `date-time`, `time`, `date`, `duration`, `email`, `hostname`, `uri`, `ipv4`, `ipv6`, `uuid` |

Only limits are removed: keywords that bound a value the answer already has, and can be said in words. OpenAI documents length and pattern as supported. Removing them is policy: its strict mode cuts text to meet `maxLength`, which leaves junk, as mercator's 2026-10-06 probe found. Every other entry is a keyword or value the provider refuses.

A keyword that shapes the answer is never removed, because the model couldn't then produce what the full schema demands. A fragment's `allOf` often carries its properties. Such a keyword fails `Wire` with `ErrUnsupportedKeyword`, naming its pointer:
- `not`, `if`, `then`, `else`, `dependentRequired` and `dependentSchemas` on either provider (Anthropic's supported-keyword list doesn't include them, checked against its structured-outputs page);
- `allOf` on openai.

A removed constraint or format is appended to the property's description in words (for example "At most 80 characters."), so the model still sees the limit. This is what anthropic-sdk-go's own transform does. The table stays here, not delegated to that SDK, so llmschema carries no vendor SDK and both providers follow one rule. (Saif chose this in review.)

A root that isn't an object fails with `ErrRootNotObject`, since OpenAI refuses one. For anthropic, a node holding `oneOf` beside `anyOf` fails with `ErrOneOfWithAnyOf`, and `anyOf` beside `type` or `properties` fails with `ErrAnyOfWithSiblings`, each naming its pointer. Anthropic's limitations list that second combination as unsupported. An unknown provider fails with `ErrUnknownProvider`. The provider names `OpenAI` and `Anthropic` are exported constants, which llmclient's config will reuse.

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
