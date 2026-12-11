# Spec Delta

## MODIFIED Requirements

### Requirement: The middleware refuses a request over its limit

A limiter's middleware SHALL pass an allowed request to the handler and answer a refused one with status 429 as a
problem, with a `Retry-After` header giving the whole seconds, rounded up, until the request would be allowed, carried
by the error it returns and written when the router renders it, and `X-RateLimit-Remaining: 0`.

#### Scenario: A refused request

- **WHEN** a key over its limit sends a request
- **THEN** the handler isn't called and the response is 429 problem details with `Retry-After`,
  `X-RateLimit-Limit` and `X-RateLimit-Remaining: 0`

## ADDED Requirements

### Requirement: A refusal carries its Retry-After wherever it's rendered

The error a refusal returns SHALL carry its `Retry-After` header itself, in whole seconds rounded up, at least 1, so a
router rendering it writes the header whether the middleware or other code returned it.

#### Scenario: A refusal returned by a handler

- **GIVEN** a handler that checks a limiter with `Allow` and returns a limited error carrying a retry delay of 2.5
  seconds
- **WHEN** a router renders it
- **THEN** the response is 429 problem details with `Retry-After: 3`
