# llmschema Specification

## Purpose

Builds the JSON schemas a structured-output LLM call needs: generated strict from the Go type or proto message the answer parses into, constrained at runtime, shaped for each provider's wire, and used to validate the answer afterwards.

## Requirements

### Requirement: Schemas from Go types are strict when built

A schema generated from a Go type SHALL be strict when returned:
- every object closed to unknown properties;
- every property listed as required;
- a property the type marks optional (`omitempty` or `omitzero`) made nullable, so the model may still answer null.

It SHALL be fully inlined, with no `$ref`, `$schema` or `$id`.

#### Scenario: Optional field becomes nullable
- **WHEN** a schema is generated for a struct with an `omitempty` field
- **THEN** the property is required, accepts null, and the object rejects unknown properties

#### Scenario: Nested types are inlined
- **WHEN** a schema is generated for a struct holding a slice of another struct
- **THEN** the element schema is inlined in place, and the schema holds no `$ref`

### Requirement: Open objects are refused

Generating a schema SHALL fail, with an error matching an exported sentinel and naming the property's path, when the type holds an object strict mode can't close without changing its meaning. That covers a map (including `patternProperties`), an `any` value, an empty subschema, or an array with no item schema. Closing it would leave `{}` as the only valid answer.

#### Scenario: Map field
- **WHEN** a schema is generated for a struct with a `map[string]string` field
- **THEN** generation fails with the open-object sentinel, naming that field's path

### Requirement: Recursive types are refused

Generating a schema for a Go type that refers to itself, directly or through other types, SHALL fail with an error matching an exported sentinel and naming the type, rather than recursing without end.

#### Scenario: Self-referencing struct
- **WHEN** a schema is generated for a tree node struct holding a slice of itself
- **THEN** generation fails with the recursive-type sentinel naming the type

#### Scenario: Self-referencing map, slice or array
- **WHEN** a schema is generated for a struct with a field whose type is a named map of itself, a named slice of itself, or a named array of slices of itself
- **THEN** generation fails with the recursive-type sentinel naming the map, slice or array type

#### Scenario: Two named types that refer to each other
- **WHEN** a schema is generated for a named slice of a named map whose values are that slice
- **THEN** generation fails with the recursive-type sentinel naming one of the two

#### Scenario: One named slice used twice
- **WHEN** a schema is generated for a struct with two fields of the same named slice of strings
- **THEN** generation succeeds

### Requirement: Declared constraints are kept

A generated schema SHALL keep every constraint the type declares through `jsonschema` struct tags, length, range, pattern and format included, even where a provider drops that keyword or value on the wire, so validating an answer enforces it.

#### Scenario: Length limit kept
- **WHEN** a field is tagged `jsonschema:"maxLength=80"`
- **THEN** the generated schema carries `maxLength: 80` on that property

### Requirement: Schemas from proto messages follow the same rules

A schema generated from a proto message SHALL be closed, fully inlined and offer no enum zero value. Every field SHALL be required. A field with presence (an `optional` scalar, a message, a oneof member) SHALL also be nullable, unless protovalidate marks it required. The message's protovalidate constraints SHALL be kept. Given the proto files' source info, each field's comment SHALL become its description.

#### Scenario: Presence decides nullability
- **WHEN** a schema is generated for a message with an enum field, an `optional string` field, an `optional string` field protovalidate marks required, and a string field with a protovalidate `max_len`
- **THEN** the enum offers no `_UNSPECIFIED` value and isn't nullable, the first optional string is nullable, the required one isn't, the other string carries `maxLength`, and every field is required

#### Scenario: Oneof members are described as exclusive
- **WHEN** a schema is generated for a message with a oneof of `a` and `b`
- **THEN** both are nullable, and each description says to set at most one of `a` and `b` and leave the other null

#### Scenario: Comments become descriptions
- **WHEN** a schema is generated for a message with source info whose field carries a comment
- **THEN** that property's description is the comment

#### Scenario: Recursive message
- **WHEN** a schema is generated for a message that holds itself
- **THEN** generation fails with the open-object sentinel

### Requirement: Every call returns an independent schema

Each generation call SHALL return a schema no other call shares, so a caller can constrain it without affecting any other schema.

#### Scenario: Constraining one schema leaves another alone
- **WHEN** two schemas are generated for the same type and an enum is set on one of them
- **THEN** the other has no enum on that property

### Requirement: Runtime constraints

A caller SHALL be able to set enum values, replace a description and add a property at a path. A path is a list of property names that passes through array items and nullable wrappers. Enum values SHALL constrain an array's elements and a nullable property's non-null branch, keeping null allowed. An added property SHALL stay strict. An empty enum SHALL change nothing. A path that doesn't resolve SHALL fail with an exported sentinel.

#### Scenario: Enum on an array property
- **WHEN** enum values are set on a property holding a list of strings
- **THEN** each element is constrained to those values

#### Scenario: Enum on a nullable property
- **WHEN** enum values are set on an optional string property
- **THEN** the string is constrained to those values and null is still accepted

#### Scenario: Empty enum
- **WHEN** an empty set of values is set on a property
- **THEN** the property is unconstrained, as before

#### Scenario: Unknown path
- **WHEN** enum values are set on a path that names no property
- **THEN** it fails with the unknown-path sentinel and the schema is unchanged

### Requirement: Published fragments are made strict

