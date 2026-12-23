# Spec Delta

## ADDED Requirements

### Requirement: A stream that ends unfinished fails

A stream that ends with no error and no report of how the answer stopped SHALL fail with an error matching an exported sentinel, whatever the provider, an app's own included. The result SHALL still carry the usage and model that arrived, and the failure SHALL be recorded as any failed call is.

#### Scenario: Response ends early
- **WHEN** an OpenAI-compatible host streams `The refund limit is`, then ends its response with no finish reason
- **THEN** the callback has received that text, and streaming fails with the incomplete-stream sentinel

#### Scenario: End marker without a finish reason
- **WHEN** an OpenAI-compatible host streams a piece, then `[DONE]`, with no finish reason
- **THEN** streaming fails with the incomplete-stream sentinel

#### Scenario: Anthropic message without a stop reason
- **WHEN** an anthropic stream reports 120 input tokens and a piece, then ends with no stop reason
- **THEN** streaming fails with the incomplete-stream sentinel, and the result's usage reports 120 input tokens

#### Scenario: Usage missing after the finish reason
- **WHEN** an OpenAI-compatible host streams a piece and a finish reason of `stop`, then ends its response before the usage
- **THEN** streaming succeeds with a stop of `end`, reporting that no usage arrived

#### Scenario: An app's own provider reports nothing
- **WHEN** an app's own provider ends a stream with no error, no stop and no finish reason
- **THEN** streaming fails with the incomplete-stream sentinel

#### Scenario: An app's own provider reports only its finish reason
- **WHEN** an app's own provider ends a stream with a finish reason of `done` and no stop
- **THEN** streaming succeeds, and the result carries that finish reason

#### Scenario: Recorded as a failure
- **WHEN** a stream ends unfinished and the app provides a recorder
- **THEN** the recorder's call carries the incomplete-stream error, and the span's error type is `stream_incomplete`

## MODIFIED Requirements

### Requirement: Per-call failures carry a fault category

Per-call failures SHALL report a `faults.Category` and a fault code, still matching any sentinel they carry: refusals, invalid or truncated answers, failures before sending and provider rejections are Input; outages, rate limits, overload, auth failures and a missing model are transient. Startup errors, no choices, incomplete streams, mismatched embeddings, context and transport errors SHALL stay uncategorised; a stream callback's error SHALL come back as the callback returned it.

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

#### Scenario: Incomplete stream stays uncategorised
- **WHEN** a stream fails with the incomplete-stream sentinel
- **THEN** it reports no category, as a connection dropped part-way through a stream doesn't

#### Scenario: Recorder sees the classification
- **WHEN** a call fails with a 429 and the app provides a recorder
- **THEN** the recorder's call carries the rate-limited error and the span's error type is `rate_limited`
