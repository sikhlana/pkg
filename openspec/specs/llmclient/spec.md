# llmclient Specification

## Purpose

Gives services named clients for one model on one host, over providers registered by name, with completion, streaming, structured answers validated against their schema, embeddings, usage recorded for every call, client-side pacing and rotating API keys.

## Requirements

### Requirement: Clients are named and built from their spec

An app SHALL declare a client by name with a constructor returning its spec: its operator config and developer settings. The config's `provider` SHALL pick a registered provider, and `model` SHALL name the model every call sends. A missing model, an invalid client name, or an unregistered provider SHALL fail startup with an error matching an exported sentinel and naming the client. A client name declared twice SHALL fail startup naming the client. Building a client SHALL make no network call.

#### Scenario: Provider chosen by config
- **WHEN** a client's config names `anthropic` and the anthropic provider is registered
- **THEN** the client sends its calls through the anthropic provider with the configured model

#### Scenario: Unregistered provider
- **WHEN** a client's config names `gemini` and only `openai` and `anthropic` are registered
- **THEN** startup fails with the undeclared sentinel, naming the client, `gemini` and the registered providers

#### Scenario: Developer keys in a config file
- **WHEN** an app loads a client config file that sets `max_output_tokens`
- **THEN** loading fails with configloader's unknown-keys error, naming `max_output_tokens`

#### Scenario: A client named after its provider
- **WHEN** client `anthropic`'s config names the provider `anthropic`, which is registered
- **THEN** startup succeeds, and the client sends its calls through the anthropic provider

### Requirement: Settings never come from the environment

No client setting SHALL come from a provider SDK's environment variables (such as `OPENAI_BASE_URL`, `OPENAI_CUSTOM_HEADERS` or `ANTHROPIC_AUTH_TOKEN`); an empty base URL SHALL mean the provider's production endpoint.

#### Scenario: SDK environment ignored
- **WHEN** `OPENAI_BASE_URL` and `OPENAI_CUSTOM_HEADERS` are set in the environment and a client's config sets neither
- **THEN** the client sends to the configured or production endpoint, without those headers

### Requirement: Providers register by name

A provider SHALL be registered by name, and the built-in `openai` and `anthropic` providers SHALL register the same way, so a consumer's own provider behaves as the built-ins do: usage recording, telemetry, pacing and structured answers apply to it unchanged. Registering a name twice SHALL fail startup with an exported sentinel, even when no client is declared.

#### Scenario: Custom provider
- **WHEN** an app registers its own provider as `local` and a client names it
- **THEN** calls through that client reach the app's provider, and their usage is recorded as for a built-in provider

#### Scenario: Duplicate provider
- **WHEN** two providers are registered as `openai`
- **THEN** startup fails with the duplicate-provider sentinel

### Requirement: Provider settings are checked at startup

Each provider SHALL validate its own settings when the client is built: the shared ones it can't honour, and those in its own `options`. A setting the provider can't honour SHALL fail startup with an error matching an exported sentinel, naming the setting and the provider, rather than being dropped or failing on the first call.

#### Scenario: Thinking on OpenAI
- **WHEN** a client for `openai` sets the anthropic-only `thinking` option
- **THEN** startup fails with the unsupported-setting sentinel naming `thinking` and `openai`

### Requirement: Completion

Completing a request SHALL return the answer's text, any tool calls with their arguments, how the answer stopped (`end`, `length`, `tool_calls`, `content_filter`, or empty when unreported, the same for every provider), and the call's token usage, cached input counted within input. A request whose last message is empty SHALL fail with an exported sentinel before anything is sent. A non-streaming call SHALL be bounded by the client's timeout, defaulting to 10 minutes.

#### Scenario: Text answer
- **WHEN** a request asks a question and the model answers in text
- **THEN** the response carries the text, a stop of `end`, and input and output token counts

#### Scenario: Empty final message
- **WHEN** a request's last message is whitespace with no images
- **THEN** it fails with the empty-message sentinel and the provider receives nothing

### Requirement: Refusals keep their usage

When a provider declines to answer (a content-filter stop or a refusal), the call SHALL fail with an error matching an exported sentinel, and the response SHALL still carry the usage, since the call was billed.

