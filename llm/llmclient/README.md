# llm/llmclient

Named clients for one model on one host, over providers registered by name: completion, streaming, structured answers validated against their schema with one retry, embeddings, usage recorded for every call, client-side pacing and API keys re-read as they rotate. The openai and anthropic subpackages are the built-in providers, and an app registers its own the same way. [docs/llm.md](../../docs/llm.md) says why it's shaped this way.

## Configuration

One Config per client or embedder. configloader validates it when it loads it; New checks the whole Spec it's handed too, the Config and the Settings, reporting every problem together.

| Field | Type | Description |
|-------|------|-------------|
| provider | string | The registered provider the calls go through, such as openai or anthropic. Unset, the only registered provider; with several registered it's required, and an unset one fails startup with ErrChoiceRequired. A name nobody registered fails startup with ErrUndeclared, naming the registered providers, and a client with no provider registered fails startup with ErrNothingDeclared, whatever this says. |
| model | string | The model every call sends. Required. |
| base_url | string | The provider's endpoint. Empty means the provider's production endpoint; a provider SDK's environment variables, such as OPENAI_BASE_URL, are never read. |
| api_key | configvalue.String | Sent on every call. Takes the key or a file: URI; a file is re-read as it rotates, within configvalue's reload interval, without a restart. A file that's empty when the client is built fails startup with ErrEmptyAPIKey. A rotated file that's empty, such as one read mid-write, is rejected with ErrEmptyAPIKey and logged through the client's logger, and the last good key stays in use. Unset sends none. |
| requests_per_minute | int | Paces the client's calls in this process, waiting rather than failing. A wait that would outlast the call's deadline fails at once with an error matching context.DeadlineExceeded. Zero doesn't pace. |
| http | httpclient.Config | The http/httpclient client the calls go through, under the client's name: its tls, proxy and external keys. See [http/httpclient](../../http/httpclient/README.md) for its fields. |
| options | map | The provider's own settings, below. An unknown key, a value of the wrong type, or a value the provider doesn't take fails startup with ErrUnsupportedSetting naming the setting and the provider. |

The call bound, the SDK's retries, the output cap and the HTTP client's timeouts and pool limits are the developer's, the same in every environment, so they're Settings in the client's Spec, beside its Config, with no mapstructure keys:

