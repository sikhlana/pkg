# Tasks

One tier (design Migration Plan). llmclient bumps minor to 0.2.0; `testing/llmclienttest` is new at 0.1.0.

## 1. llmclient: classified errors

- [x] 1.1 Require the published `faults` module in `llm/llmclient/go.mod`. Write tests first for "Per-call failures carry a fault category". Then implement the unexported `fault` wrapper and core's single classifier (design decisions 1 and 2), run before `end()` for `Complete`, `Stream`, `Embed` and core's call-time sentinels. Done when the tests pass, covering:
  - `faults.CategoryOf` and `faults.CodeOf` on a refusal, an invalid answer, a truncated answer and a call-time `ErrUnsupportedSetting` (`INVALID_REQUEST`);
  - a build-time `ErrUnsupportedSetting`, `ErrNoChoices`, `ErrEmbeddingMismatch`, a context error and an `onDelta` error staying uncategorised;
  - every categorised sentinel still matching with `errors.Is`;
  - each fault's message keeping today's text, `ErrInvalidAnswer`'s violations included, with the code appended.
- [x] 1.2 Write tests first for "Provider failures are provider-neutral" and "Mid-stream errors are classified by their type", through a fake model. Then implement:
  - `ProviderError` (`Provider`, `StatusCode`, `Type`, `Err` with `Unwrap`);
  - the sentinels `ErrRejected`, `ErrModelNotFound`, `ErrDenied`, `ErrRateLimited`, `ErrOverloaded`, `ErrProviderUnavailable` and `ErrProviderTimeout` in `errors.go`;
  - the status table and the by-type fallback for non-error statuses (design decision 3).

  Done when the tests pass for every status class (400, 401, 403, 404, 408, 409, 413, 422, 429, 500, 529), for the `overloaded_error`, `rate_limit_error` and other types over status 200 and 0, and for a sentinel in the chain beating a `ProviderError` beneath it. Messages must hold no provider body.
- [x] 1.3 Write tests first for the recorder and span seeing the classification. Then extend `errorType` with `rate_limited`, `overloaded`, `denied`, `model_not_found`, `rejected`, `provider_unavailable` and `provider_timeout` (design decision 5). Done when a 429 is recorded with the rate-limited error and the span's `error.type` is `rate_limited`.
- [x] 1.4 Write tests first against each provider's existing fake host. Then wrap both providers' API and stream errors in `ProviderError`: `*openai.Error`, `*ssestream.StreamError`, and `*anthropic.Error`, including its mid-stream error event. Map OpenAI's 400 with code `content_filter` to `ErrContentFiltered` wrapping the `ProviderError` (spec "Prompt-side refusals are content-filtered"). Done when, for each provider, these give the right sentinel and category, with `errors.AsType` still finding the SDK error:
  - a 401, a 403, a 404, a 408, a 422, a 429 and a 500;
  - Anthropic's 529, and its mid-stream `overloaded_error`;
  - OpenAI's 400 `content_filter`, matching content-filtered and not rejected.
- [x] 1.5 Write a test asserting that neither `fault` nor `ProviderError` has a method named like any httpproblem interface's (design decision 4), as the store fault modules do. Done when it runs and passes.
- [x] 1.6 Update `llm/llmclient/README.md`:
  - the new sentinels and `ProviderError` in Exported Members;
  - a table of each error's category and code, including what stays uncategorised;
  - the new `error.type` values;
  - a queue-consumer example relying on `faults.CategoryOf`;
  - a note that a custom provider returns `ProviderError` for provider failures.

  Done when every new export has a row and the example compiles as written, checked by copying it into a test file under `.scratch/`.
- [x] 1.7 Bump `llm/llmclient/VERSION` to 0.2.0 (minor: new exports).

## 2. testing/llmclienttest

- [x] 2.1 Create `testing/llmclienttest/` with a `go.mod` for `go.saifmahmud.name/pkg/testing/llmclienttest` requiring the published `testing/httpclienttest` and testify, a `VERSION` of 0.1.0, and a `Makefile` including `make/module.mk`. Run `make gowork`. Done when `go build ./...` passes and `go.work` lists the module.
- [x] 2.2 Write tests first for "Provider-shaped answers" and "Error answers don't trigger SDK retries", driving an `httpclienttest.Fake` with plain `net/http` clients over `fake.Transport(nil)`. Then implement (design decision 6), porting the earlier client's test body shapes:
  - the path patterns, matching the providers' default base URL paths (`/v1/chat/completions`, `/v1/embeddings`, `/v1/messages`);
  - the OpenAI and Anthropic answer builders, `AnthropicStreamError`, and `Usage` as an option passed to the success builders;
  - `x-should-retry: false` on every error answer.

  Done when the tests pass, including a stream ending with usage, each provider's error body naming its code or type, and a stream ending with an error event.
- [x] 2.3 Write `testing/llmclienttest/README.md`, with Exported Members and Usage showing an llmclient client wired to the fake both under fx (`fake.Option()`) and standalone (`fake.Transport(nil)` in `Params.HTTPClient`), and add the root README Modules row. The README tells consumers to leave `base_url` empty (or path-free) and set `max_retries: 0` in test configs. Done when the example runs, not just compiles, under `.scratch/` against llmclient from the workspace: a real client with an empty `base_url` gets the fake's answers on both providers.

