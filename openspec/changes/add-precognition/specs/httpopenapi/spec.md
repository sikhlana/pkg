## MODIFIED Requirements

### Requirement: Operations accepting a type document the validation problem
An operation that accepts a type SHALL also have a 422 `application/problem+json` response whose problem carries code `validation_failed` and an `errors` array of field entries (`path`, an array whose items are strings or non-negative integers, `in`, `rule` and `param`, with `in` and `rule` required, and no `message`), unless the route describes its own 422.

#### Scenario: Validation problem
- **WHEN** a route accepts a type
- **THEN** it has a 422 `application/problem+json` response referring to the validation problem component

#### Scenario: The entries' path
- **WHEN** a route accepts a type
- **THEN** the validation problem's entries describe `path` as an array of strings and non-negative integers, and have no `message` property

#### Scenario: A validation problem validates
- **WHEN** httpvalidation renders a failure with an entry whose path is `["items", 1, "qty"]`
- **THEN** the encoded problem validates against the validation problem component

#### Scenario: Route overrides a status
- **WHEN** a route that accepts a type describes its own 422 response
- **THEN** the route's 422 is documented in place of the validation problem