| Field | Type | Description |
|-------|------|-------------|
| Timeout | time.Duration | Bounds each non-streaming call, Complete and Embed, across the SDK's retries. Zero means 10 minutes. It never applies to Stream. |
| MaxRetries | *int | The SDK's retry count for rate limits and server errors. Nil leaves the SDK's default; 0 turns its retries off. |
| MaxOutputTokens | int | Caps each answer. Zero leaves the provider's default: none on openai; on anthropic 16000, lowered to the model's non-streaming limit where the SDK knows one. Set it for any anthropic model whose output cap is below 16000, such as claude-3-5-haiku at 8192, or every call fails with a 400. An embedder fails with ErrUnsupportedSetting when it's set. |
| HTTP | httpclient.Settings | The settings of the http/httpclient client the calls go through: its pool limits, dial and handshake timeouts. Its Timeout must be zero: a nonzero one fails startup with ErrUnsupportedSetting. See [http/httpclient](../../http/httpclient/README.md#configuration) for its fields. |

A negative setting fails the client's build, named by its field path, such as Settings.Timeout or Settings.HTTP.DialTimeout. Every problem with a spec is reported at once, as one configvalidator.Errors: the Config's under their keys, the http section's included, and the Settings' under their field paths.

Upgrading to 0.5.0: Structured is a method on the Client, and the function is gone: `llmclient.Structured[T](ctx, c, req)` is now `c.Structured[T](ctx, req)`.

Upgrading to 0.4.0: a stream that ends with no error and no report of how the answer stopped now fails with ErrStreamIncomplete, where `Client.Stream` returned nil. That catches an answer cut short by a gateway that ends its response early. It also fails every stream from a compatible host that never sends a finish reason (a stop reason, for anthropic), and from an app's own provider whose StreamResult sets neither Stop nor FinishReason: have the provider set one when the answer finishes. A caller whose host never sends one matches the error with `errors.Is(err, llmclient.ErrStreamIncomplete)` and keeps the text its callback was handed. The call is still recorded as failed when it does: the span has an error status, the span and the duration histogram carry an error.type of stream_incomplete, and the Recorder's Call has the error. A queue handler that returns the error has the whole call retried, up to the policy's `MaxAttempts`, so one using such a host matches the error instead of returning it.

Upgrading to 0.3.0: `timeout`, `max_retries` and `max_output_tokens` are no longer operator config: each is the Settings field of the same name in Go (`Settings.Timeout`, `Settings.MaxRetries`, `Settings.MaxOutputTokens`), set in code in the client's Spec, and the http section's keys that httpclient 0.5.0 moved, such as `http.max_idle_conns_per_host`, are fields of `Settings.HTTP`. Remove them from config files, where they now fail startup as unknown keys unless the app allows unknown keys, and from the environment, such as `MY_SVC_CHAT_MAX_OUTPUT_TOKENS`: a stale variable is ignored without a word, and the client falls back to its Settings or the defaults. A `ProvideClient`, `ProvideStreamClient` or `ProvideEmbedder` constructor returns an `llmclient.Spec` instead of an `llmclient.Config`, and one still returning a Config fails startup with ErrInvalidBuild; `Params.Config` is `Params.Spec`, and a Provider takes the Spec. An unset `provider` now resolves to the only registered provider instead of failing validation. ErrUnknownProvider is gone: a provider nobody registered fails with ErrUndeclared. Client, embedder and provider names are now lowercase letters, digits, `-` and `_` only: a capital or a dot fails startup with ErrInvalidName.

**Settings never come from the environment.** Neither built-in provider reads its SDK's environment variables: no OPENAI_API_KEY, OPENAI_CUSTOM_HEADERS, ANTHROPIC_BASE_URL or ANTHROPIC_AUTH_TOKEN reaches a request.

**No HTTP timeout.** httpclient's own timeout can't be turned off, and would cut every stream and every slow reasoning call at 30s, so the provider gets a copy of the client with it cleared. Complete and Embed are bounded by Settings.Timeout instead, and Stream by the caller's context. Settings.HTTP.ResponseHeaderTimeout still stops a host that accepts a request and never answers.

### openai options

```yaml
llm:
  provider: openai
  model: gpt-5
  api_key: file:///run/secrets/openai
  options:
    reasoning_effort: none # none, minimal, low, medium, high, xhigh or max; set it on every reasoning model
    organization: org-123  # sent as the OpenAI-Organization header
```

base_url takes any OpenAI-compatible host, such as `https://example.openai.azure.com/openai/v1`. The openai client completes and streams with Chat Completions, and embeds with the embeddings endpoint. SupportsLogprobs and SupportsTemperature are true with no reasoning_effort set, for a model that doesn't reason, and at reasoning_effort none; a reasoning model at any other effort refuses both, so the client refuses them before sending. **Set reasoning_effort explicitly on a reasoning model** such as gpt-5 or the o-series: left unset, the model reasons at its default effort, medium, while the client reports logprobs and temperature as supported, and a request using them fails with the host's 400. A reasoning_effort outside those values fails startup. parallel_tool_calls is sent only when Request.ParallelToolCalls is true, since some reasoning models and compatible hosts refuse it, so false leaves openai at its default, which allows parallel tool calls; anthropic disables them. A refusal under a strict schema, which OpenAI reports with finish reason stop, returns ErrContentFiltered like a content-filter stop. An embeddings answer with an index repeated or outside the inputs fails with ErrEmbeddingMismatch, and an embedder refuses reasoning_effort, which only chat calls take.

### anthropic options

```yaml
llm:
  provider: anthropic
  model: claude-opus-4-5
  api_key: file:///run/secrets/anthropic
  options:
    thinking: adaptive      # adaptive, disabled or between_tools
    reasoning_effort: high  # low, medium, high, xhigh or max
```

A thinking or reasoning_effort no model takes fails startup, and so does thinking disabled or between_tools with reasoning_effort xhigh or max. **Set Settings.MaxOutputTokens for any model whose output cap is below 16000**, such as 8192 for claude-3-5-haiku: the default of 16000 suits current models, and a model or compatible host with a smaller cap refuses every call with a 400. Unset, MaxOutputTokens is 16000, lowered on a client that completes to the model's non-streaming limit where the SDK knows one, such as 8192 for claude-opus-4-0. On a client that completes, a MaxOutputTokens you set fails startup, rather than every call, when it's above that limit or the SDK expects it to take longer than Settings.Timeout, at an hour per 128000 tokens: 16000 fits the default 10 minutes, and a larger cap needs a larger Timeout. A stream-only client skips that check. A Complete's timeout is also the SDK's request timeout, so a Timeout above 10 minutes isn't cut at the SDK's own 10. The anthropic provider can't embed, and supports neither logprobs nor temperature.

### Telemetry

With a trace.TracerProvider or metric.MeterProvider in the graph, or set on Params, every call, each Structured attempt and embedding included, gets a client span named for its operation and model, and the gen_ai.client.token.usage and gen_ai.client.operation.duration histograms; a token sample is recorded only for a type with tokens, so embeddings record no output sample. Their bucket boundaries are the ones the gen_ai conventions advise, with the duration's carried on to 655.36 seconds, past the default Timeout. The span carries gen_ai.operation.name (chat or embeddings), gen_ai.provider.name, gen_ai.request.model, gen_ai.response.model when the provider reports one, the input and output token counts when the provider reported usage, the provider's own finish reason, such as stop or end_turn, as gen_ai.response.finish_reasons (the normalised Stop for a provider that reports none), and on failure an error status and error.type: invalid_answer, truncated, embedding_mismatch, content_filter, no_choices, stream_incomplete, rate_limited, overloaded, denied, model_not_found, rejected, provider_unavailable, provider_timeout, canceled, timeout or _OTHER. The span, the histograms and the Recorder see the error the caller does, its fault category included. Each Structured attempt carries its own outcome, so an answer that fails its schema or decoding is recorded as that attempt's failure. It's the parent of httpclient's HTTP spans, since one call can span several requests through the SDK's retries. Each provider absent is a no-op, never OpenTelemetry's global. The gen_ai names follow OpenTelemetry semantic conventions v1.41.0.

## Exported Members

### llmclient

| Name | Description |
|------|-------------|
| Module | Collects the registered providers and fails startup with ErrDuplicateProvider for a name registered twice, whether or not any client uses it. Doesn't include httpclient.Module, which the app lists itself. |
| ProvideProvider | Registers the Provider a constructor returns under a name, for a client's provider to choose. The built-in providers' Modules register through it. A client may share its provider's name. Fails startup with ErrInvalidName for an invalid name. Further fx annotations apply to the constructor after its own. |
| ProvidersGroup | The group tag ProvideProvider registers into, group:"llmclient:providers". |
| ProvideClient | Provides a client under a name, built with New from the Spec a constructor returns, through the provider its Config's provider names, or the only registered one when it names none. Checks the whole Spec first. Composes httpclient.ProvideClient under the same name from the Spec's http config and HTTP settings, so httpclient's middleware, TLS, proxy and instrumentation apply. Takes the graph's *slog.Logger, trace.TracerProvider, metric.MeterProvider and Recorder when it has them. Fails startup with ErrUndeclared, ErrChoiceRequired or ErrNothingDeclared for its provider, ErrInvalidName, when a name is provided twice, and in every command with ErrInvalidBuild for a constructor that doesn't return a Spec; every failure names the client. Further fx annotations apply to the constructor after its own. |
| ProvideStreamClient | Provides a stream-only client as ProvideClient does: Complete fails with ErrStreamOnly, and the provider skips the checks that guard non-streaming calls. |
| ProvideEmbedder | Provides an embedder under a name as ProvideClient provides a client. Embedder and client names share one namespace. A provider that can't embed, a Settings.MaxOutputTokens, or a provider's chat-only option fails startup with ErrUnsupportedSetting. |
| NameTag | Returns the name tag a client or embedder is provided under: name:"llmclient:client:NAME". |
| New | Builds a client from Params without fx, making no network call. Fails, naming the client, with ErrInvalidName, configvalidator errors for a missing model or a negative setting, every problem with the Spec together, ErrNothingDeclared for no Provider, ErrUnsupportedSetting, or the API key's opening error. |
| NewEmbedder | Builds an embedder from Params without fx, as New builds a client. Fails with ErrUnsupportedSetting when the provider's model can't embed, or for a Settings.MaxOutputTokens or a provider's chat-only option, such as openai's reasoning_effort. |
| Params | What New and NewEmbedder build from: Name, Spec, Provider, HTTPClient, the optional TracerProvider, MeterProvider, Recorder and Logger, and StreamOnly. The Spec's provider names the Provider in telemetry and errors as given, with no resolution, so set it. A nil HTTPClient is built from the Spec's http config and HTTP settings through httpclient, named for the client and instrumented through the providers given, so TLS and proxy come from config, pool settings from the Settings, and nothing from the environment. |
| Client | A named client. Safe for concurrent use. |
| Client.Complete | Sends one call, bounded by the client's timeout, and returns its answer. Fails before sending with ErrStreamOnly, ErrEmptyFinalMessage, ErrUnsupportedSetting for a field the model's capabilities lack, images on an assistant turn, tool parameters that aren't a JSON object or a schema name outside a-z, A-Z, 0-9, _ and - up to 64 characters, or the schema's shaping error. A refusal returns ErrContentFiltered with the usage still set. |
| Client.Stream | Sends one streamed call, hands each piece of answer text to a callback in order, and returns how it ended with the usage. The timeout doesn't apply. Fails before sending as Complete does, and with ErrUnsupportedSetting for tools or logprobs, which a stream can't return. A callback error stops reading and is returned; a refusal returns ErrContentFiltered with the usage that arrived. A stream that ends without saying how the answer stopped returns ErrStreamIncomplete with the usage and model that arrived. After any error, the pieces already handed over may be only part of the answer. |
| Client.SupportsLogprobs | Reports whether the model returns token log probabilities. |
| Client.SupportsTemperature | Reports whether the model takes a sampling temperature. |
| Client.Structured | Asks the client for an answer of a type, validated against its full schema and decoded into it. Uses the request's schema when set, otherwise the type's own, from protobuf.FromProto for a proto message and llmschema.Reflect for anything else, and derives the schema name from the type when none is given. A schema that doesn't compile fails with llmschema.ErrInvalidSchema before anything is sent. A proto message pointer decodes with protojson. Retries once on violations or a decode error, with the failed answer and the violations; fails with ErrInvalidAnswer, ErrTruncated, or at once on a provider error. Returns the usage of every attempt. |
| Embedder | A named embedding client. Safe for concurrent use. |
| Embedder.Embed | Returns one vector per input, in order, and the call's usage, bounded by the timeout. No inputs returns no vectors and zero usage without a call. Fails with ErrEmbeddingMismatch unless the model returned exactly one vector per input. |
| Spec | What a client or embedder is built from: the operator's Config beside the developer's Settings. A ProvideClient, ProvideStreamClient or ProvideEmbedder constructor returns one, Params carries one, and a Provider builds its Model from one. |
| Spec.Config | The client's operator config, as configloader loads it. |
| Settings | A client's developer settings, embedded in its Spec: Timeout, MaxRetries, MaxOutputTokens and HTTP, described under Configuration. Each zero means its default; a negative one fails the build, named by its field path. |
| Config | One client's operator config, above. |
| DefaultTimeout | The bound on each non-streaming call when Settings.Timeout is zero: 10 minutes. |
| Provider | Builds a Model from a Spec and ProviderParams, validating the settings it can't honour and its own options, without a network call. Under fx, the Spec's provider is the resolved name. |
| ProviderParams | What a client hands its Provider: the HTTPClient, with Timeout zero, the APIKey func giving the key's current value, StreamOnly, Timeout, the client's resolved bound on a non-streaming call, and Embedding, set for an embedder so the provider refuses its chat-only settings. |
| Model | What a Provider builds: Complete, Stream, Wire and Capabilities. Complete and Stream receive the request's schema in the wire form Wire returned. A finished Stream sets its result's Stop, its FinishReason or both; a nil error with neither fails the call with ErrStreamIncomplete. |
| Capabilities | The optional request fields a Model takes: Logprobs and Temperature. |
| EmbeddingModel | A Model that embeds. Embedding support is exactly this interface. |
| Request | One call: System, Messages, Schema, Tools, ParallelToolCalls, Logprobs, Temperature and IdempotencyKey. ParallelToolCalls false disables parallel tool calls on anthropic but leaves openai at its default, which allows them. |
| Message | One turn: Role, Text and Images. |
| UserMessage | Returns a user turn of text and images. |
| AssistantMessage | Returns an earlier assistant turn. |
| Role | Who wrote a Message: RoleUser or RoleAssistant. |
| RoleUser | A user turn. |
| RoleAssistant | An assistant turn. |
| ImagePart | One inline image, sent as base64: Bytes, MIME and OpenAI's Detail. |
| Schema | The schema an answer must match: Name and the full Schema. |
| Tool | One tool the model may call: Name, Description and Parameters as a JSON schema, given as JSON text ([]byte, string or jsontext.Value) or a value that encodes to it. Sent as written, except that anthropic adds a type of object to a schema without one, which its API refuses. A Model receives Parameters encoded, as a jsontext.Value. |
| Tool.ParametersJSON | Returns the parameters as JSON: JSON text as written, failing with ErrUnsupportedSetting when it isn't valid, and anything else encoded. Both built-in providers send parameters through it. |
| ToolCall | One call the model asked for: Name and the JSON Arguments. |
| TokenLogprob | One output token's Token and Logprob. |
| Response | One answer: Text, ToolCalls, Usage, Stop, Logprobs, Model, the model the provider reports answering with, and FinishReason, the provider's own finish reason that Stop normalises; each empty when unreported. |
| StreamResult | How a streamed answer ended: Usage, UsageReported, Stop, the provider's FinishReason, and Model, the model the provider reports answering with. With neither a Stop nor a FinishReason, the answer didn't finish, and it comes beside an error. |
| Stop | How an answer ended, the same for every provider; empty when unreported, which fails a stream with ErrStreamIncomplete unless it has a FinishReason. |
| StopEnd | A finished answer. |
| StopLength | An answer cut off at the output cap. |
| StopToolCalls | An answer asking for tool calls. |
| StopContentFilter | An answer the provider declined to give. |
| Usage | A call's InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens and ReasoningTokens. Cache counts are parts of input, and reasoning a part of output, for every provider. |
| Recorder | Receives every model call when it returns, before its error is handled and before its span ends, so it can annotate the span through its context: Structured attempts, refusals, failures and cancelled calls included. A Structured attempt whose answer fails its schema or decoding arrives with ErrInvalidAnswer as its Err, and one cut off with ErrTruncated. Record gets the call's context without its cancellation, runs synchronously and returns nothing. |
| Call | One call as a Recorder receives it: Client, Provider, Model, Operation (chat or embeddings), Usage, Duration (the provider's time, without pacing or Structured's validation), Attempt (1, or 2 for Structured's retry) and Err. |
| AsRecorder | Annotates a constructor or value so it's provided as the app's Recorder. |
| WithRecorder | Supplies a Recorder value. |
| ErrUndeclared | A client or embedder whose config's provider names none registered. Names the client, the provider and the registered providers. fxwiring's sentinel. |
| ErrChoiceRequired | A client or embedder whose config names no provider while several are registered. Names the client and the registered providers. fxwiring's sentinel. |
| ErrNothingDeclared | A client or embedder with no provider registered, whatever its config names, or New and NewEmbedder given no Provider. Names the client. fxwiring's sentinel. |
| ErrInvalidBuild | A ProvideClient, ProvideStreamClient or ProvideEmbedder constructor that doesn't return a Spec, optionally followed by an error, such as one returning a bare Config. Fails startup in every command, naming the client and the types. fxwiring's sentinel. |
| ErrDuplicateProvider | A provider name registered twice. |
| ErrInvalidName | An empty client, embedder or provider name, or one with a character other than a lowercase letter, a digit, - or _. fxwiring's sentinel, so it also matches another module's invalid name. |
| ErrUnsupportedSetting | A setting the client or its provider can't honour: an option another provider takes, a nonzero Settings.HTTP.Timeout, a request field the model lacks, images on an assistant turn, tool parameters that aren't a JSON object, tools or logprobs in a streamed request, an embedder on a provider that can't embed, a schema name outside OpenAI's pattern, or tools in a structured request. Names the setting. |
| ErrContentFiltered | The provider declined to answer. For a refusal of the answer the response or stream result still carries the usage; for a refusal of the prompt itself, such as OpenAI's 400 with code content_filter, the usage is zero. |
| ErrEmptyFinalMessage | A request with no messages, or whose last message has no text and no images. Nothing is sent. |
| ErrNoChoices | The provider answered with no choice. The response still carries the usage. |
| ErrStreamIncomplete | A stream that ended with no error, no Stop and no FinishReason, whatever the provider, so the pieces handed over may be only part of the answer. The result still carries the usage and model that arrived. |
| ErrStreamOnly | Complete on a stream-only client. |
| ErrInvalidAnswer | A structured answer that still violates its schema, or doesn't decode, after the retry. Wraps the *llmschema.ValidationError or the decode error. |
| ErrTruncated | A structured answer cut off at the output cap. Not retried. |
| ErrEmptyAPIKey | A file-backed API key that's empty: at startup it fails New, NewEmbedder and startup; on a rotation it's logged, never returned, and the last good key stays in use. |
| ErrEmbeddingMismatch | An embedding answer without exactly one vector per input, whatever the provider. The usage is still returned. |
| ErrRejected | The provider refused the request with a 400, 413, 422 or another 4xx no other sentinel takes, such as a schema it can't take. |
| ErrModelNotFound | A 404 from the provider: a retired or misspelt model, or a base_url with the wrong path. |
| ErrDenied | A 401, 402 or 403 from the provider, such as a revoked key or exhausted credit, or exhausted credit or a reached spend limit reported with any other status, mid-stream included: OpenAI's insufficient_quota, Anthropic's billing_error, or Anthropic's error codes enforced_spend_limit_reached, contract_spend_limit_reached, linked_organization_spend_limit_reached and linked_organization_billing_unavailable. |
| ErrRateLimited | A 429 from the provider, or a rate-limit error with no error status, such as mid-stream. |
| ErrOverloaded | Anthropic's 529, or an overloaded error with no error status, such as mid-stream. |
| ErrProviderUnavailable | A 409 or another 5xx from the provider, or any other error it reports with no error status, such as mid-stream. |
| ErrProviderTimeout | A 408 or 504 from the provider, or a timeout error with no error status, such as mid-stream. |
| ErrInvalidRequest | A call refused before anything was sent for a reason no other sentinel names: a schema that can't be built, compiled or shaped, or tool parameters that can't be encoded. Wraps the cause, so errors.Is still reaches llmschema's sentinels. |
| ProviderError | A failure the provider reported, without its SDK: Provider, StatusCode, Type (the provider's error type, such as rate_limit_error), Code (its error code, such as content_filter or, for anthropic, error.details.error_code such as enforced_spend_limit_reached; empty when none) and Err, the SDK's own error. A code the client knows is read before the type, and one it doesn't know is treated as the bare type. Without an error status, as for a mid-stream error, its fault code is Code, or Type without one, or STREAM_ERROR when both are empty. Both built-in providers return one for every API error, mid-stream ones included; a custom provider returns one for its own, so its failures get their sentinel and category. |
| ProviderError.Error | Names the provider, the status when it's an error status, and the type and code when there are any, such as "provider anthropic answered 429: rate_limit_error, code enforced_spend_limit_reached". Never the provider's body, which can repeat the prompt. |
| ProviderError.Unwrap | Returns Err, so errors.AsType reaches the SDK's own error, body included. |

### llmclient/openai

| Name | Description |
|------|-------------|
| Module | Registers New as the openai provider through llmclient.ProvideProvider, so a client whose config names openai is built through it, as is one whose config names no provider while openai is the only one registered. |
| New | The openai Provider: Chat Completions and embeddings over openai-go, with the API key applied per call and nothing read from the environment. Fails with llmclient.ErrUnsupportedSetting for an option it doesn't take. |

### llmclient/anthropic

| Name | Description |
|------|-------------|
| Module | Registers New as the anthropic provider through llmclient.ProvideProvider, so a client whose config names anthropic is built through it, as is one whose config names no provider while anthropic is the only one registered. |
| New | The anthropic Provider: the Messages API over anthropic-sdk-go, with the API key sent as the x-api-key header per call, nothing read from the environment and the SDK's own spans off. Fails with llmclient.ErrUnsupportedSetting for an option or value it doesn't take, or, on a client that completes, a Settings.MaxOutputTokens above the model's non-streaming limit or expected to outlast the timeout. |

### Failure categories

Every per-call failure below carries a [faults](../../faults/README.md) category and fault code, read with faults.CategoryOf and faults.CodeOf, while still matching its sentinel, when it has one, with errors.Is and reaching the SDK's error with errors.AsType. queue dead-letters a known category that isn't transient and requeues the rest. Its message is the error's own, with the code appended in brackets unless the message already ends with it, as a mid-stream error's does with its type, and never holds the provider's body, which can repeat the prompt.

| Error | Fault code | Category |
|-------|------------|----------|
| ErrContentFiltered: a refusal, a content-filter stop, or OpenAI's 400 with code content_filter | CONTENT_FILTER | input |
| ErrInvalidAnswer | INVALID_ANSWER | input |
| ErrTruncated | TRUNCATED | input |
| ErrEmptyFinalMessage, ErrStreamOnly, ErrUnsupportedSetting on a call, and ErrInvalidRequest for any other failure before sending, such as a schema that can't be built, compiled or shaped or tool parameters that can't be encoded (the cause, llmschema's errors included, stays in the chain) | INVALID_REQUEST | input |
| ErrRejected | the status: 400, 413, 422 or another 4xx | input |
| ErrModelNotFound | 404 | unavailable |
| ErrDenied | 401, 402 or 403; for exhausted credit or a spend limit (OpenAI's insufficient_quota, Anthropic's billing_error or a spend-limit error code), its status, or the provider's code, or its type without one, mid-stream | unavailable |
| ErrRateLimited | 429; without an error status, the provider's code, or its type without one | capacity |
| ErrOverloaded | 529; without an error status, the provider's code, or its type without one | capacity |
| ErrProviderTimeout | 408 or 504; without an error status, the provider's code, or its type without one | timeout |
| ErrProviderUnavailable | 409 or another 5xx; without an error status, the provider's code, or its type without one (STREAM_ERROR when it reports neither) | unavailable |

A sentinel the provider returned wins over everything else, and a code the client knows wins over the status and the type: content_filter is ErrContentFiltered, so OpenAI's prompt-side content filter isn't ErrRejected; rate_limit_exceeded (OpenAI) is ErrRateLimited; and the exhausted-credit and spend-limit codes are ErrDenied. A code it doesn't know is treated as the bare type. A mid-stream error has no error status, so it then maps by the type: overloaded_error to ErrOverloaded, rate_limit_error to ErrRateLimited, timeout_error to ErrProviderTimeout, anything else to ErrProviderUnavailable. Its fault code is the provider's code, or its type without one, or STREAM_ERROR when it reports neither.

401, 402, 403 and 404, and exhausted credit or a spend limit with any status, mid-stream included, are unavailable, not denied or missing: a revoked key, exhausted credit, a retired model or a wrong base_url fails every message in flight, which then wait in the queue for the fix rather than being dead-lettered. Their sentinels and codes keep them apart in logs and alerts.

**Left uncategorised**, so the queue requeues them up to its delivery limit:
- startup errors: ErrUndeclared, ErrChoiceRequired, ErrNothingDeclared, ErrInvalidBuild, ErrDuplicateProvider, ErrInvalidName, ErrEmptyAPIKey, and ErrUnsupportedSetting from New, NewEmbedder or startup;
- ErrNoChoices, ErrStreamIncomplete and ErrEmbeddingMismatch, the provider misbehaving on one call;
- context cancellation and deadlines, and transport errors that aren't a provider's answer.

An error a Stream callback returns comes back exactly as the callback returned it, never classified, even when it wraps an llmclient sentinel.

## Usage

### Standalone

Build a client from a Spec and a provider, then complete, stream, or ask for a structured answer:

```go
type Classification struct {
	Reasoning string `json:"reasoning"`
	Category  string `json:"category"`
}

func Classify(ctx context.Context, categories []string, text string) (Classification, error) {
	cfg := llmclient.Config{Provider: "openai", Model: "gpt-5", Options: map[string]any{"reasoning_effort": "low"}}

	if err := cfg.APIKey.UnmarshalText([]byte("file:///run/secrets/openai")); err != nil {
		return Classification{}, err
	}

	spec := llmclient.Spec{Config: cfg, Settings: llmclient.Settings{Timeout: time.Minute}}

	c, err := llmclient.New(llmclient.Params{Name: "classifier", Spec: spec, Provider: openai.New})
	if err != nil {
		return Classification{}, err
	}

	schema, err := llmschema.Reflect[Classification]()
	if err != nil {
		return Classification{}, err
	}

	if err = llmschema.SetEnum(schema, categories, "category"); err != nil {
		return Classification{}, err
	}

	req := llmclient.Request{
		System:   "Classify the text.",
		Messages: []llmclient.Message{llmclient.UserMessage(text)},
		Schema:   &llmclient.Schema{Name: "classification", Schema: schema},
	}

	got, _, err := c.Structured[Classification](ctx, req)

	switch {
	case errors.Is(err, llmclient.ErrInvalidAnswer), errors.Is(err, llmclient.ErrTruncated):
		return Classification{Category: "unknown"}, nil
	case err != nil:
		return Classification{}, err
	}

	return got, nil
}
```

The runtime enum constrains what the model is told and what the answer is checked against. An answer outside it is retried once with the violations; a second miss returns ErrInvalidAnswer, whose violations `errors.AsType[*llmschema.ValidationError]` reaches.

Complete and Stream take the same Request:

```go
resp, err := c.Complete(ctx, llmclient.Request{Messages: []llmclient.Message{llmclient.UserMessage("Hello")}})
if err != nil {
	return err
}

fmt.Println(resp.Text, resp.Stop, resp.Usage.InputTokens)

result, err := c.Stream(ctx, req, func(piece string) error {
	_, err := io.WriteString(w, piece)

	return err
})
```

### With fx

List httpclient.Module, llmclient.Module and a provider's Module, then declare clients by name, each with a constructor returning its Spec. Each client's HTTP goes through an httpclient client of the same name, so httpclient middleware targets it. With one provider listed, a client's config needn't name it:

```go
type Config struct {
	Chat    llmclient.Config `mapstructure:"chat"`
	Vectors llmclient.Config `mapstructure:"vectors"`
}

var Module = fx.Options(
	httpclient.Module,
	llmclient.Module,
	openai.Module,
	llmclient.ProvideClient("chat", func(c Config) llmclient.Spec {
		return llmclient.Spec{Config: c.Chat, Settings: llmclient.Settings{MaxOutputTokens: 4096}}
	}),
	httpclient.ProvideMiddleware("chat", newAuditMiddleware),
)

type AnswererParams struct {
	fx.In

	Chat *llmclient.Client `name:"llmclient:client:chat"`
}
```

Inject a client with its NameTag in fx.ParamTags, or a name struct tag as above.

**Recording usage.** A Recorder receives every call with the caller's context, so it can attach the tenant the request carried:

```go
type tenantKey struct{}

type Meter struct {
	logger *slog.Logger
}

func (m *Meter) Record(ctx context.Context, c llmclient.Call) {
	tenant, _ := ctx.Value(tenantKey{}).(string)

	m.logger.LogAttrs(ctx, slog.LevelInfo, "llm call",
		slog.String("tenant", tenant),
		slog.String("client", c.Client),
		slog.Int64("input_tokens", c.Usage.InputTokens),
		slog.Int64("output_tokens", c.Usage.OutputTokens),
		slog.Int("attempt", c.Attempt),
	)
}

var Metering = fx.Provide(llmclient.AsRecorder(func(logger *slog.Logger) *Meter { return &Meter{logger: logger} }))
```

**A custom provider** registers the same way the built-ins do, and gets the same recording, pacing and structured answers:

```go
func NewLocal() llmclient.Provider {
	return func(spec llmclient.Spec, p llmclient.ProviderParams) (llmclient.Model, error) {
		cfg := spec.Config

		if len(cfg.Options) > 0 {
			return nil, fmt.Errorf("%w: options on provider local", llmclient.ErrUnsupportedSetting)
		}

		return &localModel{http: p.HTTPClient, apiKey: p.APIKey, base: cfg.BaseURL, model: cfg.Model}, nil
	}
}

var Local = llmclient.ProvideProvider("local", NewLocal)
```

localModel implements Model; implementing EmbeddingModel too lets an embedder use it. For a failure its host reports, it returns a *llmclient.ProviderError carrying the provider's name, the HTTP status and the host's error type, wrapping its own error, so the client gives the failure its sentinel and category. A raw error gets none. Its Stream must report a Stop or a FinishReason once the answer finishes: with neither and no error, the client takes the answer as cut short and fails the call with ErrStreamIncomplete.

**A queue consumer** returns llmclient's error, and queue settles the message by its category: a refusal, an invalid answer or a rejected request is dead-lettered, and an outage or a revoked key requeued. faults.CategoryOf reads the same category, here to wait out a rate limit or overload for a minute rather than the queue's backoff:

```go
type Document struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

func NewSummariser(chat *llmclient.Client, save func(ctx context.Context, id, summary string) error) queue.Handler {
	return queue.NewHandler("main", "documents", func(ctx context.Context, doc Document) error {
		resp, err := chat.Complete(ctx, llmclient.Request{
			System:   "Summarise the document.",
			Messages: []llmclient.Message{llmclient.UserMessage(doc.Text)},
		})

		if category, ok := faults.CategoryOf(err); ok && category == faults.Capacity {
			return queue.Retry(time.Minute)
		}

		if err != nil {
			return fmt.Errorf("summarising document %s: %w", doc.ID, err)
		}

		return save(ctx, doc.ID, resp.Text)
	})
}
```

**Embeddings:**

```go
var Embeddings = llmclient.ProvideEmbedder("vectors", func(c Config) llmclient.Spec {
	return llmclient.Spec{Config: c.Vectors}
})

type IndexerParams struct {
	fx.In

	Vectors *llmclient.Embedder `name:"llmclient:client:vectors"`
}

func (i *Indexer) Index(ctx context.Context, texts []string) error {
	vectors, _, err := i.vectors.Embed(ctx, texts)
	if err != nil {
		return err
	}

	return i.store.Put(ctx, texts, vectors)
}
```

## Test Helpers

[testing/llmclienttest](../../testing/llmclienttest/README.md) gives [testing/httpclienttest](../../testing/httpclienttest/README.md)'s fake answers shaped as OpenAI's and Anthropic's, registered under the path patterns it exports: text, tool calls, streams, refusals, embeddings and provider errors, every error answer telling the SDKs not to retry it. A real client, built with an empty base_url and Settings.MaxRetries 0, sends through the fake, so a test covers the provider, the classification and the recording production runs.

```go
fake := httpclienttest.New(t)
fake.Handle(llmclienttest.OpenAIChat, llmclienttest.OpenAIError(http.StatusTooManyRequests, "rate_limit_exceeded"))

c, err := llmclient.New(llmclient.Params{
	Name:       "chat",
	Spec: llmclient.Spec{
		Config:   llmclient.Config{Provider: "openai", Model: "gpt-5"},
		Settings: llmclient.Settings{MaxRetries: new(0)},
	},
	Provider:   openai.New,
	HTTPClient: &http.Client{Transport: fake.Transport(nil)},
})
require.NoError(t, err)

_, err = c.Complete(t.Context(), llmclient.Request{Messages: []llmclient.Message{llmclient.UserMessage("hi")}})
require.ErrorIs(t, err, llmclient.ErrRateLimited)
```
