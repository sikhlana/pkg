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
| call-time `ErrEmptyFinalMessage`, `ErrUnsupportedSetting`, `ErrStreamOnly`, and any other failure before sending, such as a schema that can't be built, compiled or shaped or tool parameters that can't be encoded (no sentinel) | `INVALID_REQUEST` | Input |
| `ErrRejected` (400, 413, 422, other unmapped 4xx) | the status | Input |
| `ErrModelNotFound` (404) | `404` | Unavailable |
| `ErrDenied` (401, 402, 403, and OpenAI's `insufficient_quota`, Anthropic's `billing_error` or its spend-limit error codes with any status, mid-stream included) | the status, or the type without an error status | Unavailable |
| `ErrRateLimited` (429) | `429` | Capacity |
| `ErrOverloaded` (Anthropic 529) | `529` | Capacity |
| `ErrProviderTimeout` (408, 504) | the status | Timeout |
| `ErrProviderUnavailable` (409, other 5xx) | the status | Unavailable |

**Left uncategorised** (no category, so the queue requeues up to its delivery limit):
- **Startup errors:** `ErrUnknownProvider`, `ErrDuplicateProvider`, `ErrInvalidName`, `ErrEmptyAPIKey`, build-time `ErrUnsupportedSetting`. They fail startup, so no message handler sees them.
- **`ErrNoChoices` and `ErrEmbeddingMismatch`.** Both are the provider misbehaving on one call. `Embed` does run per message, so a mismatch is a per-call outcome, not a startup one. A retry may well succeed, and a wrong category is worse than none.
- **Everything else:** context cancellation and deadlines, and transport errors that aren't provider responses.
- **A stream's `onDelta` error** comes back exactly as the callback returned it: core marks the callback's errors, and the classifier hands them back unwrapped and unclassified, even when one wraps an llmclient sentinel.

**Outages requeue rather than dead-letter** (Saif: 401 and 403 in explore, 404 in proposal review, 402 in implementation review). A revoked key, exhausted credit, a retired model or a wrong `base_url` path fails every message in flight. Dead-lettering would permanently fail messages that did nothing wrong, so these are Unavailable. Their own sentinels and status codes keep them identifiable in logs and alerts.

409 is Unavailable too, because both SDKs treat it as retryable.

**`ErrInvalidAnswer` is Input on purpose** (Saif, proposal review). The client has already retried once with the violations, and a third attempt through a requeue costs a full call and rarely helps.

**Naming:** the `Provider` prefix appears only where the bare word would clash with something else. `ErrProviderUnavailable` because "unavailable" is also a `faults.Category`; `ErrProviderTimeout` because a bare `ErrTimeout` reads like the context deadline. The other names don't clash.

### 3. ProviderError

`ProviderError{Provider string, StatusCode int, Type string, Code string, Err error}` is exported, so the subpackages and custom providers can build it.
- `Type` is the provider's error type when it reports one, such as Anthropic's `overloaded_error` or OpenAI's `invalid_request_error`.
- `Code` is the provider's error code when it reports one, such as OpenAI's `content_filter` or Anthropic's `error.details.error_code` (read through the SDK's `ErrorCode()`), empty otherwise.
- `Err` is the SDK error, returned by `Unwrap`.
- `Error()` names the provider, the status and the type and code, never the body.

How the classifier reads it:
- **A code it knows** wins over the status and the type: `content_filter` gives `ErrContentFiltered` (code `CONTENT_FILTER`), `rate_limit_exceeded` gives `ErrRateLimited`, and the exhausted-credit and spend-limit codes give `ErrDenied`. A code it doesn't know is treated as the bare type, as the Anthropic SDK advises.
- **An error status** (4xx or 5xx) maps through the table in decision 2.
- **Any other status** is a mid-stream error delivered over a 200, so it maps by `Type`:
  - `overloaded_error` gives `ErrOverloaded`;
  - `rate_limit_error` gives `ErrRateLimited`;
  - `timeout_error` gives `ErrProviderTimeout`;
  - `api_error`, or any other type, gives `ErrProviderUnavailable`.
- **OpenAI's `*ssestream.StreamError`** has no status. The openai provider wraps it as `ProviderError{StatusCode: 0, Type: <its type>, Code: <its code>}`, which maps by code and type the same way.
- **The fault code** is the status for an error status, else `Code`, else `Type`, else `STREAM_ERROR`.

A `ProviderError` whose code is `content_filter` is content-filtered, not rejected, on any provider; the openai provider sends the code, and the classifier, not the provider, makes it `ErrContentFiltered`.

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

## Deviations

Decisions made during implementation that the plan left open, accepted in implementation review round 1:

