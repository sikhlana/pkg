## ADDED Requirements

### Requirement: Every validator that supports a value runs

Validation SHALL run every validator that supports the value, and only those. A value no validator supports SHALL pass. A nil validator, or a nil pointer behind one, SHALL be left out.

#### Scenario: Two validators own one value
- **WHEN** the core and protobuf modules are listed, an app provides a struct-level rule for a proto message type, and a message of that type fails both the rule and a protovalidate constraint
- **THEN** the failure holds the rule's entries and the constraint's entries

#### Scenario: Nothing listed
- **WHEN** no validator is plugged in, and a struct with a field failing `validate:"required"` is validated
- **THEN** validation passes

### Requirement: Failures merge in field order

When several validators fail one value, their entries SHALL merge into one failure, sorted by field path, entries without a field first, then by rule, so the failure is the same whatever order the validators were registered in.

#### Scenario: The same failure every start
- **WHEN** a value fails a struct tag on `name` and a plugged-in validator's check on `id`
- **THEN** the failure lists the `id` entry, then the `name` entry, on every start of the app

### Requirement: The struct validator owns tagged structs

The struct validator SHALL support a struct, or a pointer to one, when it or any type it reaches through fields, pointers, slices, arrays or maps carries a `validate` tag or has a struct-level rule, or when such a field's type is an interface, and SHALL support nothing else. A field tagged `protobuf_oneof`, a proto oneof, SHALL NOT count as reaching, so proto messages still skip the struct validator.

#### Scenario: A proto message skips the struct validator
- **WHEN** the core and protobuf modules are listed and a proto message with no struct-level rule is validated
- **THEN** only the protobuf validator runs on it

#### Scenario: Tags on a nested struct
- **WHEN** a struct without `validate` tags whose field holds a struct with a field tagged `validate:"required"`, left empty, is validated
- **THEN** validation fails, with an entry for that nested field

#### Scenario: A struct held in an interface field
- **WHEN** a struct without `validate` tags whose interface-typed field holds a struct, or a pointer to one, with a field tagged `validate:"required"`, left empty, is validated
- **THEN** validation fails, with an entry for that nested field

## MODIFIED Requirements

### Requirement: Structs validate against their tags

When the core module is listed, a struct SHALL be checked against its `validate` tags. A struct without `validate` tags, and a value that isn't a struct, SHALL pass. A `required` tag on a struct-typed field SHALL fail when the field holds its zero value.

#### Scenario: A missing required field
- **WHEN** a struct whose field `name` is tagged `validate:"required"` is validated with that field empty
- **THEN** validation fails, with an entry for `name` and rule `required`

#### Scenario: A struct without tags
- **WHEN** a struct with no `validate` tags is validated
- **THEN** validation passes

#### Scenario: Not a struct
- **WHEN** a map is validated
- **THEN** validation passes

#### Scenario: A required struct field
- **WHEN** a struct whose struct-typed field is tagged `validate:"required"` is validated with that field at its zero value
- **THEN** validation fails, with an entry for that field and rule `required`

### Requirement: A validator's own fault isn't the client's

An error from a validator that isn't a validation failure, such as a constraint that can't be evaluated, SHALL reach the caller unchanged, so it renders as a 500, not a 422, even when another validator reported a validation failure for the same value.

#### Scenario: A broken constraint
- **WHEN** a plugged-in validator fails because a constraint can't be evaluated
- **THEN** the error isn't a validation failure, and renders as a 500 problem

#### Scenario: A fault beside a failure
- **WHEN** a value fails a struct tag and a plugged-in validator fails because a constraint can't be evaluated
- **THEN** the error returned is the plugged-in validator's fault, rendering as a 500 problem

### Requirement: Proto messages validate against their constraints when plugged in

When the protobuf validator is plugged in, a proto message SHALL be checked against its protovalidate constraints, and the protobuf validator SHALL support nothing but proto messages. Without it, a proto message's constraints SHALL NOT be checked, and validation SHALL report nothing about them.

#### Scenario: A violated constraint
- **WHEN** the protobuf validator is plugged in and a message whose `tenant_id` field must be at least 3 characters holds "ab"
- **THEN** validation fails, with an entry for that field

#### Scenario: Not plugged in
- **WHEN** the protobuf validator isn't plugged in and that same message is validated
- **THEN** validation passes

## REMOVED Requirements

### Requirement: Validators run in a fixed order
**Reason**: dig shuffles the validator group, so a "first failure" depended on registration order once two validators owned a value.
**Migration**: See "Every validator that supports a value runs" and "Failures merge in field order". A caller that relied on seeing only the struct validator's failure now sees every validator's entries in one failure.
