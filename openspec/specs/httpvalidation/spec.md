# httpvalidation Specification

## Purpose

Validates request values for an fx app's routers and plain net/http handlers: structs against their tags and the app's custom rules, proto messages against their constraints when plugged in, with failures rendered as a 422 problem that names each failing field as the client sent it.

## Requirements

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

### Requirement: A failure renders as a 422 problem

A validation failure SHALL render as a problem with status 422, code `validation_failed`, and an `errors` member listing one entry per failing rule. The problem SHALL carry no detail of its own.

#### Scenario: Two failing fields
- **WHEN** a struct with two fields failing their tags is validated and the failure is written as a problem
- **THEN** the response is 422 with code `validation_failed` and an `errors` member with two entries

### Requirement: A validator's own fault isn't the client's

An error from a validator that isn't a validation failure, such as a constraint that can't be evaluated, SHALL reach the caller unchanged, so it renders as a 500, not a 422, even when another validator reported a validation failure for the same value.

#### Scenario: A broken constraint
- **WHEN** a plugged-in validator fails because a constraint can't be evaluated
- **THEN** the error isn't a validation failure, and renders as a 500 problem

#### Scenario: A fault beside a failure
- **WHEN** a value fails a struct tag and a plugged-in validator fails because a constraint can't be evaluated
- **THEN** the error returned is the plugged-in validator's fault, rendering as a 500 problem

### Requirement: Entries name the rule and its parameter

Each entry SHALL carry `rule`, the failing rule's name, and `param`, the rule's parameter when it has one. No entry SHALL carry a message, whichever validator reported it: a client translates the rule and its parameter itself. A struct field's entry SHALL never reveal Go type names.

#### Scenario: A rule with a parameter
- **WHEN** a struct field tagged `validate:"gte=1"` holds 0 and is validated
- **THEN** its entry has rule `gte`, param `1`, and no message

#### Scenario: A rule without a parameter
- **WHEN** a struct field tagged `validate:"required"` is empty and is validated
- **THEN** its entry has rule `required` and no param

### Requirement: Struct fields are named by their binding tag

A struct field's entry SHALL name it, as its path's segment, by the first of its `json`, `param`, `query`, `form` and `header` tags, and by its Go name with none, and SHALL carry `in`: `body` for `json` or no tag, `path` for `param`, and `query`, `form` or `header` for the others.

#### Scenario: A path parameter
- **WHEN** a field tagged `param:"store_id" validate:"required"` is empty and is validated
- **THEN** its entry has path `["store_id"]` and in `path`

#### Scenario: A query value
- **WHEN** a field tagged `query:"limit" validate:"lte=100"` holds 500 and is validated
- **THEN** its entry has path `["limit"]` and in `query`

#### Scenario: Two binding tags
- **WHEN** a field tagged `json:"limit" query:"limit_q" validate:"lte=100"` fails
- **THEN** its entry has path `["limit"]` and in `body`

#### Scenario: No binding tag
- **WHEN** a field `Name` with only `validate:"required"` is empty and is validated
- **THEN** its entry has path `["Name"]` and in `body`

### Requirement: Nested fields are named by their full path

A nested field's entry SHALL name it by its full path from the validated value, as an array of segments: each field by its binding tag as a string, each list or array index as a number, and each map key as a string, whatever the map's key type. It SHALL take `in` from the outermost field that isn't an untagged embedded struct. The Go type name of the validated value SHALL NOT appear.

#### Scenario: A field in a list element
- **WHEN** a struct whose field `items` (tagged `json:"items" validate:"dive"`) holds two elements, the second with `qty` (tagged `json:"qty" validate:"gte=1"`) at 0, is validated
- **THEN** its entry has path `["items", 1, "qty"]` and in `body`

#### Scenario: A map entry
- **WHEN** a struct whose field `labels` (tagged `json:"labels" validate:"dive,max=8"`) maps `env` to a value longer than 8 characters is validated
- **THEN** its entry has path `["labels", "env"]`

#### Scenario: A map key holding dots
- **WHEN** that same struct maps `app.kubernetes.io/name` to a value longer than 8 characters
- **THEN** its entry has path `["labels", "app.kubernetes.io/name"]`, the key one segment

#### Scenario: An integer map key
- **WHEN** a struct whose field `slots` (tagged `json:"slots" validate:"dive,max=8"`), a map keyed by int, maps 3 to a value longer than 8 characters is validated
- **THEN** its entry has path `["slots", "3"]`, the key a string

