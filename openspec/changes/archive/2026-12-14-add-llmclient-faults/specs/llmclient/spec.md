# Spec Delta

## ADDED Requirements

### Requirement: Per-call failures carry a fault category

Per-call failures SHALL report a `faults.Category` and a fault code, still matching any sentinel they carry: refusals, invalid or truncated answers, failures before sending and provider rejections are Input; outages, rate limits, overload, auth failures and a missing model are transient. Startup errors, no choices, mismatched embeddings, context and transport errors SHALL stay uncategorised; a stream callback's error SHALL come back as the callback returned it.

#### Scenario: Refusal dead-letters
- **WHEN** a call fails with the content-filtered sentinel
- **THEN** its category is Input and its fault code is `CONTENT_FILTER`

#### Scenario: Revoked key requeues
- **WHEN** the provider answers 401
- **THEN** the error matches the denied sentinel, its category is Unavailable, and its fault code is `401`

#### Scenario: Retired model requeues
- **WHEN** the provider answers 404
- **THEN** the error matches the model-not-found sentinel and its category is Unavailable

#### Scenario: Rate limit backs off
- **WHEN** the provider answers 429
- **THEN** the error matches the rate-limited sentinel and its category is Capacity

#### Scenario: Pre-send failure has a sentinel
- **WHEN** a call fails before sending because its schema can't be compiled
- **THEN** the error matches the invalid-request sentinel and llmschema's sentinel, its category is Input, and its fault code is `INVALID_REQUEST`

#### Scenario: Mismatched embeddings stay uncategorised
- **WHEN** an embedding call fails with the embedding-mismatch sentinel
- **THEN** it reports no category

#### Scenario: Recorder sees the classification
- **WHEN** a call fails with a 429 and the app provides a recorder
- **THEN** the recorder's call carries the rate-limited error and the span's error type is `rate_limited`

### Requirement: Provider failures are provider-neutral

A provider's failure SHALL be a provider-neutral error naming provider, status, type and code, unwrapping to the SDK's error, its message never holding the provider's body. An error status SHALL match one sentinel: 400, 413, 422 or another unmapped 4xx rejected; 404 model not found; 401, 402, 403 or exhausted credit denied; 429 rate limited; 529 overloaded; 408 or 504 timeout; 409 or another 5xx unavailable. A sentinel the provider returned SHALL win over the status.

#### Scenario: Rejected request
- **WHEN** the provider answers 400 to a request whose schema it can't take
- **THEN** the error names the provider and status 400, matches the rejected sentinel, is Input, and its message holds no part of the provider's body

#### Scenario: Exhausted quota requeues
- **WHEN** OpenAI answers 429 with code `insufficient_quota`
- **THEN** the error matches the denied sentinel, not the rate-limited one, its category is Unavailable, and its fault code is `429`

#### Scenario: Unknown code falls back to the type
- **WHEN** an anthropic stream ends with an `error` event of type `rate_limit_error` and an error code the client doesn't know
- **THEN** the stream fails matching the rate-limited sentinel, with category Capacity

#### Scenario: SDK type still reachable
- **WHEN** the openai provider answers 500
- **THEN** `errors.AsType` still finds the SDK's own error in the chain, and the error matches the provider-unavailable sentinel

### Requirement: Mid-stream errors are classified by their type

A provider error delivered inside a stream, which has no error status, SHALL be classified by the error type the provider reports: overloaded as the overloaded sentinel, rate limit as the rate-limited sentinel, timeout as the provider-timeout sentinel, exhausted credit as the denied sentinel, and any other type as provider unavailable.

#### Scenario: Anthropic overload mid-stream
- **WHEN** an anthropic stream ends with an `error` event of type `overloaded_error`
- **THEN** the stream fails matching the overloaded sentinel, with category Capacity

### Requirement: Prompt-side refusals are content-filtered

A provider's refusal of the prompt itself (OpenAI's 400 with code `content_filter`) SHALL match the content-filtered sentinel, and not the rejected sentinel, so whether the input was at fault is one `errors.Is` on every provider.

#### Scenario: OpenAI prompt filter
- **WHEN** OpenAI answers 400 with code `content_filter`
- **THEN** the error matches the content-filtered sentinel, doesn't match the rejected sentinel, and its category is Input
