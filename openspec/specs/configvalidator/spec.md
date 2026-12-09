# configvalidator Specification

## Purpose

Checks a configuration struct the same way wherever it's checked, after loading or inside a module's provider, so every violation is reported at once, names the config key an operator would write, and never echoes the value.

## Requirements

### Requirement: Tag rules apply to every reachable field except skipped ones

Validation SHALL evaluate the `validate` tag rules on every exported field of the config and of every struct reachable from it through struct fields, embedded structs, non-nil pointers and non-nil interface values. A field tagged `validate:"-"` SHALL be neither evaluated nor descended into, so no rule beneath it, `required` included, can fail through it. When the value validated is itself a slice, array or map, each element SHALL be checked as if validated on its own, under its index or entry.

#### Scenario: Nested rule fails
- **WHEN** the config's `http.port` field has the rule `min=1024` and holds 80
- **THEN** validation reports a violation for `http.port`

#### Scenario: Dormant mode struct is skipped
- **WHEN** a messaging config marks its `amqp` field `validate:"-"`, the AMQP config's `url` is `required` and empty, and the messaging mode is `file`
- **THEN** validation reports no violation for `messaging.amqp.url`

#### Scenario: Skipped struct is checked when validated directly
- **WHEN** the same AMQP config, with its `url` empty, is validated on its own
- **THEN** validation reports a violation for `url`

#### Scenario: Slice validated directly
- **WHEN** a slice of AMQP configs is validated and its first element's required `url` is empty
- **THEN** validation reports a violation for `[0].url`

#### Scenario: Nil section is skipped
- **WHEN** a pointer-to-struct field is nil
- **THEN** no rule inside that struct is evaluated

### Requirement: A Validate method owns its branch

When a value reachable from the config has a Validate method, with a value or a pointer receiver, validation SHALL call it once and not look for Validate methods beneath it; the method decides which of its children to check. Beneath values without one, validation SHALL keep looking through exported struct fields, embedded structs whether exported or not, non-nil pointers, slice and array elements, map values and non-nil interface values, but never through a field tagged `validate:"-"`.

#### Scenario: The outermost method wins
- **WHEN** a parent config and its child both have Validate methods and the parent's doesn't delegate to the child
- **THEN** only the parent's method is called

#### Scenario: The walk finds methods below a plain parent
- **WHEN** the app config has no Validate method and its `http` and `cache` sections each have one
- **THEN** both sections' methods are called

#### Scenario: Skipped field hides its Validate method
- **WHEN** a config without a Validate method marks a field `validate:"-"` and that field's type has a Validate method that would fail
- **THEN** the method is not called

#### Scenario: Unexported embedded struct
- **WHEN** a config squashes an unexported embedded struct whose exported `audit` field has a failing Validate method
- **THEN** that method is called and its failure is reported under `audit`

#### Scenario: Pointer receiver on the root
- **WHEN** the config's own Validate method has a pointer receiver
- **THEN** it is called

#### Scenario: Elements are walked
- **WHEN** the config has a slice of host configs and a map of database configs, each element with a Validate method
- **THEN** the method is called for every slice element and every map value

### Requirement: A value that decodes itself from text is a single value

A value whose type decodes itself from text SHALL be treated as a single value: its own Validate method is called, and nothing inside it is searched.

#### Scenario: Text-decoding value with its own method
- **WHEN** a config field's type decodes itself from text and has a Validate method, and a value inside it has a Validate method too
- **THEN** the field's own method is called, and the inner one is not

#### Scenario: Text-decoding value without a method
- **WHEN** a config field's type decodes itself from text and has no Validate method, and a value inside it has one
- **THEN** no Validate method inside the field is called

### Requirement: A Validate method promoted from a missing section is ignored

A struct whose Validate method may be promoted from an embedded pointer or interface that's nil SHALL NOT be treated as a Validator, since that section is missing: validation SHALL keep looking through its fields instead, and SHALL NOT panic.

