# Spec Delta

## ADDED Requirements

### Requirement: Per-call failures carry a fault category

These per-call failures SHALL report a `faults.Category` and a fault code, still matching their sentinel: refusals, invalid or truncated answers, call-time refusals and provider rejections are Input; outages, rate limits, overload, auth failures and a missing model are transient. Startup errors, no choices, mismatched embeddings, context, stream-callback and transport errors SHALL stay uncategorised.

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

#### Scenario: Mismatched embeddings stay uncategorised
- **WHEN** an embedding call fails with the embedding-mismatch sentinel
- **THEN** it reports no category

#### Scenario: Recorder sees the classification
- **WHEN** a call fails with a 429 and the app provides a recorder
- **THEN** the recorder's call carries the rate-limited error and the span's error type is `rate_limited`

### Requirement: Provider failures are provider-neutral

A failure the provider reports SHALL be returned as a provider-neutral error naming the provider, status and error type, unwrapping to the SDK's error, with a message that never repeats the provider's body. An error status SHALL match one sentinel: 400, 413, 422 or another unmapped 4xx rejected; 404 model not found; 401 or 403 denied; 429 rate limited; 529 overloaded; 408 timeout; 409 or any other 5xx unavailable. A sentinel the provider already returned SHALL take precedence over the status.

#### Scenario: Rejected request
- **WHEN** the provider answers 400 to a request whose schema it can't take
- **THEN** the error names the provider and status 400, matches the rejected sentinel, is Input, and its message holds no part of the provider's body

#### Scenario: SDK type still reachable
- **WHEN** the openai provider answers 500
- **THEN** `errors.AsType` still finds the SDK's own error in the chain, and the error matches the provider-unavailable sentinel

### Requirement: Mid-stream errors are classified by their type

A provider error delivered inside a stream, which has no error status, SHALL be classified by the error type the provider reports: overloaded as the overloaded sentinel, rate limit as the rate-limited sentinel, and any other type as provider unavailable.

#### Scenario: Anthropic overload mid-stream
- **WHEN** an anthropic stream ends with an `error` event of type `overloaded_error`
- **THEN** the stream fails matching the overloaded sentinel, with category Capacity

### Requirement: Prompt-side refusals are content-filtered

A provider's refusal of the prompt itself (OpenAI's 400 with code `content_filter`) SHALL match the content-filtered sentinel, and not the rejected sentinel, so whether the input was at fault is one `errors.Is` on every provider.

#### Scenario: OpenAI prompt filter
- **WHEN** OpenAI answers 400 with code `content_filter`
- **THEN** the error matches the content-filtered sentinel, doesn't match the rejected sentinel, and its category is Input
