# Proto

[proto/protoenum/README.md](../proto/protoenum/README.md) and [proto/protoschema/README.md](../proto/protoschema/README.md) say how to project an enum and build a schema from a message. This page says why they're shaped that way. The full discussion, including the alternatives rejected, is in the add-protoschema change's design.md under [openspec/changes](../openspec/changes).

## A schema describes what protojson writes

A proto message crosses a boundary as protojson, so its schema describes that encoding, not the message's definition. 64-bit integers are strings, enums are value names, and each type protojson encodes specially takes the shape protojson gives it: a `Timestamp` is a date-time string, a `Struct` any object, a `Value` any JSON value, a `NullValue` field `null`. Only protojson's own list is special: `Any`, `Timestamp`, `Duration`, the nine wrappers, `Struct`, `ListValue`, `Value` and `FieldMask`. Every other `google.protobuf` message, `Empty` included, is encoded field by field, so its schema is built like any other message's. Matching by package prefix instead would turn `SourceContext` or `DescriptorProto` into an open object that loses their fields.

protojson accepts more than it writes: numbers for 64-bit integers and enums, the strings `"NaN"` and `"Infinity"` for floats. The schema names the written form only. A published contract that names one form steers clients to the form the server sends back, and widening it would need `anyOf`s that LLM strict modes handle unevenly.

## Integer bounds are inclusive

An exclusive protovalidate bound becomes its inclusive neighbour: `gt: 0` is written `minimum: 1`. For integers that's exact, and it keeps the output to `minimum` and `maximum`, whose meaning is the same in every JSON Schema draft. `exclusiveMinimum` changed from a boolean in OpenAPI 3.0 to a number in 3.1 and draft 2020-12, so a consumer reading either dialect gets the same answer. A lower bound above the upper is protovalidate's outside-the-range form, which `minimum` and `maximum` can't express, so neither is written.

## The zero value: withheld from a vocabulary, listed in a schema

The two modules default differently on purpose. A protoenum vocabulary is what a consumer offers someone to choose from, such as a list filter or a model's structured output, and the unset value is never a choice, so it's withheld unless asked for. A protoschema enum describes what may appear on the wire, and protojson writes the zero name for an `optional` enum, a repeated element or a map value, which the server accepts, so it's listed unless `OmitEnumZero` says otherwise. An LLM schema module sets `OmitEnumZero`; an OpenAPI document doesn't.

## Descriptions come from a descriptor set

protoc-gen-go deletes a file's source info before embedding its descriptor, so a generated message carries no comments at runtime. Descriptions come from a descriptor set that kept its source info, which `buf build --as-file-descriptor-set` writes by default, looked up by full name. The comment in the `.proto` file is then the only place a description is written, and an OpenAPI reader and a model calling a tool read the same text.

Two alternatives were turned down. A custom field option survives code generation, but needs a published `.proto` with generated Go, writes each description twice beside its comment, and puts prose in string literals. A protoc plugin that turns comments into Go avoids the extra file, but can't run on BSR's remote generation, and buf already produces the set.

`go:embed` only sees its own package's directory tree, so the set belongs in a small package inside the generated Go module, beside the generated code, where it's versioned with the messages it describes. When the protos live in a separate repo that publishes a generated Go module, the package ships in that module. When nobody can add files to the generated code, as with BSR generated SDKs, each consumer builds the set from the same input and ref into a package of its own. A missing or stale set only loses descriptions, since a name it doesn't hold has no comment.
