# Spec Delta

## MODIFIED Requirements

### Requirement: Headers describing the replaced body are cleared

Writing a problem SHALL remove the `Content-Encoding`, `Content-Length` and `Content-Disposition` headers already set on the response, since they described the body the problem replaces. Other headers SHALL be kept, except those the error carries, which replace them.

#### Scenario: A failed download
- **WHEN** a handler sets `Content-Disposition: attachment; filename="report.csv"` and `Content-Length: 2048`, then fails with an error carrying status 500
- **THEN** the problem response carries neither header, and its body is the whole problem

#### Scenario: Other headers kept
- **WHEN** a handler sets `Cache-Control: no-store`, then fails with an error carrying status 404
- **THEN** the problem response still carries `Cache-Control: no-store`

## ADDED Requirements

### Requirement: An error can carry response headers

An error SHALL be able to carry headers its problem is written with. Writing a problem SHALL set the headers of the
outermost error in the chain that carries them on the response before its status, each name, whatever its case,
replacing any value already set; a name the writer owns, `Content-Type`, `Content-Encoding`, `Content-Length` or
`Content-Disposition`, SHALL be ignored. An error carrying none SHALL leave the response's headers as they were.

#### Scenario: A retry header

- **WHEN** an error carrying status 503 and the header `Retry-After: 30` is written
- **THEN** the 503 problem response carries `Retry-After: 30`

#### Scenario: A wrapped error's headers

- **WHEN** an error carrying `WWW-Authenticate: Bearer` is wrapped with `fmt.Errorf("checking token: %w", err)` and
  written
- **THEN** the response carries `WWW-Authenticate: Bearer`

#### Scenario: The outer headers win

- **WHEN** an error carrying `Retry-After: 10` wraps an error carrying `Retry-After: 60` and `X-Reason: upstream`, and
  is written
- **THEN** the response carries `Retry-After: 10` and no `X-Reason`

#### Scenario: An error can't change the content type

- **WHEN** an error carrying `Content-Type: text/html` and `Retry-After: 5` is written
- **THEN** the response's content type is `application/problem+json` and it carries `Retry-After: 5`

#### Scenario: A header set earlier is replaced

- **WHEN** a handler sets `Retry-After: 120`, then fails with an error carrying `retry-after: 5`
- **THEN** the response carries `Retry-After: 5` only