#### Scenario: Method promoted from a missing section
- **WHEN** a section embeds a pointer to an SSL config with a Validate method, and that pointer is nil
- **THEN** validation doesn't panic, and the section's other fields are still walked

### Requirement: A Validate method doesn't run on a branch whose tag rules failed

Validation SHALL NOT call a Validate method when a tag rule failed on that value or anywhere beneath it, since the method may rely on what its tags guarantee. Validate methods in other branches SHALL still be called.

#### Scenario: Entry named like a sibling
- **WHEN** a map holds entries `acme` and `acme.eu`, the `acme.eu` entry fails a tag rule, and both entries have Validate methods
- **THEN** `acme`'s method is still called, and only `acme.eu`'s is suppressed

#### Scenario: Squashed sibling
- **WHEN** a struct squashed into the root has a Validate method and the root's `port` field fails a tag rule
- **THEN** the squashed struct's method is still called

#### Scenario: Shape failure suppresses the semantic check
- **WHEN** `messaging.mode` fails its `oneof` rule and the `http` section's Validate method returns an error
- **THEN** the messaging config's Validate method is not called, and validation reports both the `messaging.mode` violation and the `http` failure

### Requirement: Every violation is reported

Validation SHALL report every violation it finds, not only the first: every failing tag rule, and the failure of every Validate method it calls. It SHALL return no error when it finds none. Each violation SHALL be retrievable on its own as an error carrying its key, and all of them SHALL be retrievable together as one list, even after the caller wraps the result with its own context. An error returned by a Validate method SHALL stay matchable with errors.Is through the result.

#### Scenario: Violations in two sections
- **WHEN** `http.port` and `cache.ttl` both fail their tag rules
- **THEN** validation reports both, each with its own key

#### Scenario: Violations survive the caller's wrapping
- **WHEN** a caller wraps a result holding violations for `http.port` and `cache.ttl` with its own context
- **THEN** both violations are still retrievable together, each with its key

#### Scenario: Sentinel stays reachable
- **WHEN** a Validate method returns an error wrapping a module's exported sentinel
- **THEN** errors.Is matches that sentinel against the validation result

#### Scenario: Valid config
- **WHEN** no rule fails and no Validate method returns an error
- **THEN** validation returns no error

### Requirement: Violations come in a stable order

Tag violations SHALL come first, in the order of their keys, so the same config reports its violations in the same order on every run.

#### Scenario: Same order every run
- **WHEN** five map entries fail the same tag rule
- **THEN** every run reports them in the order of their entries' names

### Requirement: Violations name the config key

Each violation SHALL carry the dotted key an operator would write for the failing value: each field's mapstructure name, or its Go field name when it has none. A squashed embedded struct SHALL add no segment, for tag rules and Validate methods alike. A slice or array element SHALL appear as the key followed by its index in brackets, and a map value as the key, a dot and the entry's key, written as the key's text form or underlying value, whatever characters it holds.

#### Scenario: Untagged field
- **WHEN** a failing field has no mapstructure tag
- **THEN** its segment of the key is the Go field name

#### Scenario: Squashed embed is flattened
- **WHEN** a tag rule fails on `host` inside a struct squashed into the `broadcast.http` section
- **THEN** the key is `broadcast.http.host`

#### Scenario: Slice element
- **WHEN** the third element of `hosts` fails
- **THEN** the key is `hosts[2]`

#### Scenario: Map value
- **WHEN** the `reporting` entry of the `databases` map fails
- **THEN** the key is `databases.reporting`

#### Scenario: Entry names with dots or brackets
- **WHEN** entries named `acme.eu` and `[::1]:5432` of the `tenants` map fail
- **THEN** the keys are `tenants.acme.eu` and `tenants.[::1]:5432`, whether the failure comes from a tag rule or a delegated Validate method

#### Scenario: Typed map key
- **WHEN** a map's key type has a String method for display, and an entry fails
- **THEN** the entry is named by the key's underlying value, not by its String method

### Requirement: A violation reads as its key and reason

