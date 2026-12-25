# Spec Delta

## MODIFIED Requirements

### Requirement: The document is built once, and a type it can't describe fails startup
Schemas SHALL be built when routes are recorded, so a route type that can't be described, or two types that would share a component name, SHALL fail startup, naming the route or both types.

#### Scenario: Undescribable type
- **WHEN** a route responds with a type that has no JSON schema, such as a channel or a function
- **THEN** startup fails with an error naming the route's method and path

#### Scenario: A map or slice of itself
- **WHEN** a route accepts or responds with a named map of itself, a named slice of itself, one of two such types that refer to each other, or a struct with a field of such a type that isn't tagged `json:"-"`
- **THEN** startup fails with an error naming the route's method and path and the map or slice type

#### Scenario: A cycle through a named struct
- **WHEN** a route responds with a named map of a named struct that has a field of that map type
- **THEN** startup succeeds, and the document describes the struct once, as a component that refers to itself
