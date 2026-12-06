# Spec Delta

## ADDED Requirements

### Requirement: The binding lookup agrees with validation entries
A module looking up a struct field's binding SHALL get exactly the name and location a validation entry for that field would carry under "Struct fields are named by their binding tag", and SHALL be told when the field has no binding tag, so it can apply that requirement's fallback itself. The lookup and the entries SHALL follow one rule, so they can't disagree.

#### Scenario: Query field
- **WHEN** a module looks up a field tagged `query:"page,omitempty"`
- **THEN** it gets name `page` and location `query`, as a validation entry for that field carries

#### Scenario: First tag wins
- **WHEN** a module looks up a field tagged `json:"id" param:"siteId"`
- **THEN** it gets name `id` and location `body`, as a validation entry for that field carries

#### Scenario: No binding tag
- **WHEN** a module looks up a field tagged `json:"-"`, or with no binding tag
- **THEN** the lookup reports no binding