- **Fault code without an error status.** A `ProviderError` with no error status (a mid-stream error, over 200 or 0) has the provider's error type as its fault code, such as `overloaded_error`, or `STREAM_ERROR` when it reports none. A fault code is the raw code, as SQLSTATE is for the stores, so the table's `429` and `529` apply only to an error status.
- **`llmclienttest.ToolCall{Name, Arguments}`.** Decision 6 named `OpenAIToolCalls` and `AnthropicToolUse` without a signature; they take `[]ToolCall`, since the builders' variadic slot holds the options.
- **How `ProviderError` is filled and worded.** The openai provider sets `Type` to the error's code, or its type when it has no code; for a mid-stream `*ssestream.StreamError` it reads the code (or type) from the event's JSON with encoding/json/v2, adding no dependency. `Error()` reads "provider X answered N: type" for an error status and "provider X reported an error: type" otherwise.
- **`ProviderError.Code`** (review round 6). The plan had one `Type` holding the type or the code; a code the classifier didn't list then lost the type's meaning. `ProviderError` carries both, so a known code is read first and an unknown one falls back to the type.
- **Content filter in the classifier** (review round 6, accepted in round 7). Decision 3 had the openai provider wrap a 400 `content_filter` in `ErrContentFiltered`; the classifier now maps code `content_filter` to `ErrContentFiltered` on any provider, and the openai provider only fills `Code`.
- **`ErrInvalidRequest`** (review round 6). An `INVALID_REQUEST` fault with no other sentinel matches this exported sentinel, so it's matchable with `errors.Is` rather than by its code string.
- **Root README.** Besides llmclienttest's new row, llmclient's row gains "per-call failures carrying a faults category".
- **Noted, not acted on:** when an Anthropic mid-stream error event isn't valid JSON, the SDK falls back to a plain error whose message repeats the event body. It stays uncategorised and outside the no-body rule; no real caller hits it.

## Review fixes

Implementation review round 1 (each with a failing test first, all of which reproduced):

1. **402 is denied, not rejected.** Anthropic's 402 `billing_error` (credit exhausted) fell through to `ErrRejected`/Input, dead-lettering every in-flight message in an account-wide outage. It now maps to `ErrDenied`/Unavailable with code `402` (decision 2 table, README table, core and anthropic status tests).
2. **OpenAI's mid-stream rate limit.** OpenAI reports it with code `rate_limit_exceeded`, which `byType` didn't know, so it became `ErrProviderUnavailable`. `byType` now matches it, and the openai mid-stream test uses the real code instead of an invented `rate_limit_error`.
3. **Anthropic's mid-stream timeout.** `timeout_error` now maps to `ErrProviderTimeout`/Timeout (core and anthropic mid-stream tests).
4. **Prompt-side refusals carry no usage.** `ErrContentFiltered`'s godoc, `Client.Complete`'s, `Model`'s and the openai provider's, and the README, now say usage is returned for an answer-side refusal and is zero for a prompt-side one.
5. **Neutral `ProviderError` wording.** `Error()` said "reported an error mid-stream" for any non-error status, a custom provider's 0 outside a stream included; it now says "provider X reported an error: type". The README and the `StatusCode` godoc say STREAM_ERROR is the code when neither an error status nor a type is known.
6. **`ProviderError.Error` godoc** added, saying it never includes the provider's body.