#### Scenario: A map key holding a bracket
- **WHEN** a struct whose field `labels` (tagged `json:"labels" validate:"dive,max=8"`) maps `a]b` to a value longer than 8 characters is validated
- **THEN** validation fails with an entry whose path is `["labels", "a]b"]`, not with a validator's own fault

#### Scenario: A field of an embedded struct
- **WHEN** a struct embedding an untagged struct whose field `id` (tagged `param:"id" validate:"required"`) is empty is validated
- **THEN** its entry has path `["id"]` and in `path`, without the embedded struct's name

### Requirement: Rules on the whole value name no field

An entry for a rule checking the value as a whole, rather than one field, SHALL leave out `path`, and SHALL carry `in`, `rule`, and `param` when it applies.

#### Scenario: A struct-level rule
- **WHEN** a struct-level rule reports a failure without naming a field
- **THEN** its entry has no path, and carries in and rule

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

When the protobuf validator is plugged in, a proto message SHALL be checked against its protovalidate constraints, and the protobuf validator SHALL support nothing but proto messages. Without it, a proto message's constraints SHALL NOT be checked, and validation SHALL report nothing about them.

#### Scenario: A violated constraint
- **WHEN** the protobuf validator is plugged in and a message whose `tenant_id` field must be at least 3 characters holds "ab"
- **THEN** validation fails, with an entry for that field

#### Scenario: Not plugged in
- **WHEN** the protobuf validator isn't plugged in and that same message is validated
- **THEN** validation passes

### Requirement: Proto fields are named by their JSON names

A proto field's entry SHALL name it by its full path, as an array of segments: each field by its proto3 JSON name and each oneof by its proto name, as strings, each list index as a number, and each map key as a string, whatever the map's key type. It SHALL carry `in` `body`. An entry for a message-level rule SHALL leave out `path`.

#### Scenario: A field with a computed JSON name
- **WHEN** a message's field `tenant_id` violates a constraint
- **THEN** its entry has path `["tenantId"]` and in `body`

#### Scenario: A nested field
- **WHEN** the `qty` field of the second element of a message's repeated field `line_items` violates a constraint
- **THEN** its entry has path `["lineItems", 1, "qty"]`

#### Scenario: A map entry
- **WHEN** the value for key `env` in a message's map field `labels` violates a constraint
- **THEN** its entry has path `["labels", "env"]`

#### Scenario: An integer map key
- **WHEN** the `qty` of the value for key 7 in a message's map field `by_number`, keyed by `int32`, violates a constraint
- **THEN** its entry has path `["byNumber", "7", "qty"]`, the key a string

#### Scenario: A required oneof
- **WHEN** a message's required oneof `contact` has no member set
- **THEN** its entry has path `["contact"]`

#### Scenario: A message-level rule
- **WHEN** a message-level rule comparing two fields fails
- **THEN** its entry has no path

### Requirement: Proto entries carry the constraint's rule and value

A proto field's entry SHALL carry `rule`, the constraint's rule id. It SHALL carry `param`, the constraint's value, when that value is a single scalar, and SHALL leave it out otherwise. A flag constraint, whose `true` only switches the rule on, SHALL carry no `param`; `bool.const`'s bool is its parameter. The constraint's message SHALL NOT reach the entry.

#### Scenario: A standard constraint
- **WHEN** a field with `string.min_len = 3` holds "ab"
- **THEN** its entry has rule `string.min_len`, param `3` and no message

#### Scenario: A custom expression
- **WHEN** a field's custom expression constraint fails
- **THEN** its entry has the expression's id as rule, no param and no message

#### Scenario: A flag constraint
- **WHEN** a field with `required = true` is unset
- **THEN** its entry has rule `required` and no param

### Requirement: Every validator that supports a value runs

Validation SHALL run every validator that supports the value, and only those. A value no validator supports SHALL pass. A nil validator, or a nil pointer behind one, SHALL be left out.

#### Scenario: Two validators own one value
- **WHEN** the core and protobuf modules are listed, an app provides a struct-level rule for a proto message type, and a message of that type fails both the rule and a protovalidate constraint
- **THEN** the failure holds the rule's entries and the constraint's entries

#### Scenario: Nothing listed
- **WHEN** no validator is plugged in, and a struct with a field failing `validate:"required"` is validated
- **THEN** validation passes

