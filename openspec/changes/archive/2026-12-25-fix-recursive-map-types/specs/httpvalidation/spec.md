# Spec Delta

## ADDED Requirements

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