Implementation review round 2 (each with a failing test first; all reproduced, the stream-callback fault case as "not returned unchanged", since classify already skipped an existing fault but the provider's wrapping stayed):

1. **OpenAI's exhausted quota is denied.** OpenAI answers exhausted credit with a 429 and code `insufficient_quota`, which mapped to `ErrRateLimited`/Capacity. A `ProviderError` with an error status and that type now maps to `ErrDenied`/Unavailable, code the status (`429`), ahead of the status table (openai test, README and decision 2 table, spec scenario).
2. **504 is a timeout.** Anthropic's current error table (platform.claude.com/docs/en/api/errors, read 2026-12-14) lists 504 `timeout_error`, so 504 maps to `ErrProviderTimeout`/Timeout (core and anthropic status tests). The same table says the API also returns `timeout_error` with other statuses, such as a 500 when a request hits the server's time limit before the response starts; that 500 stays `ErrProviderUnavailable` by status, noted, not acted on. It also lists 400 `invalid_request_error` for a spend limit the organisation set and 429 for a tier spend cap, which stay rejected and rate limited; noted, not acted on.
3. **Call-time schema failures are invalid requests.** A schema `Wire` can't shape in `prepare`, and one `Structured` can't build or compile, now come back as an `INVALID_REQUEST`/Input fault with no sentinel, keeping their message and llmschema's sentinels in the chain; nothing was sent, and a retry fails the same way. The fault's `Unwrap` leaves out a nil sentinel.
4. **Stream-callback errors come back unchanged.** Core wraps the caller's `onDelta` so its errors carry an unexported marker; after the provider returns, an error with the marker is replaced by the callback's own error, unclassified, however the provider wrapped it. Tested with a callback error wrapping `ErrTruncated` and with another call's 429 fault.
5. **`ProviderError.Provider`'s godoc** says "the provider's own name", since the built-ins fill their package name.

Implementation review round 3 (finding 1 with a failing test first, which reproduced):

1. **`billing_error` is denied whatever its status.** Only `insufficient_quota` was read before the status table, so an Anthropic `billing_error` sent with a status other than 402 became `ErrRejected`/Input. A `ProviderError` with an error status whose `Type` is `billing_error` now maps to `ErrDenied`/Unavailable, code the status, checked beside `insufficient_quota` (core test at 400, 402 and 429; anthropic test at 400). Anthropic's error table (platform.claude.com/docs/en/api/errors, re-read 2026-12-14) documents `billing_error` with 402 today. Anthropic's 400 `invalid_request_error` whose message says the credit balance is too low stays `ErrRejected`, like the spend-limit 400 noted in round 2: telling it apart would mean matching the provider's message text, which is fragile, and the classifier never reads messages, since they can repeat the prompt.
2. **Test Helpers section.** llmclient's README gains `## Test Helpers` after Usage, linking testing/llmclienttest, as the constitution requires; its example runs under `.scratch/`.
3. **Provider tests follow their source.** Each provider's `providerError` (and openai's `streamErrorType`) moved from `openai.go` and `anthropic.go` into a `faults.go` in its package, so `faults_test.go` tests `faults.go`. The test helpers (`failWith`, `noRetries`, `assertCategory`) moved into each package's `helpers_test.go`.
4. **llmclienttest's Configuration says "None."** The base_url and max_retries guidance moved into Usage.
5. **`[errors.AsType]`** is linked in `ProviderError`'s godoc.

Implementation review round 4 (each with a failing test first; findings 1, 2 and 4 reproduced; the Stream half of finding 1 didn't, see below):

1. **Every pre-send failure is an invalid request.** A tool whose parameters can't be JSON-encoded failed in `prepare` with no category. `Complete` and `Stream` now turn every error `prepare` returns into an `INVALID_REQUEST`/Input fault through `invalidRequest`, which keeps a sentinel's fault where there is one; the schema-shaping case no longer wraps on its own. The Complete test reproduced. The Stream test passed before the fix: `Stream` refuses any tools before `prepare`, with `ErrUnsupportedSetting`, already `INVALID_REQUEST`; it stays as a regression test.
2. **Exhausted credit mid-stream is denied.** `billing_error` and `insufficient_quota` are checked before branching on the status, so they map to `ErrDenied`/Unavailable at any status, mid-stream included; the code is the status for an error status, else the type.
3. **"Every categorisable per-call failure."** docs/faults.md and docs/llm.md no longer say every per-call failure carries a category, and point at the README's uncategorised list.
4. **A mid-stream message names its type once.** A fault's message leaves out the appended code when the message already ends with it (" " + code), so a mid-stream fault reads "provider X reported an error: overloaded_error", not "...: overloaded_error (overloaded_error)". The same rule drops a bare status repeated, as in "provider X answered 429".

Implementation review round 5 (each with a failing test first, which reproduced):

1. **A zero-argument `tool_use` keeps its input.** `AnthropicToolUse` dropped `"input"` for `Arguments` `{}`, since json/v2's `omitempty` omits an empty object; real Anthropic sends `"input":{}`. The field is `omitzero` now, so a text block's nil input stays out (tests for both).
2. **Anthropic's spend-limit error codes are denied.** anthropic-sdk-go v2.21 exposes `error.details.error_code` through `(*Error).ErrorCode()`, and Anthropic's docs and the SDK's code list name codes for a reached spend limit or unavailable billing: `enforced_spend_limit_reached` and `contract_spend_limit_reached` (sent with a 429 `rate_limit_error`, and failing until access resumes), and `linked_organization_spend_limit_reached` and `linked_organization_billing_unavailable` (402). The anthropic provider now sets `ProviderError.Type` to the code when Anthropic sends one, else the type, as the openai provider already prefers the code, and core maps those codes to `ErrDenied`/Unavailable at any status, beside `billing_error` and `insufficient_quota` (anthropic test for each code). The 400 `invalid_request_error` for a spend limit the organisation set, or a credit balance too low, carries no documented error code in the SDK's list or the docs (platform.claude.com/docs/en/api/errors, read 2026-12-14), so it stays `ErrRejected`: only its message text tells it apart, and messages are never matched. Also, the classifier's lookup tables became functions (`sentinelFaults()`, `exhaustedCredit()`) rather than package-level variables, per the no-global-mutable-state rule.
3. **`ErrDenied`'s godoc** matches the README row and wraps at 120 columns.

Implementation review round 6 (failing tests first; all reproduced, the Code-field and ErrInvalidRequest tests as compile failures plus a runtime check of the Anthropic case with the new-field assertions removed):

1. **`ProviderError` carries `Type` and `Code`.** A code replaced the type, so an unlisted code lost the type's meaning (Anthropic's mid-stream `rate_limit_error` with code `ramp_limit_exceeded` became `ErrProviderUnavailable`). Both providers now fill both fields; the classifier reads known codes first (`content_filter`, `rate_limit_exceeded`, the exhausted-credit and spend-limit codes), then the type; the fault code is the status for an error status, else `Code`, else `Type`. `Error()` adds ", code X" after the type. The openai provider no longer wraps a 400 `content_filter` in `ErrContentFiltered` itself: the classifier does it from the code, on any provider. OpenAI's error-code guide (developers.openai.com/api/docs/guides/error-codes, read 2026-12-14) names its billing and spend codes (`credit_balance_exhausted`, `organization_spend_limit_exceeded`, `project_spend_limit_exceeded`, `api_key_spend_limit_exceeded`, `organization_usage_limit_exceeded`, under type `insufficient_quota`), so they joined the exhausted-credit list. Tests: core table (unlisted code under a known type, `billing_error` with an unknown code at 400, known codes under other types, content filter, code alone), and the Anthropic mid-stream `ramp_limit_exceeded` case through the provider.
2. **`AnthropicToolUse` checks its arguments.** Each `Arguments` must be a JSON object; anything else panics with "llmclienttest: AnthropicToolUse: arguments of tool X aren't a JSON object: ...", before `encode` could (tests for invalid JSON, an array and an empty string).
3. **README rows** for `ProviderError.Error` and `ProviderError.Unwrap`.
4. **`ErrInvalidRequest`** is the sentinel for an `INVALID_REQUEST` fault with no other sentinel (schema build, compile or shaping, tool parameter encoding); a call-time refusal with its own sentinel, such as `ErrUnsupportedSetting`, doesn't match it. The fault's `Unwrap` no longer needs a nil-sentinel case.
5. **docs/llm.md quotes real messages**, sentinel prefix and code suffix included.
6. **`OpenAIError` picks the type by status.** OpenAI's error-code guide documents only some types: `invalid_request_error` for a 400, `rate_limit_error` for a 429 slow-down, `service_unavailable_error` for a 503. For the statuses it doesn't document, the type follows the SDK error class's name: `authentication_error` (401), `permission_error` (403), `not_found_error` (404); other 4xx `invalid_request_error`, other 5xx `server_error`.