## 3. Docs

- [x] 3.1 Add a section to `docs/llm.md` from design decisions 1–5:
  - why llmclient categorises its own errors rather than a separate llmfaults module;
  - why 401, 403 and 404 requeue;
  - why `ErrInvalidAnswer` is Input on purpose;
  - why messages carry no provider body.

  Rewrite `docs/faults.md`'s "Translation is explicit" section to cover the llmclient exception. Done when the links resolve.

## 4. Verification

- [x] 4.1 Verification on `llm/llmclient`: `make fix`, `make lint`, `make test` (race), `make vulncheck`, then `make check-generated` at the repo root. Done when all five pass.
- [x] 4.2 Verification on `testing/llmclienttest`: `make fix`, `make lint`, `make test` (race), `make vulncheck`. Done when all four pass.
- [x] 4.3 `make sweep` across every module. If it fails, fix it and repeat 4.1–4.3 until it passes.

## 5. Implementation review round 1

- [x] 5.1 Write failing tests, then map 402 to `ErrDenied`/Unavailable, OpenAI's mid-stream `rate_limit_exceeded` to `ErrRateLimited`, and Anthropic's mid-stream `timeout_error` to `ErrProviderTimeout`; reword `ProviderError.Error()` neutrally for a non-error status and give it a godoc; fix the `ErrContentFiltered` and refusal godocs for prompt-side refusals. Update the README, `docs/llm.md` and design.md (decisions 2 and 3, Deviations, Review fixes). Done when the new tests fail before the fix and pass after.
- [x] 5.2 Re-run 4.1–4.3 after the last edit. Done when all pass.

## 6. Implementation review round 2

- [x] 6.1 Write failing tests, then map OpenAI's 429 `insufficient_quota` to `ErrDenied`/Unavailable and 504 to `ErrProviderTimeout`/Timeout, classify call-time schema failures as `INVALID_REQUEST`/Input, return stream-callback errors unchanged and unclassified, and reword `ProviderError.Provider`'s godoc. Update the README, the spec delta and design.md (decision 2, Review fixes). Done when the new tests fail before the fix and pass after.
- [x] 6.2 Re-run 4.1–4.3 after the last edit. Done when all pass.

## 7. Implementation review round 3

- [x] 7.1 Write a failing test, then map `billing_error` with any error status to `ErrDenied`/Unavailable; add llmclient's `## Test Helpers` README section; move each provider's `providerError` into a `faults.go` beside its `faults_test.go`; move llmclienttest's config guidance from Configuration into Usage; link `[errors.AsType]` in `ProviderError`'s godoc. Update the README, the spec delta and design.md (decision 2, Review fixes). Done when the new test fails before the fix and passes after.
- [x] 7.2 Re-run 4.1–4.3 after the last edit. Done when all pass.

## 8. Implementation review round 4

- [x] 8.1 Write failing tests, then make every pre-send failure from `prepare` an `INVALID_REQUEST`/Input fault, map `billing_error` and `insufficient_quota` to `ErrDenied` at any status (mid-stream included), word the docs as "every categorisable per-call failure", and stop a fault's message repeating a code it already ends with. Update the README, the spec delta and design.md (decision 2, Review fixes). Done when the new tests fail before the fix and pass after, or are recorded as not reproducing.
- [x] 8.2 Re-run 4.1–4.3 after the last edit. Done when all pass.

## 9. Implementation review round 5

- [x] 9.1 Write failing tests, then keep a zero-argument `tool_use` block's `"input":{}` in llmclienttest, read Anthropic's structured error code into `ProviderError.Type` and map its spend-limit and billing codes to `ErrDenied`, and reword and rewrap `ErrDenied`'s godoc. Update the README, `docs/llm.md` and design.md (decisions 2 and 3, Review fixes). Done when the new tests fail before the fix and pass after.
- [x] 9.2 Re-run 4.1–4.3 after the last edit. Done when all pass.

## 10. Implementation review round 6

- [x] 10.1 Write failing tests, then give `ProviderError` a `Code` beside `Type` (known codes first, an unknown one as the bare type), export `ErrInvalidRequest`, check `AnthropicToolUse`'s arguments, pick `OpenAIError`'s type by status, add the `ProviderError.Error` and `Unwrap` README rows, and quote real messages in `docs/llm.md`. Update the READMEs, the spec delta and design.md (decisions 2 and 3, Deviations, Review fixes). Done when the new tests fail before the fix and pass after.
- [x] 10.2 Re-run 4.1–4.3 after the last edit. Done when all pass.

## 11. Implementation review round 7

- [x] 11.1 Write failing tests, then keep the type of an OpenAI-compatible mid-stream error with a numeric code, send type `insufficient_quota` for `OpenAIError`'s quota and spend codes, fix `docs/llm.md`'s classifier order, name `ErrInvalidRequest` in the godocs, fix the README categories rows, add `EmbeddingModel.Embed`'s `ProviderError` note and rewrap `classify`'s comment. Record them in design.md. Done when the new tests fail before the fix and pass after.
- [x] 11.2 Re-run 4.1–4.3 after the last edit. Done when all pass.

## Workflow follow-up

- Archive the change on its branch, recording deviations and review fixes in design.md and checking `docs/llm.md` against the flagged rationale.
