# Design

## Context

See proposal.md for why.

**llmclient 0.1.0 errors:**
- It returns plain `errors.New` sentinels, wrapped with context. Core returns some of them (`ErrInvalidAnswer`, `ErrTruncated`, `ErrEmptyFinalMessage`, `ErrStreamOnly`, call-time `ErrUnsupportedSetting`). The provider packages return the others (`ErrContentFiltered`, `ErrNoChoices`, the openai index checks behind `ErrEmbeddingMismatch`).
- Its providers pass the SDKs' `*openai.Error` and `*anthropic.Error` through unchanged.
- Every call's error goes to `end(outcome{err})`, which feeds the Recorder and the span, whose `error.type` comes from `errorType` in `usage.go`.

**The SDKs:**
- Both retry 408, 409, 429 and 5xx, Anthropic's 529 included, up to `max_retries`, unless a response carries `x-should-retry: false`.
- Mid-stream errors don't carry a real status. Anthropic's SSE `error` event becomes an `*anthropic.Error` whose `StatusCode` is the stream's 200, with the error type in its body (`overloaded_error`, `rate_limit_error`, `api_error`). OpenAI's is an `*ssestream.StreamError` with no status.

**faults:**
- A fault reports `Category()` and `FaultCode()`.
- `queue`'s handler dead-letters an error whose category is known and not transient, and requeues everything else.
- The store fault modules wrap third-party driver errors, never repeat the server's text in a message, and test that no fault method shares a name with an httpproblem interface.

**testing/httpclienttest** already provides:
- a `Fake` with patterns, scripted `Sequence` answers, `Status`, `Body`, `Value`, `WithHeader`, `FailedConnection` and `Delay`;
- request recording;
- failure on unscripted (stray) requests;
- two ways to wire it: `Fake.Option` decorates the named httpclient client under fx, and `Fake.Transport` serves a client built without fx.

## Goals / Non-Goals

**Goals:**
- `faults.CategoryOf` and `faults.CodeOf` work on every per-call failure llmclient categorises, with no SDK import on the caller's side.
- Every existing `errors.Is` match on a sentinel, and `errors.AsType` on an SDK error, keeps working.
- The recorder and span see the same classified error the caller does.

**Non-Goals:**
- **A separate llmfaults module.** llmclient categorises its own errors (Saif, explore).
- **Retrying inside llmclient** on these categories. The SDKs already retry.
- **A second fake server.** llmclienttest builds on httpclienttest (Saif, proposal review).

## Decisions

### 1. Classification in one place, in core

Core runs one classifier over every error a `Model`'s `Complete`, `Stream` or `Embed` returns, and over core's own call-time sentinels, before the error reaches `end()`. So the recorder, the span and the caller all see the classified error.

The classifier checks the chain in order, and the first match wins:
1. A sentinel already in the chain. For example the openai provider's `ErrContentFiltered` for a prompt-side filter, even when a `*ProviderError` sits beneath it. A sentinel always beats the status table.
2. A `*ProviderError`, mapped by its status, or by its error type when the status isn't an error status (decision 3).
3. Anything else, which passes through uncategorised.

It wraps the error in an unexported `fault` that carries the sentinel, a fault code and a category, and keeps the cause.
- `Error()` is the existing message with the fault code appended. Only the provider's HTTP body is ever left out (decision 4).
- `Unwrap() []error` returns the sentinel and the cause, so `errors.Is(err, sentinel)` and `errors.AsType` on the cause, SDK errors included, both work.

Provider packages never build faults. They return sentinels and `ProviderError`s, and core does the rest, so a custom provider gets categories the same way.

Alternative considered: making each sentinel a typed error carrying its category. It changes the sentinels' types and breaks `errors.Is` on the existing values.

### 2. Categories

**Categorised:**