Implementation review round 7, the final round (failing tests first for findings 1 and 6, both reproduced):

1. **A numeric mid-stream code keeps the type.** json/v2 stops at the first type mismatch, so an OpenAI-compatible host's `{"error":{"code":429,"type":"rate_limit_error"}}` decoded to an empty type and became `ErrProviderUnavailable`/`STREAM_ERROR`. The openai provider reads `code` as a raw `jsontext.Value`, keeping it only when it's a JSON string, so `type` always decodes (openai mid-stream test).
2. **docs/llm.md's classifier order** is sentinel, known code, status, then type without an error status, with the classifier, not the openai provider, turning code `content_filter` into `ErrContentFiltered`.
3. **Godocs name `ErrInvalidRequest`:** `Client.Complete` (and so `Stream`, which fails as Complete does) and `Structured`; the sentinel's godoc says the fault matching it wraps the cause.
4. **README categories table:** the rows without an error status say "the provider's code, or its type without one".
5. **`EmbeddingModel.Embed`'s godoc** says a failure the provider reports is a `*ProviderError`.
6. **`OpenAIError` sends type `insufficient_quota`** for OpenAI's quota and spend codes, as its error-code guide says (llmclienttest test for each code).
7. **`classify`'s doc comment** rewrapped at 120 columns.


## What happened

- Shipped as planned in one tier: llm/llmclient 0.2.0 and testing/llmclienttest 0.1.0. No llmfaults module (Saif, explore).
- The proposal review ran three rounds. The implementation review ran the full seven, ending at the cap, with every finding fixed.
  - **The main shift:** classification grew past the status table. It now reads known codes first, with `ProviderError` carrying `Type` and `Code`, because provider credit, spend-limit and rate-limit signals arrive as codes at varying statuses. The Deviations and Review fixes sections above record each step.
- Open follow-ups, not started:
  - **Live tests:** run llmclient's live tests against real hosts.
  - **Credit balance:** Anthropic's 400 "credit balance too low" stays rejected unless Anthropic adds a structured code for it.
- **The LLM wave is complete:** llmschema, llmprompt, llmclient and llmclienttest.
