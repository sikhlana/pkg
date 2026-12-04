# httpvalidation Specification

## Purpose

Validates request values for an fx app's routers and plain net/http handlers: structs against their tags and the app's custom rules, proto messages against their constraints when plugged in, with failures rendered as a 422 problem that names each failing field as the client sent it.

## Requirements

### Requirement: Structs validate against their tags

A struct SHALL be checked against its `validate` tags with no wiring. A struct without `validate` tags, and a value that isn't a struct, SHALL pass. A `required` tag on a struct-typed field SHALL fail when the field holds its zero value.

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

### Requirement: Validators run in a fixed order

Validation SHALL run the built-in struct validator first, then each plugged-in validator, and SHALL report the first failure, without running the validators after it. A nil validator SHALL be left out.

#### Scenario: The struct validator first
- **WHEN** a value fails both the built-in struct validator and a plugged-in validator
- **THEN** the failure reported is the struct validator's

#### Scenario: A plugged-in validator
- **WHEN** a value passes the struct validator and fails a plugged-in validator
- **THEN** the failure reported is the plugged-in validator's

### Requirement: A failure renders as a 422 problem

A validation failure SHALL render as a problem with status 422, code `validation_failed`, and an `errors` member listing one entry per failing rule. The problem SHALL carry no detail of its own.

#### Scenario: Two failing fields
- **WHEN** a struct with two fields failing their tags is validated and the failure is written as a problem
- **THEN** the response is 422 with code `validation_failed` and an `errors` member with two entries

### Requirement: A validator's own fault isn't the client's

An error from a validator that isn't a validation failure, such as a constraint that can't be evaluated, SHALL reach the caller unchanged, so it renders as a 500, not a 422.

#### Scenario: A broken constraint
- **WHEN** a plugged-in validator fails because a constraint can't be evaluated
- **THEN** the error isn't a validation failure, and renders as a 500 problem

### Requirement: Entries name the rule, its parameter and its message

Each entry SHALL carry `rule`, the failing rule's name, and `param`, the rule's parameter when it has one. It SHALL carry `message` only when the validator supplies one. A struct field's entry SHALL carry no message, and SHALL never reveal Go type names.

#### Scenario: A rule with a parameter
- **WHEN** a struct field tagged `validate:"gte=1"` holds 0 and is validated
- **THEN** its entry has rule `gte`, param `1`, and no message

#### Scenario: A rule without a parameter
- **WHEN** a struct field tagged `validate:"required"` is empty and is validated
- **THEN** its entry has rule `required` and no param

### Requirement: Struct fields are named by their binding tag

A struct field's entry SHALL name it by the first of its `json`, `param`, `query`, `form` and `header` tags, and by its Go name with none, and SHALL carry `in`: `body` for `json` or no tag, `path` for `param`, and `query`, `form` or `header` for the others.

#### Scenario: A path parameter
- **WHEN** a field tagged `param:"store_id" validate:"required"` is empty and is validated
- **THEN** its entry has field `store_id` and in `path`

#### Scenario: A query value
- **WHEN** a field tagged `query:"limit" validate:"lte=100"` holds 500 and is validated
- **THEN** its entry has field `limit` and in `query`

#### Scenario: Two binding tags
- **WHEN** a field tagged `json:"limit" query:"limit_q" validate:"lte=100"` fails
- **THEN** its entry has field `limit` and in `body`

#### Scenario: No binding tag
- **WHEN** a field `Name` with only `validate:"required"` is empty and is validated
- **THEN** its entry has field `Name` and in `body`

### Requirement: Nested fields are named by their full path

A nested field's entry SHALL name it by its full path from the validated value, each segment named by its binding tag, with a list index as `[1]` and a map key unquoted as `[env]`, and SHALL take `in` from the outermost field that isn't an untagged embedded struct. The Go type name of the validated value SHALL NOT appear.

#### Scenario: A field in a list element
- **WHEN** a struct whose field `items` (tagged `json:"items" validate:"dive"`) holds two elements, the second with `qty` (tagged `json:"qty" validate:"gte=1"`) at 0, is validated
- **THEN** its entry has field `items[1].qty` and in `body`

#### Scenario: A map entry
- **WHEN** a struct whose field `labels` (tagged `json:"labels" validate:"dive,max=8"`) maps `env` to a value longer than 8 characters is validated
- **THEN** its entry has field `labels[env]`

#### Scenario: A field of an embedded struct
- **WHEN** a struct embedding an untagged struct whose field `id` (tagged `param:"id" validate:"required"`) is empty is validated
- **THEN** its entry has field `id` and in `path`, without the embedded struct's name

### Requirement: Rules on the whole value name no field

An entry for a rule checking the value as a whole, rather than one field, SHALL leave out `field`, and SHALL carry `in`, `rule`, and `param` and `message` when they apply.

#### Scenario: A struct-level rule
- **WHEN** a struct-level rule reports a failure without naming a field
- **THEN** its entry has no field, and carries in and rule