### Requirement: Failures merge in path order

When several validators fail one value, their entries SHALL merge into one failure, sorted by path segment by segment, so the failure is the same whatever order the validators were registered in. Entries without a path SHALL come first, a path SHALL come before the longer paths it begins, indices SHALL sort numerically and before names at the same position, names SHALL sort by their bytes, and entries with equal paths SHALL sort by rule, then `in`, then `param`.

#### Scenario: The same failure every start
- **WHEN** a value fails a struct tag on `name` and a plugged-in validator's check on `id`
- **THEN** the failure lists the `id` entry, then the `name` entry, on every start of the app

#### Scenario: Indices in numeric order
- **WHEN** a value's list `items` fails on its elements 2 and 10
- **THEN** the failure lists the entry with path `["items", 2, "qty"]` before the one with path `["items", 10, "qty"]`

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

### Requirement: The binding lookup agrees with validation entries
A module looking up a struct field's binding SHALL get exactly the name and location a validation entry for that field would carry under "Struct fields are named by their binding tag", the name being the entry's whole path, and SHALL be told when the field has no binding tag, so it can apply that requirement's fallback itself. The lookup and the entries SHALL follow one rule, so they can't disagree.

#### Scenario: Query field
- **WHEN** a module looks up a field tagged `query:"page,omitempty"`
- **THEN** it gets name `page` and location `query`, as a validation entry for that field carries

#### Scenario: First tag wins
- **WHEN** a module looks up a field tagged `json:"id" param:"siteId"`
- **THEN** it gets name `id` and location `body`, as a validation entry for that field carries

#### Scenario: No binding tag
- **WHEN** a module looks up a field tagged `json:"-"`, or with no binding tag
- **THEN** the lookup reports no binding

### Requirement: Paths read back as they were written

An entry's path SHALL encode as a JSON array of strings and non-negative integers, and decoding an encoded entry SHALL give back an equal path, each segment keeping its kind. Decoding a path segment that is neither a string nor a non-negative integer SHALL fail.

#### Scenario: A round trip
- **WHEN** an entry with path `["items", 1, "qty"]` is encoded and decoded
- **THEN** the decoded path is equal, with `1` an index and the others names

#### Scenario: A segment of another kind
- **WHEN** an entry whose path holds `true` or `-1` is decoded
- **THEN** decoding fails

### Requirement: Paths parse from dot or bracket text

A path SHALL parse from text in dot syntax, bracket syntax or a mix: dots split segments outside brackets, and a bracket holds one segment whose dots stay in it. A segment that is a canonical decimal fitting an int, with no sign and no leading zero but `0` itself, SHALL be an index, and any other a name. Text with an empty segment, or an unclosed or stray bracket, SHALL fail to parse with an error matching an exported sentinel and naming the text.

#### Scenario: Either syntax
- **WHEN** `items.0.qty` and `items[0].qty` are parsed
- **THEN** both give the path `["items", 0, "qty"]`

#### Scenario: A decimal that isn't canonical
- **WHEN** `codes.007` is parsed
- **THEN** it gives the path `["codes", "007"]`, the second segment a name

#### Scenario: A bracket holding dots
- **WHEN** `labels[app.kubernetes.io/name]` is parsed
- **THEN** it gives the path `["labels", "app.kubernetes.io/name"]`

#### Scenario: Malformed text
- **WHEN** `items..qty`, `items[0.qty` or `items]0` is parsed
- **THEN** parsing fails, naming the text

### Requirement: Structs holding self-referencing types validate

Deciding whether the struct validator supports a struct SHALL end whatever types its fields have, including one that contains itself, directly or through other types, pointers, slices, arrays or maps. Such a field SHALL NOT keep a `validate` tag elsewhere in the struct from being found.

#### Scenario: A map of itself beside a tagged field
- **WHEN** a struct with a field whose type is a named map of itself, and a later field tagged `validate:"required"`, left empty, is validated
- **THEN** validation fails, with an entry for the tagged field

#### Scenario: A slice or array of itself and no tags
- **WHEN** a struct without `validate` tags whose field's type is a named slice of itself, or a named array of slices of itself, is validated
- **THEN** validation passes

#### Scenario: Two named types that refer to each other
- **WHEN** a struct without `validate` tags whose field's type is a named slice of a named map, whose values are that slice, is validated
- **THEN** validation passes
