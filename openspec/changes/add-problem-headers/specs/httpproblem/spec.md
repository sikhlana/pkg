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
replacing any value already set. A name the writer owns, `Content-Type`, `Content-Encoding`, `Content-Length` or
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

### Requirement: Repeating headers are replaced too

A name an error carries SHALL replace every value already set under it, repeating headers such as `Set-Cookie` and
`Vary` included, so an error carrying one SHALL leave none of the values middleware set; an error carries only headers
it means to own.

#### Scenario: An error carrying Set-Cookie

- **WHEN** middleware sets `Set-Cookie: _csrf=abc` and `Vary: Origin`, then a handler fails with an error carrying
  `Set-Cookie: session=; Max-Age=0`
- **THEN** the response carries `Set-Cookie: session=; Max-Age=0` only, and still `Vary: Origin`

### Requirement: An error can remove a response header

A name an error carries with no values SHALL remove that header from the problem response, under the same rules as
the headers an error carries: the outermost error carrying headers counts, and a name the writer owns is ignored.

#### Scenario: A name with no values removes the header

- **WHEN** a handler sets `Cache-Control: max-age=60`, then fails with an error carrying `Cache-Control` with no values
- **THEN** the response carries no `Cache-Control`
