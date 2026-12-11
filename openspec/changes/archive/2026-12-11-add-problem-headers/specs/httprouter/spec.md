# Spec Delta

## ADDED Requirements

### Requirement: A rendered error's headers come from the error's own chain

A router rendering an error SHALL write the headers of the outermost error in the chain the handler returned that
carries them, as httpproblem writes them, whether that chain is plain, wraps or is wrapped by an Echo HTTP error, or
holds Echo's problem error or an error implementing Echo's problem-error interface. The problem's other members SHALL
render as before. An error carrying no headers SHALL render as before.

#### Scenario: A plain error carrying a header

- **WHEN** a handler returns an error carrying status 503 and `Retry-After: 30`
- **THEN** the response is a 503 problem with `Retry-After: 30`

#### Scenario: Headers around an Echo HTTP error

- **WHEN** a handler returns an error carrying `WWW-Authenticate: Bearer` that wraps Echo's unauthorized error
- **THEN** the response is a 401 problem with `WWW-Authenticate: Bearer`

#### Scenario: Headers around an Echo HTTP error with a message

- **WHEN** a handler returns an error carrying `WWW-Authenticate: Bearer` that wraps an Echo HTTP error with status 401
  and the message `token expired`
- **THEN** the response is a 401 problem with detail `token expired` and `WWW-Authenticate: Bearer`

#### Scenario: Headers around Echo's problem error

- **WHEN** a handler returns an error carrying `Retry-After: 5` that wraps Echo's problem error with status 429 and a
  detail
- **THEN** the response is 429 with that detail and `Retry-After: 5`

#### Scenario: Headers around Echo's problem-error interface

- **WHEN** a handler returns an error carrying `Retry-After: 5` that wraps an error implementing Echo's problem-error
  interface whose problem has status 503
- **THEN** the response is 503 with `Retry-After: 5`

#### Scenario: Headers around a problem-error interface returning no problem

- **WHEN** a handler returns an error carrying `Retry-After: 5` that wraps an error implementing Echo's problem-error
  interface whose problem is nil
- **THEN** the response is a 500 problem with `Retry-After: 5`

#### Scenario: An Echo HTTP error wrapping headers

- **WHEN** a handler returns an Echo HTTP error with status 401 wrapping an error carrying `WWW-Authenticate: Bearer`
- **THEN** the response is a 401 problem with `WWW-Authenticate: Bearer`
