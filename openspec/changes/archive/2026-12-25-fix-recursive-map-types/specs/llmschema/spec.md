# Spec Delta

## MODIFIED Requirements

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
