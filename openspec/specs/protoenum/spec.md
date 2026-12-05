# protoenum Specification

## Purpose

Projects a generated protobuf enum into the full proto value names its consumers exchange (an OpenAPI enum, a structured-output vocabulary, a list filter value) and resolves those names back to enum values.

## Requirements

### Requirement: A projection lists full value names in enum order
A projection of an enum SHALL list the admitted values by their full proto value names, exactly as declared in the `.proto` file, in the enum's declaration order. It SHALL NOT change their case or strip a prefix.

#### Scenario: Names keep their declared form and order
- **GIVEN** an enum declaring `FIELD_PRESENCE_UNKNOWN = 0`, `EXPLICIT = 1`, `IMPLICIT = 2` and `LEGACY_REQUIRED = 3`
- **WHEN** a consumer projects it without options
- **THEN** the projection lists `EXPLICIT`, `IMPLICIT`, `LEGACY_REQUIRED` in that order

### Requirement: The zero value is withheld by default
A projection made without options SHALL leave out the value numbered 0, so a consumer offering the vocabulary never offers the unset value.

#### Scenario: Default projection omits zero
- **WHEN** a consumer projects an enum without options
- **THEN** the projection doesn't list the zero value's name
- **AND** looking that name up fails

### Requirement: A consumer can admit every value
A projection made with the zero-admitting option SHALL list every value of the enum, zero included, in declaration order, and lookup SHALL resolve each of them.

#### Scenario: Zero admitted on request
- **WHEN** a consumer projects an enum with the zero-admitting option
- **THEN** the projection lists the zero value's name first, followed by every other value
- **AND** looking up the zero value's name returns the zero value

### Requirement: A consumer can decide which values are admitted
A projection made with a caller-supplied predicate SHALL admit exactly the values the predicate accepts, zero included if it accepts zero, and SHALL replace the default rule rather than narrow it. When several admission options are given, the last one SHALL decide.

#### Scenario: Predicate selects values
- **GIVEN** a predicate accepting only `EXPLICIT` and `IMPLICIT`
- **WHEN** a consumer projects the enum with that predicate
- **THEN** the projection lists `EXPLICIT` and `IMPLICIT` only
- **AND** looking up `LEGACY_REQUIRED` fails

#### Scenario: Predicate for another enum
- **WHEN** a consumer passes a predicate written for one enum type to the projection of another
- **THEN** the program doesn't compile

#### Scenario: Last option wins
- **WHEN** a consumer projects an enum with the zero-admitting option followed by a predicate accepting only `EXPLICIT`
- **THEN** the projection lists `EXPLICIT` only

### Requirement: Lookup fails closed
Looking a name up in a projection SHALL return the matching enum value and success only for a name the projection lists, compared exactly. A withheld value's name, an unknown name, the empty string and a name differing only in case SHALL fail and return the enum's zero value.

#### Scenario: Listed name resolves
- **WHEN** a consumer looks up `IMPLICIT` in a default projection
- **THEN** it gets the `IMPLICIT` value and success

#### Scenario: Unlisted names fail
- **WHEN** a consumer looks up `""`, the zero value's name, `explicit` or `FIELD_PRESENCE_BANANA` in a default projection
- **THEN** each lookup fails and returns the zero value

### Requirement: A projection is safe to share
A projection SHALL NOT change after it's built, even when a caller modifies the list of names it was handed, and SHALL be safe to read from several goroutines at once.

#### Scenario: Caller modifies the listed names
- **WHEN** a consumer overwrites an element of the names a projection listed, then lists them again
- **THEN** the second list is unchanged

#### Scenario: Concurrent reads
- **WHEN** several goroutines list and look up names in one projection at the same time
- **THEN** every read returns the same answer it would alone, and the race detector reports nothing

### Requirement: Every name of a descriptor can be listed
Listing the names of an enum descriptor, for a caller without the enum's Go type, SHALL return every value's full name in declaration order, zero included.

#### Scenario: Descriptor names include zero
- **WHEN** a caller lists the names of the enum's descriptor
- **THEN** it gets `FIELD_PRESENCE_UNKNOWN`, `EXPLICIT`, `IMPLICIT`, `LEGACY_REQUIRED`
