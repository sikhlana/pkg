# Spec Delta

## MODIFIED Requirements

### Requirement: A malformed body is a client error

A body its codec can't decode SHALL fail with an error matching `ErrMalformedBody` that renders as a 400 problem with code `malformed_body` and wraps the decoder's error. The decoder's message SHALL NOT appear in the problem.

#### Scenario: Broken JSON
- **WHEN** a request with `Content-Type: application/json` and body `{"name":` is bound
- **THEN** binding fails with `ErrMalformedBody`, rendered as a 400 problem with code `malformed_body` and no decoder message, and the decoder's error is reachable with `errors.Is`

#### Scenario: Trailing data
- **WHEN** a request with `Content-Type: application/json` and body `{"name":"a"} x` is bound
- **THEN** binding fails with `ErrMalformedBody`, rendered as a 400 problem with code `malformed_body`, and the trailing-data error is reachable with `errors.Is`