A JSON schema fragment published elsewhere SHALL be convertible to a strict copy under the same rules: closed, all-required, and a property the fragment left optional made nullable. Open objects SHALL be refused as for generated schemas. The strict copy SHALL be the full schema the caller cuts the wire form from and validates answers against. The original SHALL be left unmodified.

#### Scenario: Optional property in a fragment
- **WHEN** a fragment's object requires `a` and not `b`
- **THEN** the strict copy requires both, `b` accepts null, the copy is closed, and the original still requires only `a`

#### Scenario: Null answer for an optional property
- **WHEN** an answer gives `"b": null` and is validated against the strict copy
- **THEN** validation passes

### Requirement: Wire forms per provider

A schema with an object root SHALL convert to one provider's wire form, as JSON in the schema's property order, leaving the schema unmodified:
- `openai`: string length, `pattern`, `uniqueItems`, property counts and `default` removed;
- `anthropic`: numeric range, string length, array size, `uniqueItems` and property counts removed;
- both: unsupported `format` values, unneeded annotations and `x-` extensions removed, `oneOf` renamed `anyOf`.

A keyword that shapes the answer is never dropped.

#### Scenario: Anthropic wire form
- **WHEN** a schema with `maxLength`, `minimum` and a `oneOf` is converted for anthropic
- **THEN** the result has no `maxLength` or `minimum`, its `oneOf` is an `anyOf`, and the original schema is unchanged

#### Scenario: OpenAI wire form
- **WHEN** the same schema is converted for openai
- **THEN** the result has no `maxLength`, keeps `minimum`, and its `oneOf` is an `anyOf`

#### Scenario: Unsupported formats dropped
- **WHEN** a schema generated from a proto message with an `int64` field is converted for each provider
- **THEN** neither wire form carries `format: int64`, while a `date-time` format stays

#### Scenario: Property order kept
- **WHEN** a schema whose properties are declared `reasoning`, then `answer`, generated from a type or made strict from a fragment, is converted for either provider
- **THEN** the wire form lists `reasoning` before `answer`, the same on every call

### Requirement: Removed constraints stay visible to the model

When a wire form removes a limit or a format from a property, it SHALL append it to that property's description in words, so the model still sees the limit it is no longer made to enforce. For a nullable property the description and the limits SHALL both sit on the non-null branch.

#### Scenario: Length limit described
- **WHEN** a property with `maxLength: 80` and the description `Short summary.` is converted for either provider
- **THEN** its wire description is `Short summary.` followed by a sentence saying it is at most 80 characters long

#### Scenario: Nullable property described
- **WHEN** an optional property with `maxLength: 80` and a description is converted for either provider
- **THEN** the non-null branch carries the description with the length sentence appended, and the null branch carries none

### Requirement: Wire conversion failures are explicit

Converting a schema SHALL fail with an error matching an exported sentinel, naming the cause and path, when:
- the provider is unknown, or the root isn't an object;
- the schema holds any keyword outside the allowlist of structure, annotation, removable-limit and `format` keywords, such as `allOf`, `not` or `if`;
- a node holds `oneOf` beside `anyOf`, on either provider;
- for `anthropic`, a node holds `anyOf` beside `type` or `properties`.

#### Scenario: Unknown provider
- **WHEN** a schema is converted for `gemini`
- **THEN** it fails with the unknown-provider sentinel

#### Scenario: oneOf beside anyOf
- **WHEN** a node holding both `oneOf` and `anyOf` is converted for anthropic
- **THEN** it fails with the matching sentinel, naming the node's path

#### Scenario: Shaping keyword refused
- **WHEN** a fragment whose `allOf` carries its properties is converted for either provider
- **THEN** it fails with the unsupported-keyword sentinel, naming the `allOf`'s path

### Requirement: Answers are validated against the full schema

An answer SHALL be validated against the full schema, including keywords and formats the wire form dropped. An answer that fits SHALL pass. One that doesn't SHALL fail with an error matching an exported type that lists every violation once. Each violation SHALL give its RFC 6901 JSON Pointer, with `""` for the root, and a message a caller can send back to the model. An answer that isn't JSON SHALL fail the same way, as one violation at the root.

#### Scenario: Stripped constraint enforced
- **WHEN** an answer's optional string is longer than its `maxLength`, a keyword the openai wire form dropped
- **THEN** validation fails with exactly one violation, at that property's pointer, about the length and not about null

#### Scenario: Format enforced
- **WHEN** a `date-time` property holds `yesterday`
- **THEN** validation fails with a violation at that property's pointer

#### Scenario: Several violations at once
- **WHEN** an answer misses a required property and carries an unknown one
- **THEN** the error lists both violations

#### Scenario: Not JSON
- **WHEN** the answer is `I can't help with that`
- **THEN** validation fails with one violation at `""` saying the answer isn't valid JSON

#### Scenario: Matching answer
- **WHEN** an answer fits every keyword of the schema
- **THEN** validation passes

### Requirement: A schema that won't compile is an error, not a bad answer

Validating against a schema the validator can't compile SHALL fail with an error matching an exported sentinel, distinct from the violation type, so a caller never sends a programming error back to the model as a retry.

#### Scenario: Broken schema
- **WHEN** an answer is validated against a schema whose `type` is `banana`
- **THEN** it fails with the invalid-schema sentinel and no violation list
