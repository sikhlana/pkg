# protoschema Specification

## Purpose

Builds JSON Schemas from protobuf message descriptors, in the shape protojson writes and carrying the message's protovalidate rules, so every schema view of a boundary message (an OpenAPI body, a tool's input) comes from the proto itself.

## Requirements

### Requirement: Properties use proto3 JSON names in field order
A message's schema SHALL be an object whose properties are named by each field's proto3 JSON name (lowerCamelCase), listed in the message's field declaration order. A oneof's members SHALL appear as ordinary properties, none of them required by the oneof.

#### Scenario: JSON names and order
- **GIVEN** a message declaring `page_url` then `site_id`
- **WHEN** a consumer builds its schema
- **THEN** the properties are `pageUrl` then `siteId`, in that order

#### Scenario: Empty message
- **WHEN** a consumer builds the schema of a message with no fields
- **THEN** it gets an object schema with no properties

### Requirement: Scalar fields take protojson's types
Each scalar field's schema SHALL match how protojson writes it:
- `bool` is a boolean;
- `string` is a string, and `bytes` a string with format `byte`;
- `int32`, `sint32` and `sfixed32` are integers with format `int32`;
- `uint32` and `fixed32` are integers with format `int64`;
- every 64-bit integer kind is a string with format `int64`;
- `float` and `double` are numbers with formats `float` and `double`.

#### Scenario: 64-bit integers are strings
- **WHEN** a consumer builds the schema of a message with an `int64` and a `uint64` field
- **THEN** both properties are strings with format `int64`

#### Scenario: Unsigned 32-bit widens its format
- **WHEN** a consumer builds the schema of a message with a `uint32` field
- **THEN** the property is an integer with format `int64`

### Requirement: Enums are their value names
An enum field's schema SHALL be a string listing the enum's full value names in declaration order, the zero value's included, since protojson writes it. When the builder is asked to omit the zero value, it SHALL be left out.

#### Scenario: Zero listed by default
- **WHEN** a consumer builds the schema of a message with an enum field
- **THEN** the property's enum lists every value name, the zero value's first

#### Scenario: Zero omitted on request
- **WHEN** a consumer builds it with the zero value omitted
- **THEN** the property's enum lists every value name except the zero value's

### Requirement: Repeated and map fields nest their values
A repeated field's schema SHALL be an array whose items are the element's schema. A map field's schema SHALL be an object whose additional properties are the value's schema.

#### Scenario: Repeated and map
- **WHEN** a consumer builds the schema of a message with a `repeated string` field and a `map<string, int32>` field
- **THEN** the first is an array of strings and the second an object whose additional properties are integers with format `int32`

### Requirement: Well-known types take their protojson shape
A field of a well-known type protojson encodes specially SHALL take protojson's shape for it, never the message's own fields:
- `Timestamp` is a string with format `date-time`;
- `Duration` and `FieldMask` are strings;
- each of the nine wrapper types is its wrapped scalar's schema, as above;
- `ListValue` is an array;
- `Value` is an unconstrained schema, since it holds any JSON value;
- `Struct` and `Any` are open objects;
- `NullValue` is null.

#### Scenario: Timestamp
- **WHEN** a consumer builds the schema of a message with a `google.protobuf.Timestamp` field
- **THEN** the property is a string with format `date-time`

#### Scenario: Value accepts any JSON
- **WHEN** a consumer builds the schema of a message with a `google.protobuf.Value` field
- **THEN** the property's schema has no type and no other constraint

#### Scenario: Wrapper type
- **WHEN** a consumer builds the schema of a message with a `google.protobuf.Int64Value` field
- **THEN** the property is a string with format `int64`

#### Scenario: NullValue is null
- **WHEN** a consumer builds the schema of a message with a `google.protobuf.NullValue` field, singular or a oneof member, with or without the enum zero value omitted
- **THEN** the property's schema has type `null`

#### Scenario: Well-known type built as the root
- **WHEN** a consumer builds the schema of a well-known type itself, such as `google.protobuf.Timestamp` or `google.protobuf.Struct`, with or without a reference prefix and with objects closed
- **THEN** it gets that type's protojson shape, as a field of that type would
- **AND** no definition is added and the schema isn't closed

### Requirement: Other google.protobuf messages are ordinary messages
A `google.protobuf` message outside the set protojson encodes specially SHALL be built from its fields like any other message, as a field or as the root, with objects closed, comments and references applying to it as usual.

#### Scenario: Other google.protobuf messages are ordinary
- **WHEN** a consumer builds the schema of a message with a `google.protobuf.SourceContext` field
- **THEN** the property is an object schema with a `fileName` property