| Error | Fault code | Category |
|---|---|---|
| `ErrContentFiltered` (Complete, Stream, OpenAI's prompt-side 400) | `CONTENT_FILTER` | Input |
| `ErrInvalidAnswer` | `INVALID_ANSWER` | Input |
| `ErrTruncated` | `TRUNCATED` | Input |
| call-time `ErrEmptyFinalMessage`, `ErrUnsupportedSetting`, `ErrStreamOnly` | `INVALID_REQUEST` | Input |
| `ErrRejected` (400, 413, 422, other unmapped 4xx) | the status | Input |
| `ErrModelNotFound` (404) | `404` | Unavailable |
| `ErrDenied` (401, 403) | the status | Unavailable |
| `ErrRateLimited` (429) | `429` | Capacity |
| `ErrOverloaded` (Anthropic 529) | `529` | Capacity |
| `ErrProviderTimeout` (408) | `408` | Timeout |
| `ErrProviderUnavailable` (409, other 5xx) | the status | Unavailable |

**Left uncategorised** (no category, so the queue requeues up to its delivery limit):
- **Startup errors:** `ErrUnknownProvider`, `ErrDuplicateProvider`, `ErrInvalidName`, `ErrEmptyAPIKey`, build-time `ErrUnsupportedSetting`. They fail startup, so no message handler sees them.
- **`ErrNoChoices` and `ErrEmbeddingMismatch`.** Both are the provider misbehaving on one call. `Embed` does run per message, so a mismatch is a per-call outcome, not a startup one. A retry may well succeed, and a wrong category is worse than none.
- **Everything else:** context cancellation and deadlines, errors returned from a stream's `onDelta` callback, and transport errors that aren't provider responses.

**Outages requeue rather than dead-letter** (Saif: 401 and 403 in explore, 404 in proposal review). A revoked key, a retired model or a wrong `base_url` path fails every message in flight. Dead-lettering would permanently fail messages that did nothing wrong, so these are Unavailable. Their own sentinels and status codes keep them identifiable in logs and alerts.

409 is Unavailable too, because both SDKs treat it as retryable.

**`ErrInvalidAnswer` is Input on purpose** (Saif, proposal review). The client has already retried once with the violations, and a third attempt through a requeue costs a full call and rarely helps.

**Naming:** the `Provider` prefix appears only where the bare word would clash with something else. `ErrProviderUnavailable` because "unavailable" is also a `faults.Category`; `ErrProviderTimeout` because a bare `ErrTimeout` reads like the context deadline. The other names don't clash.

### 3. ProviderError

`ProviderError{Provider string, StatusCode int, Type string, Err error}` is exported, so the subpackages and custom providers can build it.
- `Type` is the provider's error type or code when it reports one, such as Anthropic's `overloaded_error` or OpenAI's `content_filter`.
- `Err` is the SDK error, returned by `Unwrap`.
- `Error()` names the provider, the status and the type, never the body.

How the classifier reads it:
- **An error status** (4xx or 5xx) maps through the table in decision 2.
- **Any other status** is a mid-stream error delivered over a 200, so it maps by `Type`:
  - `overloaded_error` gives `ErrOverloaded`;
  - `rate_limit_error` gives `ErrRateLimited`;
  - `api_error`, or any other type, gives `ErrProviderUnavailable`.
- **OpenAI's `*ssestream.StreamError`** has no status. The openai provider wraps it as `ProviderError{StatusCode: 0, Type: <its code when present>}`, which maps by type the same way.

The openai provider returns `ErrContentFiltered` wrapping the `ProviderError` for a 400 whose code is `content_filter`. By decision 1's ordering that is content-filtered, not rejected.

### 4. Messages carry no provider body

A fault's message keeps today's text, such as "temperature on provider openai", or the violations under `ErrInvalidAnswer`. It appends the fault code, and never includes the provider's HTTP body, which can repeat the prompt.

The violations stay in `ErrInvalidAnswer`'s message, because they describe the model's own answer, are what the caller logs, and are already the retry text. They come from llmschema, which never quotes the provider's body.

The SDK error stays reachable through `errors.AsType` for a caller who needs the body.

A test asserts that neither `fault` nor `ProviderError` has a method named like an httpproblem interface's, as the store fault modules check, so an unhandled error in an HTTP handler never publishes the provider's status. That covers `StatusCode()`, `Code()`, `Type()`, `Detail()` and the rest.

### 5. Recording sees the classification

Because the classifier runs before `end()`, `errorType` reports the new failures by name instead of `_OTHER`: `rate_limited`, `overloaded`, `denied`, `model_not_found`, `rejected`, `provider_unavailable` and `provider_timeout`. The README's error-type list is updated with them.

### 6. testing/llmclienttest on httpclienttest

llmclienttest exports provider-shaped answers for an `httpclienttest.Fake`, plus the path patterns to register them under. It runs no server and keeps no recorder of its own.
- **Path patterns:** `OpenAIChat` (`POST /v1/chat/completions`), `OpenAIEmbeddings` (`POST /v1/embeddings`) and `AnthropicMessages` (`POST /v1/messages`). They match the paths each provider's default base URL produces (`https://api.openai.com/v1/`, `https://api.anthropic.com`).
- **OpenAI answers:** `OpenAIText`, `OpenAIToolCalls`, `OpenAIStream` (SSE ending with usage), `OpenAIRefusal`, `OpenAIEmbedding`, and `OpenAIError(status, code)`, with OpenAI's error body.
- **Anthropic answers:** `AnthropicText`, `AnthropicToolUse`, `AnthropicStream`, `AnthropicRefusal`, and `AnthropicError(status, type)`, with Anthropic's error body.
- **`AnthropicStreamError(type)`:** a stream that ends with an SSE `error` event.
- **Usage:** `Usage(input, output)` is an option passed to each success builder, for example `OpenAIText("ok", llmclienttest.Usage(10, 2))`, because an `httpclienttest.Answer` can't be changed once built.

Every error answer carries `x-should-retry: false`, so the SDKs' own retries don't use up a one-shot script. A consumer scripting a retry uses `httpclienttest.Sequence`. Recording and stray failures are httpclienttest's: `Fake.Requests` and the decoded bodies give what the client sent.

A consumer wires the fake the usual two ways:
- under fx, with `fake.Option()` for the client's name;
- without fx, with `llmclient.New(Params{HTTPClient: &http.Client{Transport: fake.Transport(nil)}, ...})`.

The client's `base_url` must be empty, or keep the provider's default path (`/v1` for openai, none for anthropic), so its requests match the patterns. Test configs should set `max_retries: 0`. An unscripted request gets httpclienttest's transport error with no response, which openai-go retries as a connection error, so without it every stray repeats with backoff waits.

llmclienttest depends on httpclienttest and the standard library, not on llmclient, so it ships beside llmclient 0.2.0. Its own tests drive the fake with plain `net/http` clients over `fake.Transport`.

## Risks / Trade-offs

- **An extra wrapper on every categorised error.** → Tests assert `errors.Is` on each sentinel and `errors.AsType` on the SDK error still match.
- **A custom provider returning raw errors gets no category for provider failures.** → `ProviderError` is documented as the way.
- **Unavailable covers outages and auth or config faults (401, 403, 404).** → Their sentinels and codes keep them apart in dashboards.
- **llmclienttest brings httpclient, httpnegotiation and fx into consumers' test dependencies, through httpclienttest.** → They're already llmclient's own dependencies.

## Migration Plan

Both release in one PR: llmclient 0.2.0, which is additive (existing matches keep working), and llmclienttest 0.1.0.

At archive, the durable rationale rolls into `docs/llm.md` (decisions 1–5, and why there's no llmfaults module). `docs/faults.md`'s "Translation is explicit" section gains the llmclient exception. The tasks write both, so the archive only checks them. The `faults` package godoc stays worded for stores.
