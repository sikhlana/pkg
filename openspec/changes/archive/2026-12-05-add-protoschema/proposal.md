## Why

A proto message is the source of truth for every shape that crosses a service boundary, and two consumers need to read it as something other than a wire format. An OpenAPI document needs a JSON Schema for each request and response body, and so does an LLM tool's input. An enum also needs projecting into the value names a client exchanges: an OpenAPI enum, a structured-output vocabulary, a list filter. An earlier internal implementation already does both, with nothing project-specific in it, and the two packages are the foundation the planned `http/httpopenapi` module builds on. Porting them first gives that change, and a later LLM schema module, a published dependency to require.

## What Changes

- New module `proto/protoenum` (`go.saifmahmud.name/pkg/proto/protoenum`), starting at 0.1.0, ported from the earlier implementation:
  - **`Project[E]`** builds an immutable `Vocabulary[E]` of a generated enum's full proto value names, in enum order. The zero value is withheld by default.
  - **Options are typed by the enum** (`Option[E]`), so a predicate written for one enum can't be passed to another's projection. **`IncludingZero[E]`** admits every value, for consumers that publish every wire-valid value (OpenAPI, filters). **`Permitting[E]`** hands the decision to a caller-written predicate, meant as an exhaustive switch, so a value added to the enum later forces a decision.
  - **`Vocabulary.Values`** returns a copy of the admitted names. **`Vocabulary.Lookup`** resolves a name back to its value, and fails for a withheld, unknown or differently cased name.
  - **`Names`** returns every value name of an enum descriptor, zero included, for callers without a Go type.
- New module `proto/protoschema` (`go.saifmahmud.name/pkg/proto/protoschema`), starting at 0.1.0, ported from the earlier implementation:
  - **`New(Options)`** returns a `Builder`. **`Builder.Message`** gives a message descriptor's JSON Schema in protojson's shape: proto3 JSON names (lowerCamelCase), properties in field order, 64-bit integers as strings, bytes as base64 strings, enums as value names, and well-known types as protojson encodes them.
  - **protovalidate rules carried:** required fields (for a narrow, stated set of rules), string minimum and maximum length and pattern, and integer bounds on int32, int64 and uint32, with an exclusive bound written as its inclusive neighbour. Rules ignored always carry nothing.
  - **Options:**
    - `RefPrefix` emits nested messages as `$ref`s, each collected once in `Builder.Definitions`; without it, nested messages are inlined and a cycle ends in an open object.
    - `OmitEnumZero` leaves an enum's zero value out of its names, for a consumer that must never offer it, such as an LLM's structured output. By default every value is listed, zero included, because protojson writes the zero name and the server accepts it.
    - `Closed` sets `additionalProperties: false` on every message object.
    - `Comments` takes a `*protoregistry.Files` built from a descriptor set that kept its source info. Each field's and message's leading `.proto` comment becomes its schema's `description`, so an OpenAPI reader and an LLM calling a tool see the comment the proto's author wrote. Generated Go code drops comments, so without this option there are none to read.
  - **What isn't carried is stated:** oneof exclusivity; bounds on uint64, the sint, fixed and sfixed kinds, float and double; every other string rule (`len`, byte lengths, `prefix`, `suffix`, `contains`, `in`, `not_in`, `const`, formats); numeric `const`, `in` and `not_in`; `bytes` rules; `enum.in`, `not_in` and `defined_only`; repeated item counts beyond requiredness; map key and value rules; message-level and CEL rules; requiredness from any other rule that rejects a zero value; and requiredness from proto2 `required` or editions `LEGACY_REQUIRED` field presence, although protojson rejects input that omits such a field.
- How the ports differ from the earlier implementation:
  - Module paths and the fx-free shape follow this repo. Neither has an fx Module.
  - `google.protobuf.FieldMask` becomes a string and `google.protobuf.Value` an unconstrained schema, as protojson encodes them; the earlier implementation wrote both as open objects. `google.protobuf.UInt32Value` takes format `int64`, as a `uint32` field does; the earlier implementation gave it `int32`.
  - protoenum's options are generic over the enum (`Option[E]`, `IncludingZero[E]()`), so a mismatched predicate fails to compile; the earlier implementation's options weren't, and converted one enum's numbers into another's.
  - Enum schemas list the zero value by default, with `OmitEnumZero` to leave it out; the earlier implementation left it out unless `EnumZero` was set.
  - `Vocabulary.Values` returns a copy, so a caller can't change a shared projection; the earlier implementation returned its internal slice.
  - Rules ignored always add no constraint and no requiredness, as protovalidate enforces none; the earlier implementation applied them, and still marked a `required` field required.
  - An integer range whose lower bound exceeds its upper (protovalidate's outside-the-range form) carries no bounds; the earlier implementation wrote an impossible `minimum` above `maximum`.
  - protoschema lists an enum's names straight from its descriptor rather than through protoenum, so the two modules don't depend on each other.
  - Test messages are generated with buf from committed `testdata/*.proto`, as `httpvalidation/protobuf` does, rather than from descriptors built in Go.
  - New: the `Comments` option. The earlier implementation carried no descriptions.
- The root README gains two Modules rows, and `go.work` registers both modules.

## Capabilities

### New Capabilities

- `protoenum`: projecting a generated enum into its full value names in enum order, the zero value withheld by default, the zero-admitting and caller-decided options, lookup from name to value failing closed, and listing every name of an enum descriptor.
- `protoschema`: building a JSON Schema from a message descriptor in protojson's shape, with the protovalidate rules it carries and the ones it doesn't, inline versus `$ref` output with definitions collected once, cycle handling, the enum zero value listed by default and omitted on request, closed objects, and leading `.proto` comments as descriptions when a descriptor set with source info is given.

### Modified Capabilities

None.

## Impact

- **`proto/protoenum` (new module):** all of its exported API is new. Its exposure shape is plain functions (`Project`, `Names`), options generic over the enum (`Option[E]`, `IncludingZero`, `Permitting`) and an immutable value type (`Vocabulary` with `Values` and `Lookup`). It's stateless, so it has no fx Module, no Config and no runner.
- **`proto/protoschema` (new module):** all of its exported API is new. Its exposure shape is a builder: `New(Options)` returns a `Builder` with `Message` and `Definitions`. A `Builder` accumulates definitions, so it's per document, not a shared singleton. It has no fx Module, no Config and no runner.
- **Other modules:** none touched. `http/httpopenapi` and a later LLM schema module are expected to depend on `protoschema`.
- **New dependencies:** neither module requires the other. `google.golang.org/protobuf` (both, already used by `httpnegotiation` and `httpvalidation`); for `protoschema`, protovalidate's generated Go types (`buf.build/gen/go/bufbuild/protovalidate`, already required by `httpvalidation/protobuf`), `github.com/invopop/jsonschema` for the schema type, and `github.com/pb33f/ordered-map/v2`, the ordered map invopop's properties use. Comment lookup uses `protoregistry`, part of `google.golang.org/protobuf`. testify is used by tests only.
- **Docs and repo files:** `README.md` (two Modules rows), `go.work` (`use ./proto/protoenum` and `use ./proto/protoschema`).
- **Release:** one pull request adding both modules, since neither requires the other. Merging publishes `proto/protoenum/v0.1.0` and `proto/protoschema/v0.1.0`.