### Requirement: Custom rules plug in once for the whole app

A custom field rule, a tag with a check, and a custom struct-level rule, a type with a check, SHALL be usable by every validation in the app once provided, without naming a server. Two rules for the same tag, or two struct-level rules for the same type, a pointer counting as its element type, SHALL fail the build. A rule with an empty or reserved tag, a tag containing a character go-playground reserves (such as `,` or `|`), or no check SHALL fail the build, not crash it.

#### Scenario: A custom field rule
- **WHEN** an app provides a rule for tag `sku`, and a struct field tagged `validate:"sku"` fails its check
- **THEN** validation fails with an entry for that field and rule `sku`

#### Scenario: A custom struct-level rule
- **WHEN** an app provides a struct-level rule for a type, and a value of that type fails it
- **THEN** validation fails with the entries the rule reports

#### Scenario: A duplicate tag
- **WHEN** an app provides two rules for tag `sku`
- **THEN** the build fails with an error naming the tag

#### Scenario: A duplicate struct-level rule through a pointer
- **WHEN** an app provides a struct-level rule for a type and another for a pointer to that type
- **THEN** the build fails with an error naming the type

#### Scenario: A reserved tag
- **WHEN** an app provides a rule for tag `required`
- **THEN** the build fails with an error naming the tag, and nothing panics

### Requirement: Nil pointer fields fail custom rules as they fail built-in ones

A nil pointer field tagged with a custom rule's tag SHALL fail with that tag without running the rule, as it does with a built-in tag, unless an earlier `omitnil` or `omitempty` skips it.

#### Scenario: A field rule and a nil pointer
- **WHEN** a struct's nil pointer field is tagged with a custom rule's tag and validated
- **THEN** the rule doesn't run, and validation fails with an entry for that field and the rule's tag

#### Scenario: An optional pointer field
- **WHEN** a struct's nil pointer field is tagged `omitnil` followed by a custom rule's tag and validated
- **THEN** the rule doesn't run, and the field passes

### Requirement: Rules see the request's context when given one

A custom rule SHALL receive the context validation was given, so a rule can read request-scoped values.

#### Scenario: A rule reading the context
- **WHEN** a value is validated with a context carrying a tenant, by a custom rule that fails for any other tenant
- **THEN** the rule sees that tenant

### Requirement: Proto messages validate against their constraints when plugged in

When the protobuf validator is plugged in, a proto message SHALL be checked against its protovalidate constraints, and a value that isn't a proto message SHALL pass it. Without it, a proto message's constraints SHALL NOT be checked.

#### Scenario: A violated constraint
- **WHEN** the protobuf validator is plugged in and a message whose `tenant_id` field must be at least 3 characters holds "ab"
- **THEN** validation fails, with an entry for that field

#### Scenario: Not plugged in
- **WHEN** the protobuf validator isn't plugged in and that same message is validated
- **THEN** validation passes

### Requirement: Proto fields are named by their JSON names

A proto field's entry SHALL name it by its full path, each field segment named by its proto3 JSON name and each oneof by its proto name, with list and map elements subscripted as struct fields' are, a list index as `[1]` and a map key unquoted as `[env]`, and SHALL carry `in` `body`. An entry for a message-level rule SHALL leave out `field`.

#### Scenario: A field with a computed JSON name
- **WHEN** a message's field `tenant_id` violates a constraint
- **THEN** its entry has field `tenantId` and in `body`

#### Scenario: A nested field
- **WHEN** the `qty` field of the second element of a message's repeated field `line_items` violates a constraint
- **THEN** its entry has field `lineItems[1].qty`

#### Scenario: A map entry
- **WHEN** the value for key `env` in a message's map field `labels` violates a constraint
- **THEN** its entry has field `labels[env]`, without quotes

#### Scenario: A required oneof
- **WHEN** a message's required oneof `contact` has no member set
- **THEN** its entry has field `contact`

#### Scenario: A message-level rule
- **WHEN** a message-level rule comparing two fields fails
- **THEN** its entry has no field

### Requirement: Proto entries carry the constraint's message and value

A proto field's entry SHALL carry `rule`, the constraint's rule id, and `message`, the constraint's message. It SHALL carry `param`, the constraint's value, when that value is a single scalar, and SHALL leave it out otherwise. A flag constraint, whose `true` only switches the rule on, SHALL carry no `param`; `bool.const`'s bool is its parameter.

#### Scenario: A standard constraint
- **WHEN** a field with `string.min_len = 3` holds "ab"
- **THEN** its entry has rule `string.min_len`, param `3` and a message

#### Scenario: A custom expression
- **WHEN** a field's custom expression constraint fails
- **THEN** its entry has the expression's id as rule, its message, and no param

#### Scenario: A flag constraint
- **WHEN** a field with `required = true` is unset
- **THEN** its entry has rule `required` and no param
