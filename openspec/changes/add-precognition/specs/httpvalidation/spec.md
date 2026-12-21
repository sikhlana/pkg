## RENAMED Requirements

- FROM: `### Requirement: Entries name the rule, its parameter and its message`
- TO: `### Requirement: Entries name the rule and its parameter`

- FROM: `### Requirement: Proto entries carry the constraint's message and value`
- TO: `### Requirement: Proto entries carry the constraint's rule and value`

- FROM: `### Requirement: Failures merge in field order`
- TO: `### Requirement: Failures merge in path order`

## MODIFIED Requirements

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

### Requirement: Failures merge in path order

When several validators fail one value, their entries SHALL merge into one failure, sorted by path segment by segment, so the failure is the same whatever order the validators were registered in. Entries without a path SHALL come first, a path SHALL come before the longer paths it begins, indices SHALL sort numerically and before names at the same position, names SHALL sort by their bytes, and entries with equal paths SHALL sort by rule, then `in`, then `param`.

#### Scenario: The same failure every start
- **WHEN** a value fails a struct tag on `name` and a plugged-in validator's check on `id`
- **THEN** the failure lists the `id` entry, then the `name` entry, on every start of the app

#### Scenario: Indices in numeric order
- **WHEN** a value's list `items` fails on its elements 2 and 10
- **THEN** the failure lists the entry with path `["items", 2, "qty"]` before the one with path `["items", 10, "qty"]`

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

## ADDED Requirements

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
