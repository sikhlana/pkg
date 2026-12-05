# protoschema

Builds JSON Schemas from protobuf message descriptors, in the shape protojson writes and carrying the message's protovalidate rules, so every schema view of a boundary message, such as an OpenAPI body or an LLM tool's input, comes from the proto itself. [docs/proto.md](../../docs/proto.md) says why the schema is shaped this way.

## Configuration

None. `protoschema` is a builder a caller constructs per document with `Options`, developer wiring with nothing for an operator to set.

## Exported Members

| Name | Description |
|------|-------------|
| Options | Shapes the schemas a Builder emits. |
| Options.RefPrefix | When set, the built message and every message it reaches become a $ref to the prefix followed by the full proto name, each collected once in Definitions. When empty, nested messages are inlined. |
| Options.OmitEnumZero | Leaves an enum's zero value out of its names, for a consumer that must never offer it. By default every value is listed. |
| Options.Closed | Sets additionalProperties to false on every message object. |
| Options.Comments | Files built from a descriptor set that kept its source info. Each field's and message's leading comment becomes its schema's description. |
| Builder | Builds schemas under one set of Options, accumulating definitions. One per document: not safe for concurrent use. |
| New | Returns a Builder with no definitions. |
| Builder.Message | Returns a message's schema: a $ref with a RefPrefix, otherwise its object schema with nested messages inlined. A well-known type takes its protojson shape and adds no definition. |
| Builder.Definitions | Returns the object schemas of the messages referenced so far, keyed by full proto name. |

## Usage

### Standalone

Without a `RefPrefix`, a message's schema is one self-contained object, nested messages inlined, which is what an LLM tool's input wants. A model must never be offered an enum's unset value, so leave it out:

```go
b := protoschema.New(protoschema.Options{OmitEnumZero: true, Closed: true})

input := b.Message((&pb.CreateSiteRequest{}).ProtoReflect().Descriptor())
```

For a document that names its schemas, such as OpenAPI's `components.schemas`, set a `RefPrefix` and build every message with the same builder. Each message, and every message it reaches, is collected once:

```go
b := protoschema.New(protoschema.Options{RefPrefix: "#/components/schemas/"})

request := b.Message((&pb.CreateSiteRequest{}).ProtoReflect().Descriptor())   // {"$ref": "#/components/schemas/acme.v1.CreateSiteRequest"}
response := b.Message((&pb.CreateSiteResponse{}).ProtoReflect().Descriptor())

for name, schema := range b.Definitions() {
	components[name] = schema // acme.v1.CreateSiteRequest, acme.v1.Site, ...
}
```

The output is invopop's `jsonschema.Schema`, JSON Schema draft 2020-12, which OpenAPI 3.1 adopts: a `description` sits beside a `$ref`, and `google.protobuf.Value` is the schema `true`. Converting to an OpenAPI 3.0 library's types is the consumer's job.

#### What the schema describes

The schema describes the message as protojson writes it:

| Proto | Schema |
|-------|--------|
| field names | proto3 JSON names (lowerCamelCase), in field order |
| bool | boolean |
| string | string |
| bytes | string, format byte |
| int32, sint32, sfixed32 | integer, format int32 |
| uint32, fixed32 | integer, format int64 |
| int64, sint64, sfixed64, uint64, fixed64 | string, format int64 |
| float, double | number, format float or double |
| enum | string listing the full value names in declaration order, zero included unless OmitEnumZero |
| repeated | array of the element's schema |
| map | object whose additionalProperties are the value's schema |
| oneof | each member an ordinary property, none required by the oneof |
| google.protobuf.Timestamp | string, format date-time |
| google.protobuf.Duration, FieldMask | string |
| wrapper types | the wrapped scalar's schema |
| google.protobuf.ListValue | array |
| google.protobuf.Value | no constraint |
| google.protobuf.Struct, Any | open object |
| google.protobuf.NullValue | null |
| any other google.protobuf message, such as Empty or SourceContext | an ordinary message, built from its fields |

A well-known type built as the message itself, such as a response body of google.protobuf.Struct, takes the same shape it has as a field, with or without a RefPrefix: it adds no definition, and Closed doesn't apply to it.

float and double fields, and FloatValue and DoubleValue, are typed as number, but protojson writes NaN and the infinities as the strings "NaN", "Infinity" and "-Infinity", which the schema doesn't admit.

protojson also accepts numbers for 64-bit integers and enums when decoding, so the schema is stricter than the decoder: it names the form the server writes back.

#### protovalidate rules

These rules are carried:

- **Required.** A field is listed as required when it's marked `required`, or when it has no presence, its rules aren't ignored at the zero value, and it has a positive string `min_len`, repeated `min_items` or map `min_pairs`.
- **Strings.** `min_len`, `max_len` and `pattern`, on the field or, for a repeated string, on each item.
- **Integers.** `int32`, `int64` and `uint32` bounds become `minimum` and `maximum`, an exclusive bound written as its inclusive neighbour (`gt: 0` is `minimum: 1`). A lower bound above the upper, protovalidate's outside-the-range form, carries neither.

