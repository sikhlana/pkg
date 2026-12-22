## MODIFIED Requirements

### Requirement: Page size capped per endpoint

Each endpoint SHALL set its own largest page size. A request asking for more SHALL fail, matching an exported sentinel, as a 422 problem shaped like http/httpvalidation's: code `validation_failed` and an `errors` member with one entry whose path is `["per_page"]`, in `query`, rule `lte` and the cap as its param. It SHALL NOT be served a smaller page in its place.

#### Scenario: Above the cap
- **WHEN** an endpoint capped at 100 receives `per_page=500`
- **THEN** the response is a 422 problem with code `validation_failed` and an `errors` entry with path `["per_page"]`, in `query`, rule `lte` and param `100`, and the handler reads no rows

#### Scenario: At the cap
- **WHEN** the same endpoint receives `per_page=100`
- **THEN** it reads a page of up to 100 items