### Requirement: Required follows a narrow set of protovalidate rules
A field whose rules are ignored always SHALL NOT be listed as required. Any other field SHALL be listed as required exactly when it's marked `required`, or when it has no presence, its rules aren't ignored at the zero value, and it has a positive string minimum length, repeated minimum item count or map minimum pair count. Other rules that reject a zero value don't make a field required.

#### Scenario: Marked required
- **WHEN** a consumer builds the schema of a message whose `name` field is marked `required`
- **THEN** `name` is in the schema's required list

#### Scenario: Non-empty without presence
- **WHEN** a field without presence has a string minimum length of 1
- **THEN** it's in the required list

#### Scenario: Presence or ignore-if-zero keeps it optional
- **WHEN** a field with a string minimum length of 1 is declared `optional`, or its rules are ignored at the zero value
- **THEN** it isn't in the required list

#### Scenario: Ignored always
- **WHEN** a field marked `required` has its rules ignored always
- **THEN** it isn't in the required list

#### Scenario: Other zero-rejecting rules
- **WHEN** a field without presence has only `int32.gt: 0`, or only `string.len: 5`
- **THEN** it isn't in the required list

### Requirement: String rules become length and pattern constraints
A string field's schema, or for a repeated string field each item's schema, SHALL carry its protovalidate minimum length, maximum length and pattern, the pattern copied as written. Rules ignored always SHALL carry nothing. Rules ignored at the zero value SHALL still be carried, so the schema rejects a zero value the server accepts.

#### Scenario: String rules
- **WHEN** a string field has a minimum length of 1, a maximum length of 64 and a pattern
- **THEN** its schema has `minLength: 1`, `maxLength: 64` and that pattern

#### Scenario: Repeated item rules
- **WHEN** a `repeated string` field's item rules set a maximum length of 10
- **THEN** the array's item schema has `maxLength: 10`

#### Scenario: Ignored always carries nothing
- **WHEN** a string field with a minimum length of 1 has its rules ignored always
- **THEN** its schema has no `minLength`

#### Scenario: Ignored at zero is still carried
- **WHEN** a string field with a minimum length of 1 has its rules ignored at the zero value
- **THEN** its schema has `minLength: 1`, though the server accepts `""`

### Requirement: Integer rules become inclusive bounds
A field's `int32`, `int64` and `uint32` rules SHALL become `minimum` and `maximum`, an exclusive bound written as its inclusive neighbour. A lower bound above the upper (protovalidate's outside-the-range form) SHALL carry neither, as SHALL rules ignored always. On a 64-bit field the bounds are documentation only, on its string schema.

#### Scenario: Exclusive bound
- **WHEN** an `int32` field has `gt: 0` and `lt: 100`
- **THEN** its schema has `minimum: 1` and `maximum: 99`

#### Scenario: Outside-the-range form
- **WHEN** an `int32` field has `gt: 10` and `lt: 5`
- **THEN** its schema has neither `minimum` nor `maximum`

#### Scenario: 64-bit bound on a string schema
- **WHEN** an `int64` field has `lte: 10`
- **THEN** its schema is a string with format `int64` and `maximum: 10`

### Requirement: Unsupported protovalidate rules are left out
The schema SHALL NOT express any protovalidate rule beyond required, string minimum and maximum length and pattern, and `int32`, `int64` and `uint32` bounds. Leaving a rule out SHALL NOT fail the build. Proto2 `required` and editions `LEGACY_REQUIRED` field presence SHALL NOT make a field required either.

#### Scenario: Rules with no counterpart
- **GIVEN** a message using any of these rules:
  - oneof exclusivity, or a required oneof;
  - bounds on `uint64`, `sint32`, `sint64`, `fixed32`, `fixed64`, `sfixed32`, `sfixed64`, `float` or `double` fields;
  - any other string rule: `len`, `min_bytes`, `max_bytes`, `prefix`, `suffix`, `contains`, `not_contains`, `in`, `not_in`, `const`, or a format such as `email` or `uuid`;
  - numeric `const`, `in` and `not_in` on any kind;
  - any rule that rejects a zero value, beyond the required cases above;
  - `bytes` rules;
  - `enum.in`, `enum.not_in` or `enum.defined_only`;
  - repeated item counts, beyond their effect on required;
  - map key and value rules;
  - message-level or CEL rules;
  - proto2 `required` or editions `LEGACY_REQUIRED` field presence, although protojson rejects input that omits such a field
- **WHEN** a consumer builds its schema
- **THEN** building succeeds, and the schema carries no keyword for those rules