A failure of the config's own Validate method, or of a rule on the config as a whole, SHALL have an empty key. A violation SHALL read as the key, a colon, a space and the reason, or just the reason when the key is empty, with no prefix of its own; callers add their own context.

#### Scenario: Keyed violation
- **WHEN** the `http` section's Validate method returns "ports overlap"
- **THEN** the violation reads "http: ports overlap"

#### Scenario: Root failure
- **WHEN** the config's own Validate method returns "ports overlap"
- **THEN** the violation reads "ports overlap"

### Requirement: Delegated violations keep their full key

When a Validate method validates one of its fields with ValidateField, given its receiver and that field, and returns the result, each violation SHALL be reported under the method's, the field's and the violation's own keys joined, with no context repeated. This SHALL hold for value and pointer receivers alike, and for a field tagged `validate:"-"`. The same SHALL hold for keyed errors a Validate method builds itself, and for several violations it returns joined with errors.Join or as one list.

#### Scenario: Mode dispatch
- **WHEN** the `messaging` section's Validate method validates its `amqp` field with ValidateField, and the AMQP config's `url` fails
- **THEN** the violation's key is `messaging.amqp.url` and its text names that key once

#### Scenario: Pointer receiver
- **WHEN** the same Validate method has a pointer receiver
- **THEN** the violation's key is still `messaging.amqp.url`

#### Scenario: Method-built keyed error
- **WHEN** the `http.ssl` section's Validate method returns a keyed error for `cert_path`
- **THEN** the violation's key is `http.ssl.cert_path`

#### Scenario: Several delegated violations
- **WHEN** a delegated child reports violations for `url` and `queue`
- **THEN** both are reported, each under the parent's key

### Requirement: Other errors from a Validate method are reported whole

Any error a Validate method returns other than ValidateField's result, keyed errors it built itself, or several violations joined with errors.Join or as one list, SHALL be reported whole under the method's key, with its text intact, including an error wrapping several errors. A nil keyed error SHALL count as no violation.

#### Scenario: Wrapper of several errors
- **WHEN** the `ports` section's Validate method returns an error wrapping two others, with text of its own
- **THEN** one violation is reported at `ports`, with the wrapper's full text

### Requirement: ValidateField finds its field beneath the receiver

A field ValidateField is given SHALL be found behind struct fields, pointers, interfaces, slice and array elements and map values. A nil field SHALL fail with the nil-config error, under the field's key when the receiver holds exactly one nil pointer of that type. ValidateField SHALL panic when the field isn't beneath the receiver, since that's a bug in the method rather than in the config.

#### Scenario: Missing optional section
- **WHEN** a messaging config in mode `amqp` passes its nil AMQP pointer to ValidateField
- **THEN** the violation is `messaging.amqp: config is nil`

#### Scenario: Field behind a map
- **WHEN** a Validate method passes ValidateField the active entry of a map of pointers, and that entry's `queue` fails
- **THEN** the key includes the map's key and the entry's name, as in `databases.dbs.main.queue`

#### Scenario: Field outside its parent
- **WHEN** a Validate method passes ValidateField a field of a different struct
- **THEN** ValidateField panics

### Requirement: Tag violations never contain the value

A violation from a tag rule SHALL name the rule and its parameter, if it has one, and SHALL NOT contain the field's value, since configuration holds secrets. Errors returned by Validate methods SHALL be reported as they are.

#### Scenario: Secret fails a rule
- **WHEN** a `password` field holding "hunter2" fails the rule `min=12`
- **THEN** the violation names `min=12` and doesn't contain "hunter2"

#### Scenario: Rule parameter is shown
- **WHEN** `mode` fails the rule `oneof=read write`
- **THEN** the violation names `oneof=read write`

### Requirement: A nil config is an error

Validation SHALL return an error, and SHALL NOT panic, when it's given a nil config.

#### Scenario: Nil pointer
- **WHEN** validation is called with a nil pointer
- **THEN** it returns an error
