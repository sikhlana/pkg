# Proposal

## Why

A queue consumer calling a model has to tell failures that won't change on retry, such as a refusal, an invalid answer or a rejected request, from outages that will recover, so it dead-letters the first and requeues the second. In this repo that decision is a `faults.Category`, which `queue` reads with `faults.CategoryOf`. llmclient's errors carry none today, and provider failures surface as raw SDK errors, which a caller can only read by importing that provider's SDK. An earlier client solved this with a separate llmfaults module that imported both SDKs. llmclient creates its own errors, so it can categorise them where they're made.

Consumers also need a fake provider host to test against. That's this wave's third tier, alongside the change above.

## What Changes

- `llm/llmclient` (minor, 0.2.0):
  - **Provider errors:** both built-in providers wrap the SDK's API errors, mid-stream errors included, in a provider-neutral `ProviderError`. It carries the provider, the HTTP status and the error type, and unwraps to the SDK error. A custom provider returns the same type, and core classifies every error in one place.
  - **Categories:** each per-call failure carries a `faults.Category` and a fault code while still matching its sentinel.
    - A content filter, an invalid or truncated answer, a request refused at call time, and a provider rejection (400, 413, 422 or another 4xx) are Input, so the queue dead-letters them.
    - 429 and Anthropic's 529 are Capacity.
    - 401, 403, 404, 409 and other 5xx are Unavailable, so the queue requeues them.
    - A 408 is Timeout.

    Startup errors, mismatched embeddings and transport errors stay uncategorised.
  - **New sentinels:** `ErrRejected`, `ErrModelNotFound`, `ErrDenied`, `ErrRateLimited`, `ErrOverloaded`, `ErrProviderUnavailable` and `ErrProviderTimeout`.
  - **OpenAI prompt-side refusal:** OpenAI's prompt-side content-filter refusal (a 400 with code `content_filter`) becomes `ErrContentFiltered`, so `errors.Is(err, ErrContentFiltered)` answers "was the input at fault?" on both providers.
- New module `testing/llmclienttest`: provider-shaped answers and path patterns for testing/httpclienttest's fake. OpenAI Chat Completions, embeddings and Anthropic Messages responses, refusals, streams and error bodies, with every error answer telling the SDKs not to retry it.
- The earlier llmfaults module isn't ported: its job lives in llmclient's errors.
- Docs:
  - **`docs/llm.md`:** why llmclient categorises its own errors.
  - **`docs/faults.md`:** its "Translation is explicit" section gains the llmclient exception.
  - **READMEs:** both modules, plus a root README row for llmclienttest.

## Capabilities

### New Capabilities

- `llmclienttest`: provider-shaped answers for testing/httpclienttest's fake, so llmclient consumers script OpenAI and Anthropic responses in their tests.

### Modified Capabilities

- `llmclient`: errors carry a fault category and code. Provider failures surface as a provider-neutral error with their own sentinels.

## Impact

- **llm/llmclient:** exported API grows: `ProviderError`, seven sentinels, and categories on returned errors. The wrapping keeps every existing `errors.Is` and `errors.AsType` match working. It gains a requirement on `faults`, which has no runtime dependencies. Minor bump, to 0.2.0.
- **testing/llmclienttest:** new module at 0.1.0.
  - Exposure: plain functions returning `httpclienttest.Answer`s, plus path pattern constants, with no Module, Config or runner.
  - It imports no llmclient, so it ships in the same tier as llmclient 0.2.0.
  - Dependencies: `testing/httpclienttest` and testify.
- **faults:** unchanged.
- **go.work:** gains llmclienttest (`make gowork`).
- **Root README:** a row for llmclienttest.
- **docs/llm.md and docs/faults.md:** gain sections.
- **No other module changes.**
