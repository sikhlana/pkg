## MODIFIED Requirements

### Requirement: Problems and validation entries can be read
Reading a problem SHALL check the response's content type is `application/problem+json` and decode it into a problem with its defined members and extensions. Reading validation entries SHALL also check the code is `validation_failed`, and return the `errors` member's entries with their path (each segment keeping its kind), location, rule and parameter. A response that isn't such a problem SHALL fail the test, showing the status and the body.

#### Scenario: Conflict problem
- **WHEN** a handler returns an error rendering as a 409 problem with code `site_exists`
- **THEN** reading the problem gives status 409 and code `site_exists`

#### Scenario: Validation entries
- **WHEN** a request fails validation on `domain`'s `required` rule
- **THEN** reading the validation entries gives one entry with path `["domain"]`, location `body` and rule `required`

#### Scenario: A nested entry
- **WHEN** a request fails validation on the `qty` of the second element of `items`
- **THEN** reading the validation entries gives an entry whose path is `items`, the index 1 and `qty`, with the index read back as an index

#### Scenario: Not a problem
- **WHEN** a test reads a problem from a 200 JSON response
- **THEN** the test fails, showing the status and the body