#### Scenario: Refusal
- **WHEN** the provider refuses a request after reading 120 input tokens
- **THEN** the call fails with the content-filtered sentinel and the response's usage reports 120 input tokens

### Requirement: Streaming

Streaming a request SHALL hand each piece of answer text to the caller's callback in order, then return how the answer stopped and its usage, reporting whether the provider sent any usage. An error from the callback SHALL stop reading and be returned. The client's timeout SHALL NOT apply to a stream. A client built stream-only SHALL refuse to complete with an exported sentinel.

#### Scenario: Pieces in order
- **WHEN** the provider streams `Hel`, `lo`
- **THEN** the callback receives `Hel` then `lo`, and the result reports a stop of `end`

#### Scenario: Callback stops the stream
- **WHEN** the callback returns an error on the first piece
- **THEN** streaming stops and returns that error

#### Scenario: Refusal mid-stream
- **WHEN** the provider refuses partway through a stream
- **THEN** streaming fails with the content-filtered sentinel and the result carries the usage that arrived

#### Scenario: Long stream not cut
- **WHEN** a stream runs longer than httpclient's default request timeout
- **THEN** it completes, since neither the client's timeout nor an HTTP timeout applies to it

### Requirement: Structured answers

Asking for a structured answer of type `T` SHALL:
1. use the schema the caller built when one is given, otherwise build `T`'s;
2. send it in the provider's wire form;
3. validate the answer against the full schema;
4. decode it into `T`, as protojson when `T` is a proto message.

A schema that can't be built or shaped SHALL fail before anything is sent. An answer cut off at the output cap SHALL fail at once with an exported sentinel, without a retry.

#### Scenario: Valid answer decoded
- **WHEN** a structured answer is asked for a struct with a `summary` field and the model answers `{"summary":"ok"}`
- **THEN** the call returns the struct with `Summary` set to `ok`

#### Scenario: Unshapeable type
- **WHEN** a structured answer is asked for a type holding a map field
- **THEN** it fails with llmschema's open-object error and the provider receives nothing

#### Scenario: Caller's schema with runtime enum
- **WHEN** the caller builds the schema with an enum of categories loaded at runtime and the model answers outside it
- **THEN** validation uses the caller's schema, and the violation names the category

#### Scenario: Proto answer
- **WHEN** a structured answer is asked for a proto message with a schema from `FromProto`
- **THEN** the valid answer is decoded with protojson into the message

#### Scenario: Truncated answer
- **WHEN** the answer stops at the output cap
- **THEN** the call fails with the truncated sentinel and no second request is sent

### Requirement: One retry on violations

When a structured answer violates its schema, or passes it but fails to decode, the client SHALL ask once more. The retry carries the failed answer and a message listing every violation, worded so the model can correct it. If the retry also violates the schema, the call SHALL fail with an exported sentinel wrapping the violations. A transport or provider error SHALL NOT trigger this retry. The returned usage SHALL sum both attempts.

#### Scenario: Fixed on retry
- **WHEN** the first answer misses a required field and the second is valid
- **THEN** the call returns the decoded value, the second request carries the first answer and the violation, and the usage sums both calls

#### Scenario: Proto oneof set twice is retried
- **WHEN** a proto answer sets two members of a oneof and the retry sets one
- **THEN** the first answer's decode error is sent as the retry message, and the call returns the decoded message

#### Scenario: Still invalid
- **WHEN** both answers miss a required field
- **THEN** the call fails with the invalid-answer sentinel, and the violations are reachable from the error

### Requirement: Every attempt's usage is recorded

Every model call, retries, refusals and failures included, SHALL be recorded before its error is handled:
- an OpenTelemetry client span and gen_ai token-usage and duration metrics, through the injected providers and never OpenTelemetry's globals;
- the app's recorder, when provided, given the call's context values and what the call was, used and returned.

The recorder's context SHALL stay usable after cancellation, and a recorder SHALL NOT be able to fail the call.

#### Scenario: Failed call recorded
- **WHEN** a call is refused by the provider and the app provides a recorder
- **THEN** the recorder receives the call with its usage and the content-filtered error, and a span records the failure