Rules ignored always (`IGNORE_ALWAYS`) carry nothing, required included. Rules ignored at the zero value (`IGNORE_IF_ZERO_VALUE`) are still carried, so the schema rejects a zero value the server accepts.

A few things to know about those that are carried:

- Bounds on a 64-bit field sit on its string schema, where JSON Schema validators don't apply them. They're documentation only.
- Patterns are copied as written. protovalidate patterns are RE2 and JSON Schema patterns are ECMA-262; the common subset matches, but an RE2-only construct such as `\z` or `(?P<name>…)` can validate differently.
- Other rules that reject a zero value, such as `int32.gt: 0` or `string.len`, don't make a field required.

These rules aren't carried, and leaving one out never fails the build:

- oneof exclusivity, and a required oneof;
- bounds on `uint64`, `sint32`, `sint64`, `fixed32`, `fixed64`, `sfixed32`, `sfixed64`, `float` and `double` fields;
- every other string rule: `len`, `min_bytes`, `max_bytes`, `prefix`, `suffix`, `contains`, `not_contains`, `in`, `not_in`, `const`, and formats such as `email` or `uuid`;
- numeric `const`, `in` and `not_in` on any kind;
- `bytes` rules;
- `enum.in`, `enum.not_in` and `enum.defined_only`;
- repeated item counts, beyond their effect on required;
- map key and value rules;
- message-level and CEL rules;
- proto2 `required` and editions `LEGACY_REQUIRED` field presence, which don't make a field required although protojson rejects input that omits one.

The server still enforces every rule, through `httpvalidation/protobuf` for instance, so the schema undersells the contract rather than misstating it.

#### Recursive messages

Inlined, a message reached again while it's being inlined becomes an open object, so a recursive message ends but loses its shape below the first level. A recursive message wants a `RefPrefix`, under which it resolves through its own reference.

#### Closed objects

`Closed` sets `additionalProperties: false` on every message object, inline or in the definitions. Map fields, well-known open objects such as `Struct`, and the open object that ends an inline cycle stay open. Every closed object points at invopop's shared `jsonschema.FalseSchema`, so copy a schema before editing it in place.

#### Descriptions

protoc-gen-go strips source info before embedding a file's descriptor, so generated messages carry no comments at runtime. To turn leading `.proto` comments into descriptions, build a descriptor set that keeps its source info alongside the generated code:

```bash
buf build --as-file-descriptor-set -o gen/go/descriptors/descriptors.binpb
```

`go:embed` only sees files inside its own package's directory, so put the set in a `descriptors` package beside the generated code that embeds it and returns the parsed files:

```go
// Package descriptors holds the descriptor set, with source info, that the generated code was built from.
package descriptors

import (
	_ "embed"
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

//go:embed descriptors.binpb
var set []byte

// Files parses the embedded descriptor set.
func Files() (*protoregistry.Files, error) {
	var fds descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(set, &fds); err != nil {
		return nil, fmt.Errorf("unmarshalling descriptor set: %w", err)
	}

	return protodesc.NewFiles(&fds)
}
```

Then pass the files to the builder:

```go
files, err := descriptors.Files()
if err != nil {
	return err
}

b := protoschema.New(protoschema.Options{RefPrefix: "#/components/schemas/", Comments: files})
```

Where that package lives depends on where the protos do:

- **Protos in the same repo:** the target that runs `buf generate` also runs `buf build` into the package, so a freshness check on generated code covers the set too.
- **Protos in a separate repo that publishes a generated Go module:** the package ships in that module, at the same version as the messages.
- **Generated code nobody can add files to, such as a BSR generated SDK, or each consumer generating from a remote ref:** the consumer runs `buf build` against the same input and ref into a package of its own, from the one variable its `buf generate` reads.

Lookup is by full name, so a missing, stale or source-less set only loses descriptions. A field's comment goes on its property: an array or map schema for repeated and map fields, and beside the `$ref` for a message field. A message's comment goes on its definition and on the object `Message` returns, never on a nested object inlined into another message, where the field's comment describes it. Trailing and detached comments, and enum value comments, are ignored.

### With fx

`protoschema` has no Module. A `Builder` accumulates definitions for one document, so it's not a shared singleton: build one per document, where the document is assembled.

```go
func (g *Generator) Document() *Document {
	b := protoschema.New(protoschema.Options{RefPrefix: "#/components/schemas/", Comments: g.files})
	doc := &Document{Operations: map[string]Operation{}}

	for path, op := range g.operations {
		doc.Operations[path] = Operation{Request: b.Message(op.Request), Response: b.Message(op.Response)}
	}

	doc.Schemas = b.Definitions()

	return doc
}
```
