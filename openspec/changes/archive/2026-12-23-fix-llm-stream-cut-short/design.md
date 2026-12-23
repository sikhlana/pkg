# Design

## Context

See proposal.md for why. A provider's `Stream` reads server-sent events until its SDK's iterator stops, then returns the SDK's error, if any. What the SDK reports depends on how the response ended, checked against the openai provider with a local server that sends one piece and stops:

| How the response ends | What Stream returns today | Fault category |
|---|---|---|
| Connection dropped, HTTP/1.1 chunked | unexpected EOF | none |
| Stream reset, HTTP/2 | stream error, INTERNAL_ERROR | none |
| Clean end, no finish reason | nil, empty Stop | none |
| [DONE], no finish reason | nil, empty Stop | none |

An HTTP/1 response with neither a length nor chunking ends when its connection closes, so net/http's body reader takes a connection closed early for a clean end, the third row. That case is read from net/http's source, not run.

The anthropic provider returns the same nil and empty `Stop` for a clean end before `message_delta` carries a stop reason.

openai-go ends its iterator the same way for `[DONE]` and for the end of the body, so a provider can't tell the two apart. `StreamResult.Stop` is documented as empty "when the provider reported none", so today's result isn't wrong by its own contract; the contract is what hides the failure.

`Embedder.Embed` is the precedent for a check on a provider's result: core runs `matchInputs` on every model's answer and fails with `ErrEmbeddingMismatch`, whatever the provider.

## Goals / Non-Goals

**Goals:** a caller that checks only the error never takes half an answer for a whole one; one rule for every provider.

**Non-Goals:**

- **Retrying or resuming the stream.** The caller already has the pieces, so only the caller knows whether to start again.
- **`Client.Complete`.** Its answer is one JSON body, which doesn't decode when it's cut off, so an empty `Stop` there only means the host left the finish reason out.
- **Giving the new sentinel to a drop the HTTP client reports.** It already fails, and its own error says more.
- **An answer in `testing/llmclienttest` for a stream that ends unfinished.** A test that needs one scripts the body through `testing/httpclienttest`.

## Decisions

### 1. Core checks the result, not each provider

`Client.Stream` checks the `StreamResult` a model returns with a nil error, before classifying and recording, as `Embed` does with `matchInputs`. A failure is therefore recorded and labelled like any other, and an app's own provider gets the rule without implementing it.

Checking in each provider was rejected: it's the same condition written twice, and a custom provider with the same gap would keep it.

### 2. Unfinished means neither Stop nor FinishReason

A stream is finished when its result has a `Stop` or a `FinishReason`. Both built-in providers set the two together, from the event that ends the answer. Accepting `FinishReason` alone keeps a custom provider that reports only its host's own reason working. `Model.Stream`'s godoc states the contract: a nil error with neither set means the answer didn't finish.

An unknown finish or stop reason still maps to `StopEnd` in both providers, so a reason added by a provider later doesn't fail the stream.

### 3. A host that never sends a finish reason fails too

Nothing in such a response reliably says whether the answer is whole, so llmclient can't accept a whole one and catch a cut one. Failing is the safer reading: a host that never sends a finish reason fails on the first call, where a developer sees it, while a silent cut shows up in what a user was told.

A caller that knows its host does this matches `ErrStreamIncomplete` and keeps the text it was handed. The call is still recorded as failed: core records it before the caller sees the error, so for such a host every stream has an error span, an `error.type` and a recorder call with the sentinel.

Rejected:

- **A setting that turns the check off.** It would bring the bug back for every stream of that client. Without it such a host's calls stay recorded as failed, but the caller can still keep the text.
- **Treating `[DONE]` as finished.** openai-go doesn't expose it, and a server can send it after an answer it didn't finish: a vLLM user reported streams that stopped at the start of a tool call, then sent `[DONE]` with no finish reason ([vllm-project/vllm#27572](https://github.com/vllm-project/vllm/issues/27572)).
- **Treating OpenAI's usage chunk as finished.** OpenAI sends it last, but a compatible host may put usage on any chunk and the provider takes it from whichever has it, so it doesn't show that the answer finished. Anthropic sends usage at the start.

### 4. A new sentinel with no fault category

`ErrStreamIncomplete`, "stream ended before the answer finished", joins `errors.go`. It has no category, for the reason `ErrNoChoices` has none: the provider misbehaved on one call, and a retry may well succeed. It also matches how a dropped connection is treated, so the same outage gets the same handling however the gateway closes its response. queue retries an uncategorised failure with backoff, up to the policy's `MaxAttempts`.

Rejected:

- **Reusing `ErrTruncated`.** That's an answer that hit its output cap. It's Input, so queue would dead-letter a message that a retry would have handled.
- **`ErrProviderUnavailable`.** Its category is Unavailable, which says the provider reported an outage. Nothing was reported here, and the dropped connection beside it would still carry no category.

### 5. Its own error.type

`errorType` maps the sentinel to `stream_incomplete`, so a gateway that starts cutting streams shows up on the span and the duration metric under its own label rather than as `_OTHER`.

## Risks / Trade-offs

- [A host or custom provider that never reports how an answer stopped fails every stream after the upgrade, and each call is recorded as failed even when the caller keeps the text] → the README's upgrade note for 0.4.0 says both and how to keep the text; the minor bump marks the behaviour change.
- [A queue handler that returns the error has its message retried up to `MaxAttempts`, 5 by default, then dead-lettered or dropped, and each attempt is a full model call] → right for a stream cut once, wasted on a host that never reports a finish; the upgrade note tells a handler using such a host to match the sentinel instead of returning it.
- [The caller has already shown the pieces when the error arrives] → true of every mid-stream failure today; the README's Stream row says the pieces handed over are only part of the answer.

## Migration Plan

One pull request, llmclient 0.4.0, titled `fix(llmclient): fail a stream that ends before its answer finishes`. No `!`: no export is removed or changed.

## Docs rollup at archive

Into `docs/llm.md`:

- Decisions 1 and 2: a sentence in "The client: one path for every model call", where it lists what core does around every Model, saying core also judges whether a stream finished, so a custom provider must report a `Stop` or a `FinishReason`.
- Decisions 3 and 4: beside the paragraph on why `ErrNoChoices` and `ErrEmbeddingMismatch` stay uncategorised.

## What happened

Implemented as designed, in one pull request. The implementation review found nothing to fix in the change.

Two small differences from the text above:

- The README's Stream row says the pieces handed over "may be only part of the answer", not "are only part", since a host that never sends a finish reason may have sent all of it.
- The openai tests' `sse` helper now builds on a new `unmarked` helper that leaves out `[DONE]`; its output is unchanged.

The rationale is in `docs/llm.md`, under "The client: one path for every model call" and "Failures carry a fault category".

Open follow-up: the openai provider maps every finish reason it doesn't know to `StopEnd` (Decision 2), which includes `abort`. vLLM's source says pausing its engine aborts in-flight requests by default and returns partial results with that reason, so such a stream, or a `Complete` answer, still passes for a finished one. A local server that ends a stream with `abort` confirmed it for `Stream`; it wasn't tried against a running vLLM.
