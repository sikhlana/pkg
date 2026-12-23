# Proposal

## Why

`Client.Stream` returns a nil error when the provider's response ends cleanly before the answer does. A gateway or proxy that closes its response after losing the upstream leaves the caller with half an answer, such as `The refund limit is`, and nothing but an empty `Stop` to say so, which reads as "the provider reported none". Both built-in providers behave this way. A connection dropped partway through a chunked or HTTP/2 response already fails; what gets through is a response that ended early but looks complete to the HTTP client.

LiteLLM ([BerriAI/litellm#46542](https://github.com/BerriAI/litellm/issues/46542)) and Laravel Go ([laravel/go-framework#781](https://github.com/laravel/go-framework/issues/781)) had a similar bug: both reported such a stream as finished with `stop`.

## What Changes

- A stream that ends with no error and no report of how the answer stopped fails with a new sentinel, `ErrStreamIncomplete`. The pieces already handed to the callback stay handed, and the result still carries the usage and model that arrived.
- The rule is the same for every provider, an app's own included.
- The failure is recorded like any other: the recorder receives the sentinel, and the span and duration metric carry an `error.type` of `stream_incomplete`.
- It carries no fault category, as a dropped connection doesn't.
- **Behaviour change:** a host that never sends a finish reason, or an app's own provider that reports neither a stop nor a finish reason, now fails every stream it used to complete. A caller that knows its host does this can match the sentinel and keep the text, though the call is still recorded as failed.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `llmclient`: adds a requirement that a stream ending unfinished fails, and lists incomplete streams among the failures that carry no fault category.

## Impact

- `llm/llmclient`: its exported API gains `ErrStreamIncomplete`, and `Client.Stream` returns it where it returned nil. No config or settings change and no new dependency. A new export takes a minor bump: 0.3.0 to 0.4.0.
- No other module changes. `testing/llmclienttest`'s stream answers already end with a finish reason, so tests built on it keep passing.
- One pull request.