### Requirement: Nested messages are inlined by default
Without a reference prefix, a field of message type SHALL carry the nested message's full schema in place. A message reached again while it's being inlined SHALL become an open object, so a recursive message ends rather than looping.

#### Scenario: Inline nesting
- **WHEN** a consumer builds, without a prefix, the schema of a message with a field of another message type
- **THEN** that property is the other message's object schema

#### Scenario: Cycle ends in an open object
- **WHEN** a message has a field of its own type
- **THEN** that property is an object schema with no properties

### Requirement: Nested messages can be emitted as references
With a reference prefix, the built message and every message it reaches SHALL become a `$ref` to the prefix followed by the message's full proto name. The builder SHALL collect each referenced message's schema once, keyed by full name, across every message it builds, and recursive messages SHALL resolve through their references.

#### Scenario: Reference output
- **GIVEN** the prefix `#/components/schemas/`
- **WHEN** a consumer builds the schema of `acme.v1.Site`
- **THEN** it gets `{"$ref": "#/components/schemas/acme.v1.Site"}`
- **AND** the builder's definitions hold `acme.v1.Site`'s object schema

#### Scenario: Shared message collected once
- **WHEN** a consumer builds two messages that both reference `acme.v1.Address` with one builder
- **THEN** the definitions hold `acme.v1.Address` once

### Requirement: Objects can be closed
When asked to close objects, the builder SHALL set `additionalProperties: false` on every message object it emits, inline or in its definitions. It SHALL NOT close map fields, well-known open objects, or the open object that ends an inline cycle, which stands in for nested data.

#### Scenario: Closed message
- **WHEN** a consumer builds a message's schema with objects closed
- **THEN** the message's object and every nested message object have `additionalProperties: false`
- **AND** a map field still accepts its value schema as additional properties

#### Scenario: Inline cycle stays open
- **WHEN** a consumer builds, without a prefix and with objects closed, a message with a field of its own type
- **THEN** that property is an object with no properties and no `additionalProperties: false`

### Requirement: Leading comments become descriptions
Given a descriptor set with source info, a property SHALL take its field's leading `.proto` comment as `description`, on the property itself (an array, a map, or beside a `$ref`). Only definitions and the built object SHALL take their message's comment; an inlined nested object never does. Lookup is by full name; each line drops one leading space, the text is trimmed, line breaks kept. Other comments SHALL be ignored.

#### Scenario: Field comment
- **GIVEN** a descriptor set in which `acme.v1.Site.host` has the leading comment `// The site's public hostname.`
- **WHEN** a consumer builds `acme.v1.Site`'s schema with that set
- **THEN** the `host` property's `description` is `The site's public hostname.`

#### Scenario: Message comment in definitions
- **GIVEN** `acme.v1.Address` has a two-line leading comment
- **WHEN** a consumer builds a message referencing it with a reference prefix and that set
- **THEN** `acme.v1.Address`'s definition has both lines as its `description`, joined by a line break

#### Scenario: Field comment beside a reference
- **WHEN** a field of type `acme.v1.Address` has a leading comment and the builder has a reference prefix
- **THEN** the property holds the `$ref` and the field's comment as its `description`

#### Scenario: Field comment wins on an inlined message
- **GIVEN** `acme.v1.Address` and the field `acme.v1.Site.address` both have leading comments
- **WHEN** a consumer builds `acme.v1.Site` without a prefix
- **THEN** the `address` property's `description` is the field's comment
- **AND** the built `acme.v1.Site` object's `description` is `acme.v1.Site`'s comment

#### Scenario: Inlined field without a comment
- **GIVEN** `acme.v1.Address` has a leading comment and the field `acme.v1.Site.address` has none
- **WHEN** a consumer builds `acme.v1.Site` without a prefix
- **THEN** the `address` property has no `description`

#### Scenario: Repeated message field
- **WHEN** a `repeated acme.v1.Address` field has a leading comment
- **THEN** the array schema has the field's comment as its `description`, and its items don't

#### Scenario: Other comments ignored
- **WHEN** a field has only a trailing comment, or a comment separated from it by a blank line, or an enum value has a comment
- **THEN** its property has no `description`

#### Scenario: No set or unknown name
- **WHEN** a consumer builds without a descriptor set, or with one that doesn't hold the message, or one built without source info
- **THEN** the schema has no `description` anywhere and is otherwise the same

### Requirement: A builder serves one document at a time
A builder SHALL NOT be used from several goroutines at once, since it accumulates definitions. Builders SHALL NOT share mutable state, so separate builders MAY be used concurrently.

#### Scenario: Separate builders
- **WHEN** two goroutines each build schemas with their own builder
- **THEN** each gets the same schemas it would alone, and the race detector reports nothing