#### Scenario: Tenant from context
- **WHEN** the app puts a tenant into the call's context and provides a recorder
- **THEN** the recorder receives that context, so it can attach the tenant

#### Scenario: Cancelled call still metered
- **WHEN** a call's context is cancelled mid-call
- **THEN** the recorder receives a context that isn't cancelled and still carries the tenant

### Requirement: Requests are paced per client

A client configured with a request rate SHALL space its calls so they don't exceed that rate, waiting rather than failing, and stopping the wait when the call's context ends. A client with no rate configured SHALL not pace.

#### Scenario: Paced burst
- **WHEN** a client limited to 60 requests per minute makes 3 calls at once
- **THEN** they reach the provider about a second apart

### Requirement: HTTP goes through httpclient

Each client's HTTP SHALL go through an http/httpclient client of the same name, built from the HTTP config and HTTP settings in the client's spec, so httpclient's TLS, middleware and instrumentation apply. An overall HTTP timeout set in the client's HTTP settings SHALL be refused at startup with the unsupported-setting sentinel, since the client's own timeout bounds calls.

#### Scenario: Middleware applies
- **WHEN** an app registers httpclient middleware for the client's name
- **THEN** every request the provider sends passes through that middleware

#### Scenario: An HTTP timeout
- **WHEN** a client's HTTP settings set an overall timeout of 30s
- **THEN** startup fails with the unsupported-setting sentinel, naming the client and `Settings.HTTP.Timeout`

### Requirement: API keys rotate without a restart

A client whose API key is given as a file SHALL send the file's current contents within the reload interval after the file changes, without a restart.

#### Scenario: Rotated key
- **WHEN** the key file is replaced while the app runs
- **THEN** calls after the reload interval carry the new key

### Requirement: Embeddings

An app SHALL be able to declare a named embedding client for any provider whose model can embed, built from a spec as a client is, with the same HTTP, key handling, usage recording, pacing and provider choice. A provider whose model can't embed (`anthropic`, or a custom provider without the capability) SHALL fail startup with the unsupported-setting sentinel.

#### Scenario: Embedding
- **WHEN** an app embeds two texts through an openai embedding client
- **THEN** it receives one vector per text and the usage is recorded

#### Scenario: Provider without embeddings
- **WHEN** an embedding client's config names `anthropic`
- **THEN** startup fails with the unsupported-setting sentinel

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

### Requirement: An unset provider resolves to the only one registered

A client or embedder whose config sets no `provider` SHALL go through the only registered provider. With several registered, an unset `provider` SHALL fail startup, and with none registered a client or embedder SHALL fail startup whatever its `provider` says, each with an error matching an exported sentinel and naming the client.

#### Scenario: One provider registered
- **WHEN** only the anthropic provider is registered and a client's config sets no `provider`
- **THEN** the client sends its calls through the anthropic provider

#### Scenario: Several providers registered
- **WHEN** the openai and anthropic providers are registered and a client's config sets no `provider`
- **THEN** startup fails with the choice-required sentinel, naming the client, `openai` and `anthropic`

#### Scenario: No provider registered
- **WHEN** no provider is registered and a client's config names `openai`
- **THEN** startup fails with the nothing-declared sentinel, naming the client

### Requirement: Names are checked at startup

A client, embedder or provider name that is empty or holds a character other than a lowercase letter, a digit, `-` or `_` SHALL fail startup with an error matching an exported sentinel that carries the name.

#### Scenario: A capital in a client's name
- **WHEN** a client is declared as `Chat`
- **THEN** startup fails with the invalid-name sentinel

#### Scenario: A dot in a provider's name
- **WHEN** a provider is registered as `local.v2`
- **THEN** startup fails with the invalid-name sentinel

### Requirement: A constructor that returns no spec fails startup

A client's or embedder's constructor that doesn't return the module's spec, such as one returning a bare config, SHALL fail startup in every command, without building any client, with an error matching an exported sentinel that names the client.

#### Scenario: A constructor returning a config
- **WHEN** client `chat` is declared with a constructor returning a config rather than a spec, and a command doesn't inject `chat`
- **THEN** that command's startup fails with an error matching the invalid-build sentinel, naming `chat`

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
