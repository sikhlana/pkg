# Design

## Context

See proposal.md for why. The client is ported from mercator-v2's `shared/go/llm` at origin/master `924863c2` (about 1,100 lines) and reshaped to this repo's rules.

Mercator's client:
- is built through `ChatProvider`/`Provider` factories that each caller invokes per config;
- hard-codes two backends in one package;
- gives each SDK its own `http.Client`;
- leaves usage recording, schema shaping, validation and retries to its callers.

In this repo:
- **http/httpclient:**
  - `ProvideClient(name, ctor)` builds a named `*http.Client`, wraps its transport in `MiddlewareGroup(name)` and registers the name, so `ProvideMiddleware(name, …)` can target it. The client is injected by `NameTag(name)`.
  - `httpclient.Provider` builds an unnamed client with no middleware.
  - Every client carries a `Timeout`; zero means `DefaultTimeout` (30s) and can't be turned off.
- **llm/llmschema v0.1.0:** provides `Reflect[T]`, `protobuf.FromProto`, the runtime constraint helpers, `Wire(provider, schema)` and `Validate(schema, answer)`, whose `*ValidationError` lists violations as JSON Pointers.

Both SDKs accept a caller's `*http.Client` (`option.WithHTTPClient`), per-request options including `option.WithAPIKey`, and their own retry count (`option.WithMaxRetries`).

## Goals / Non-Goals

**Goals:**
- **One path for every model call,** built-in or custom provider, through core, which:
  - records usage;
  - emits telemetry;
  - paces;
  - runs the structured-answer loop.

  Providers implement only the provider-specific part.
- **Lean apps:** an app compiles only the provider SDKs it wires.

**Non-Goals:**
- **`testing/llmclienttest`,** the consumer-facing fake provider host. It belongs in tier 3 with llmfaults; llmclient's own tests use an internal fake host.
- **`testing/llmschematest`.** It's dropped (Saif, proposal review): llmschema refuses or makes strict every schema it builds.
- **Tool-calling loops inside `Structured[T]`,** and structured output while streaming.
- **Azure OpenAI, Anthropic on Bedrock or Vertex, and native Gemini.** The first two are later config on the existing providers.
- **Prompt caching controls.**

## Decisions

### 1. Provider, Model and the client

```
 ProvideProvider(name, ctor) --registers--> Provider  func(Config, ProviderParams) (Model, error)
                                                 |
 ProvideClient(name, ctor, anns...) --Config.provider--> Model {
        |                                         Complete, Stream, Wire, Capabilities }
        +--> composes httpclient.ProvideClient(name, ...)      (+ optional EmbeddingModel)
        +--> *Client wraps the Model:
               pacing, timeout for Complete, current API key per request,
               usage: spans + gen_ai metrics + Recorder, Structured[T] loop
```

- **`Provider`** is the constitution's Provider shape: a function from a `Config` and a `ProviderParams` to a `Model`. `ProviderParams` holds the client's `*http.Client` and `APIKey func() string`, which returns the key's current value. The provider validates its own settings and makes no network call. It applies the key on every call with its own SDK's `option.WithAPIKey(params.APIKey())`.
- **`Model`** is the interface a provider returns:
  - `Complete(ctx, Request) (Response, error)`;
  - `Stream(ctx, Request, func(string) error) (StreamResult, error)`;
  - `Wire(schema any) (jsontext.Value, error)`;
  - `Capabilities() Capabilities`, a struct of `Logprobs` and `Temperature` booleans.

  A model that can embed also implements `EmbeddingModel`, with `Embed(ctx, []string) ([][]float32, Usage, error)`. Embedding support is exactly that type assertion, with no separate flag.
- **Core's `Module`** (`fx.Module("llmclient", ...)`) provides the provider registry. The registry is a collector that takes the `ProvideProvider` group (exported tag constant `ProvidersGroup`, `group:"llmclient:providers"`) through `fx.In`, and it fails startup with `ErrDuplicateProvider` on a repeated name, whether or not any client is declared, as httpclient's `checkNames` does. It doesn't include `httpclient.Module`, which the app lists itself.
- **The built-in providers:** `llmclient/openai` and `llmclient/anthropic` each export a `Module` (`fx.Module("llm/llmclient/openai", ...)` and `fx.Module("llm/llmclient/anthropic", ...)`) that registers through `ProvideProvider`, so a custom provider and a built-in one go through the same path.
- **The client:** `*Client` is injected by `llmclient.NameTag(name)`. Its `SupportsLogprobs()` and `SupportsTemperature()` read the model's `Capabilities`.
- **Without fx:** `New(Params) (*Client, error)` builds a client from a plain `Params` struct, the constitution's "fx-first, not fx-only" rule. `Params` holds the name, the `Config`, the `Provider`, the `*http.Client`, the optional `TracerProvider`, `MeterProvider`, `Recorder` and `Logger`, and `StreamOnly`. The `Logger` receives the `api_key` reloader's records, so a rotated key file that fails to read is seen. The reloader is opened with `Name: "api key"` and the client name as an attribute.

  `ProvideClient` fills the same `Params` from the graph: the trace and meter providers and the logger optional, as httpclient takes them, never falling back to globals.
- **Startup errors,** each naming the client:
  - an unknown provider name (`ErrUnknownProvider`);
  - a provider name registered twice (`ErrDuplicateProvider`);
  - an empty or malformed client name (`ErrInvalidName`, with httpclient's character rules);
  - a client name declared twice, which fails through the composed httpclient client's duplicate check.

Alternatives considered:
- **Mercator's factory, with hard-coded backends.** It compiles both SDKs everywhere and gives custom providers no way in.
- **A mode-dispatching constructor over a fixed set.** It's the same compile cost, and it's closed to consumers.

### 2. Config

`Config` holds the fields every provider shares, plus provider-specific `options`.

**Shared fields:**
- `provider` and `model`, both required;
- `base_url`, and `api_key` as a `configvalue.String`;
- `timeout`, bounding each `Complete`. Zero means `DefaultTimeout`, 10 minutes, matching the anthropic SDK's own non-streaming guard. It's resolved through `timeout()`, as httpclient's settings are.
- `max_retries` as `*int`: nil leaves the SDK default, and 0 turns the SDK's retries off. Zero is a real value here, so it isn't paired with a `Default*`.
- `requests_per_minute`, where 0 means no pacing;
- `max_output_tokens`;
- `http`, an `httpclient.Config`.

**`options`** is a `map[string]any` of provider-specific settings. Each provider decodes it strictly (unknown keys rejected) into its own struct.
- openai takes `reasoning_effort` and `organization`.
- anthropic takes `thinking` and `reasoning_effort`.

A custom provider adds settings without touching core's `Config`.

**Validation:**
- Core validates the shared fields' tags.
- Each provider validates the shared fields it can't honour, and its own options, failing with `ErrUnsupportedSetting` naming the setting and the provider.
- A nonzero `http.timeout` is refused, since llmclient owns the request bound (decision 3).
- For anthropic, a `max_output_tokens` that would exceed the SDK's non-streaming guard is refused at startup on a client that can complete, rather than failing the first call. Anthropic's default is 16000.

**`StreamOnly`** is developer wiring, not config, because code decides whether it streams. `ProvideStreamClient(name, ctor, anns...)` declares a stream-only client, or `Params.StreamOnly` sets it for `New`. `ProvideClient`, `ProvideStreamClient` and `ProvideEmbedder` each take `anns ...fx.Annotation` after their other parameters, passed to `fx.Annotate` as the constitution and `httpclient.ProvideClient` do. A stream-only client refuses `Complete` with `ErrStreamOnly`, and skips the non-streaming guard checks.

### 3. HTTP through httpclient

`ProvideClient(name, ...)` composes `httpclient.ProvideClient(name, ...)` with the `http` section of the client's `Config`, and injects the result by `httpclient.NameTag(name)`. So an app's `httpclient.ProvideMiddleware(name, …)` targets the LLM client, httpclient's name check applies, and its TLS, proxy and otelhttp spans apply.

llmclient hands the provider a shallow copy of that `*http.Client` with `Timeout` set to 0. httpclient's `DefaultTimeout` can't otherwise be turned off, and would cut every stream and every slow reasoning call at 30s. `Complete`'s bound is the client's own `timeout` context, and `Stream` has none.

`New` takes any `*http.Client`, and applies the same zero-timeout copy.

The SDKs' own retries on 429 and 5xx stay, set from `max_retries`.

### 4. Requests, responses and usage mapping

**Types carried over from mercator:**
- `Request`: `System`, `Messages`, `Schema`, `Tools`, `ParallelToolCalls`, `Logprobs`, `Temperature`, `IdempotencyKey`.
- `Message`: role, text and inline `ImagePart`s, sent as base64.
- `Response`: `Text`, `ToolCalls`, `Usage`, `Stop`, `Logprobs`.
- `StreamResult`: `Usage`, `UsageReported`, `Stop`.

**`Stop`** is one vocabulary:
- `end`;
- `length` (the max-token cap);
- `tool_calls`;
- `content_filter`;
- empty, when the provider reported none.

**`Request.Schema`** holds a name and the full schema. Core calls `Model.Wire` and hands the provider the wire form.

**`Usage`** counts input, output, cache-read, cache-write and reasoning tokens. Cache and reasoning counts are parts of their totals, never added to them. Each provider maps to that rule:
- openai's `prompt_tokens` already includes cached tokens;
- anthropic's `input_tokens` excludes them, so the anthropic mapping sets Input to `input_tokens + cache_read_input_tokens + cache_creation_input_tokens`.

**Errors:**
- `ErrContentFiltered`, with usage still set, on `Complete` and on `Stream`;
- `ErrEmptyFinalMessage`;
- `ErrNoChoices`;
- `ErrStreamOnly`.

A request using a field the model's capabilities lack fails with `ErrUnsupportedSetting` rather than being dropped.

### 5. API keys

Providers never bake the key into the SDK client. Core opens the `api_key` reloader and hands each provider `ProviderParams.APIKey`, a function returning the reloader's current value. The provider applies it with its own SDK's per-request `option.WithAPIKey` on every call, so a rotated key file takes effect within configvalue's reload interval without a restart, and core never imports an SDK.

Neither SDK client reads the environment. That's the constitution's rule: no module reads it except telemetry's `OTEL_*`, and postgresclient refuses to build when `PGSERVICE` is set for the same reason. By default, openai-go's `NewClient` reads `OPENAI_BASE_URL`, `OPENAI_API_KEY`, `OPENAI_ORG_ID`, `OPENAI_PROJECT_ID` and `OPENAI_CUSTOM_HEADERS`, and anthropic-sdk-go's reads `ANTHROPIC_BASE_URL`, `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` and `ANTHROPIC_CUSTOM_HEADERS`. So:
- **openai** builds its services directly with `openai.NewChatCompletionService(opts...)` and `openai.NewEmbeddingService(opts...)`, which skip `DefaultClientOptions`. It always passes an explicit base URL: the config's `base_url`, or the SDK's production URL when that's empty.
- **anthropic** passes `option.WithoutEnvironmentDefaults()`, with the same explicit base URL rule.

### 6. Structured answers

`Structured[T any](ctx, c *Client, req Request) (T, Usage, error)`:
1. **The schema:** it's `req.Schema` when the caller set one, for example with `SetEnum` constraints or from `protobuf.FromProto`; otherwise `llmschema.Reflect[T]`. If building it fails, nothing is sent.
2. **The name:** the caller's when given; otherwise derived from `T`'s type name, with every character outside `[a-zA-Z0-9_-]` replaced by `_` and truncated to 64, falling back to `answer`. OpenAI requires that pattern. A caller-given name outside it fails with `ErrUnsupportedSetting`.
3. **The call and the check:** it completes, then validates the answer against the full schema with `llmschema.Validate`.
4. **A truncated answer:** if the stop is `length`, it fails at once with `ErrTruncated`. A retry would truncate again, so it isn't attempted.
5. **The retry:** on a `*llmschema.ValidationError`, or on a decode error for an answer that passed validation, it sends one more request. A proto answer setting two members of a oneof passes the schema but fails protojson, and llmschema's docs make that decode error the retry text.
   - The messages are the original ones, then the failed answer as an assistant turn, then a user turn reading "Your answer didn't match the schema:", the violations (or the decode error) one per line, and "Answer again with JSON only."
   - A caller's `IdempotencyKey` gets `-retry` appended for that call, so a provider honouring the key can't replay the first answer.
6. **Decoding:** a proto message is decoded with `protojson.Unmarshal` (with `DiscardUnknown` off). Anything else is decoded with `encoding/json/v2`.

A second violation or decode error fails with `ErrInvalidAnswer` wrapping it (the `*llmschema.ValidationError`, or the decode error), so `errors.AsType` reaches the violations. A transport, provider or refusal error returns at once, without the retry. The returned `Usage` sums both attempts.

`Structured[T]` refuses a request carrying tools with `ErrUnsupportedSetting`, since it runs no tool loop.

### 7. Usage recording and telemetry

Every model call is recorded when it returns, before its error is handled. That includes each `Structured` attempt, embeddings, refusals, provider errors and cancelled calls.

- **Telemetry,** with the gen_ai attributes and instruments from `go.opentelemetry.io/otel/semconv/v1.41.0` and its `genaiconv` package, the last Go semconv package to carry gen_ai (v1.42.0 removed it), and anything else, such as `error.type`, from the v1.43.0 the repo already imports. Both are in the otel module, so it adds no dependency:
  - a client span per call (operation `chat` or `embeddings`, provider, request model, the response model from `Response.Model` when the provider reports one, input and output tokens, stop), with an error status and `error.type` on failure;
  - histograms `gen_ai.client.token.usage` (by token type) and `gen_ai.client.operation.duration`.

  The span is llmclient's own, parent to httpclient's HTTP spans, because one model call can cover several HTTP requests through SDK retries. The trace and meter providers are injected and optional, with no-ops when absent and never OpenTelemetry's globals.
- **Recorder:** an optional `Recorder` interface with `Record(ctx context.Context, c Call)`.
  - `Call` carries the client name, provider, model, operation, `Usage`, `Duration`, `Attempt` (1 or 2) and the error.
  - `Record` receives `context.WithoutCancel(ctx)`, which keeps the context's values (tenant, metered service) so the app can attach them, but stays usable when the call itself was cancelled.
  - It runs synchronously on the call path. A slow recorder should hand off to its own queue.
  - `Record` returns nothing, so metering never fails a model call.
  - It's developer wiring with both halves the constitution asks for: `AsRecorder(constructor)` provides one, and `WithRecorder(r)` supplies a value. An app has at most one.

### 8. Pacing

`requests_per_minute` paces a client's calls with an `x/time/rate` limiter, burst 1. The limiter is waited on before each call, and the wait stops when the context ends. It's in-process, per client, per replica: it smooths bursts and isn't a quota.

### 9. Embeddings

`ProvideEmbedder(name, constructor)`, in core, builds an `*Embedder` through the same path as a client:
- the composed httpclient client;
- pacing and the per-request key;
- usage recorded as operation `embeddings`.

`ProvideEmbedder(name, constructor, anns...)`'s provider `Model` must implement `EmbeddingModel`; one that doesn't (anthropic, or a custom provider without it) fails startup with `ErrUnsupportedSetting`. `Embed(ctx, inputs []string) ([][]float32, Usage, error)` returns one vector per input.

Embedder names share the namespace of client names, because each composes an httpclient client of that name. An embedder and a chat client need different names.

### 10. Live tests

Each provider subpackage has a live test that skips under `-short` and whenever its variables are unset:
- `LLMCLIENT_OPENAI_LIVE_BASE_URL`, `_API_KEY` and `_MODEL`;
- the matching `LLMCLIENT_ANTHROPIC_LIVE_*` variables.

It runs one `Complete` and one `Structured` call against a real host, which answers llmschema's open question of whether each provider accepts its wire forms.

### 11. JSON

The module uses `encoding/json/v2`, and `protojson` for proto answers.

## Deviations

Recorded during implementation and accepted by the reviewing session.

- **semconv v1.41.0 for gen_ai.** Decision 7 first named `semconv/v1.43.0`, which has no gen_ai attributes: the Go semconv packages dropped them from v1.42.0. The gen_ai attributes and the `gen_ai.client.token.usage` and `gen_ai.client.operation.duration` instruments come from v1.41.0's `genaiconv`; `error.type` stays on v1.43.0.
- **`Response.Model`.** Added so the span can carry `gen_ai.response.model`: the model the provider reports answering with, empty when unreported, set by both providers. `StreamResult` carries none, so a stream's span has no response model.
- **anthropic sends the key as `x-api-key`.** anthropic-sdk-go v2.21's `option.WithAPIKey` sends `Authorization: Bearer`, while the Messages API authenticates with `x-api-key`, so the provider applies the key per request with `option.WithHeader("X-Api-Key", key)` instead of decision 5's `WithAPIKey`. The fake-host tests assert `x-api-key` and no `Authorization` header.
- **`configvalidator` is a direct dependency** of core, for decision 2's "core validates the shared fields' tags"; task 1.1's list didn't name it.
- **`ProviderParams.StreamOnly`.** Added so a provider can skip the checks that guard non-streaming calls, as anthropic's `max_output_tokens` startup check needs (decision 2); decision 1 listed only the HTTP client and the key.
- **`NewEmbedder(Params)`.** Added so an Embedder can be built without fx, per the constitution's "fx-first, not fx-only"; decision 9 named only `ProvideEmbedder`.
- **`Embed` is bounded by `timeout`.** Decision 2 said the timeout bounds each Complete; the spec bounds every non-streaming call, and an embedding call is one.
- **A missing provider or model fails with a configvalidator error,** an `*configvalidator.Error` keyed `provider` or `model` inside its `Errors`, from the `required` tags, rather than a dedicated sentinel.
- **anthropic turns off the SDK's own OpenTelemetry spans** with `option.WithoutOpenTelemetry()`: by default the SDK emits spans through OpenTelemetry's global provider, against decision 7's no-globals rule.
- **The `ProvidersGroup` element type is unexported,** so `ProvideProvider` is the only way into the group.
- **`ProviderParams.Embedding`** (round 5), set for an Embedder like `StreamOnly` for a stream-only client, so a provider refuses its chat-only settings rather than dropping them.
- **`ProviderParams.Timeout`** (round 6), core's resolved timeout, so a provider whose SDK applies its own per-request timeout (anthropic) uses the client's rather than resolving `Config.Timeout` again.
- **`Tool.ParametersJSON`** (round 5), an exported method, so every provider, custom ones included, reads Parameters the same way.

## Review fixes (round 1)

Each was reproduced with a failing test first.

1. **OpenAI refusals.** Under a strict schema OpenAI reports a refusal in `message.refusal` (`delta.refusal` when streaming) with finish reason `stop`, which the provider ignored, so Structured retried it. A non-empty refusal now sets `StopContentFilter` and returns `ErrContentFiltered` with usage, in Complete and Stream.
2. **Stream drops nothing silently.** A StreamResult carries only text, so Client.Stream refuses Tools and Logprobs with `ErrUnsupportedSetting` (decision 4: such fields fail rather than being dropped).
3. **OpenAI logprobs** are supported with `reasoning_effort` empty, for models that don't reason, as well as at `none`.
4. **OpenAI temperature** is supported only with `reasoning_effort` empty or `none`; a reasoning model at another effort rejects it.
5. **Anthropic request timeout.** `Messages.New` applied its own 10-minute per-attempt timeout unless one was set, cutting a `timeout` above 10 minutes. Complete now passes `option.WithRequestTimeout(timeout)`. That skips the SDK's call-time non-streaming guard, which `New`'s startup check on `max_output_tokens` still applies.
6. **Schemas compile before sending.** A caller schema that passed Wire but didn't compile, such as a bad `pattern` the openai wire drops, was sent and billed. Structured now compiles it first, through `llmschema.Validate` against `null`, and fails with `llmschema.ErrInvalidSchema` without sending.
7. **Embedding count.** openai's Embed failed with a new exported sentinel, `openai.ErrEmbeddingMismatch`, unless the answer held exactly one vector per input; round 2 moved the check into core.
8. **Span usage attributes** are set only when the provider reported usage, as the token histogram already was, so a failed call doesn't read as zero tokens used.
9. **Images on assistant turns** are refused in Client.prepare with `ErrUnsupportedSetting`: openai dropped them and Anthropic's API rejects them.

## Review fixes (round 2)

Each was reproduced with a failing test first, except 6 and 7, as noted.

- **Embedding count in core.** `Embedder.Embed` checks that the model returned exactly one non-nil vector per input, for every provider, custom ones included, and fails with a core sentinel, `llmclient.ErrEmbeddingMismatch`, returning the usage since the call was billed. `openai.ErrEmbeddingMismatch` is gone; the openai provider still refuses an index repeated or outside the inputs, through the core sentinel, and leaves the count to core.
1. **Anthropic default cap.** With `max_output_tokens` unset, the 16000 default was checked against the SDK's per-model non-streaming limits, so claude-opus-4-0 and 4-1 and their Bedrock and Vertex ids (8192) failed startup on a value the operator never set. On a client that completes, the default is now lowered to the model's limit where `constant.ModelNonStreamingTokens` has one, and only a configured cap is checked.
2. **Proto schemas from descriptors.** `Structured[*pb.Msg]` with no schema reflected the generated Go struct but decoded with protojson, which disagree on well-known types: a `Timestamp` reflected as `{seconds, nanos}` against protojson's RFC 3339 string, so correct answers failed twice. A proto message's schema is now `protobuf.FromProto` of its descriptor, without comments; llmschema/protobuf is in the already-required llmschema module.
3. **Anthropic check against the timeout.** The startup check called `CalculateNonStreamingTimeout` with no options, so its fixed ten minutes refused caps above about 21333 tokens even with a larger `timeout`, while Complete's request timeout means the SDK never refuses them. Passing the timeout to that function would skip all of its checks, so the provider applies them itself in `checkNonStreaming`: the per-model limit, and the SDK's estimate of an hour per 128000 tokens against the client's timeout.
4. **Paced deadline.** A wait the rate limiter refuses because it would outlast the context's deadline returned the limiter's own error. It now matches `context.DeadlineExceeded`.
5. **Zero token samples.** Embeddings recorded an output-token sample of 0. Each token type is now recorded only when it has tokens.
6. **Double prefix.** A non-violation `Validate` failure was wrapped in a second "validating answer". It's returned as it is. This didn't reproduce through the public API: since round 1's compile check, the only non-violation failure, `ErrInvalidSchema`, fails before anything is sent, so the fix has no test.
7. **Godoc links.** Symbol references in the module's comments are now `[Name]` and `[pkg.Name]` links, and comment lines are wrapped within 120 columns. No test; `make lint` and a column check cover it.

Accepted by the reviewing session in round 3: an unset anthropic cap is never refused, whatever the timeout. The default already fits the model's non-streaming limit, and the client's timeout bounds a call that runs long; only a cap the operator configured is checked against the timeout.

## Review fixes (round 3)

Each was reproduced with a failing test first, except 2, which is documentation.

1. **OpenAI effort values.** `reasoning_effort` was never checked, so a typo passed startup and every call returned a 400. It's now checked against openai-go v3.111's `shared.ReasoningEffort` values: none, minimal, low, medium, high, xhigh and max.
2. **Reasoning models and capabilities.** With `reasoning_effort` unset a reasoning model reasons at medium, while the client reports logprobs and temperature as supported. The rule stays (round 1 kept logprobs working for non-reasoning models and compatible hosts); the README tells operators to set `reasoning_effort` on every reasoning model, and its gpt-5 example does.
3. **parallel_tool_calls** is sent only when `Request.ParallelToolCalls` is true, since some reasoning models and compatible hosts refuse the parameter.
4. **Structured attempts record their outcome.** An attempt whose answer failed its schema or decoding was recorded as a success, and the final `ErrInvalidAnswer` never was. Client.complete now takes a judge that checks the answer inside the attempt's recording window: a violation or decode failure is recorded as `ErrInvalidAnswer` wrapping it (`error.type` invalid_answer), a cut-off answer as `ErrTruncated` (truncated), each with its usage, once per attempt. `error.type` also gains embedding_mismatch.
5. **Raw finish reason.** The span recorded the normalised Stop. `Response` and `StreamResult` gain an exported `FinishReason`, the provider's own reason (stop, end_turn), since providers live in other packages and an unexported field couldn't carry it. Both built-in providers set it; the span records it, falling back to Stop for a provider that sets none.
6. **Option type errors.** An option of the wrong type failed with a plain decoding error. It now wraps `ErrUnsupportedSetting` with the provider, and the setting from the decoder's JSON Pointer.
7. **Empty key rotations.** The api_key reloader had no Check, so an empty file read mid-rotation replaced the key. Its Check now rejects an empty or blank key with a new exported sentinel, `ErrEmptyAPIKey`; configvalue keeps the last good key and logs the rejection through the client's logger with the client's name.

## Review fixes (round 4)

Each was reproduced with a failing test first, except 3, which is documentation, and 6, which changes no behaviour and is covered by the existing fx tests.

1. **Empty key at startup.** configvalue runs Check on refreshes only, so a key file empty at startup was accepted and every call went out unauthenticated. The client now checks the opened key's first value and fails New with `ErrEmptyAPIKey`, naming the client.
2. **No messages.** A request with no messages skipped the empty-message guard and reached the provider. It now fails with `ErrEmptyFinalMessage` before sending.
3. **ParallelToolCalls false.** Round 3's behaviour stays: openai sends nothing, since some models refuse `parallel_tool_calls`, so false leaves openai at its default, which allows parallel calls, while anthropic disables them. Request.ParallelToolCalls and the README say so.
4. **Schema names in Complete and Stream.** Only Structured checked the name. Client.prepare now applies the same rule (required, a-z, A-Z, 0-9, "_" and "-", at most 64), through a shared `checkSchemaName`, and fails with `ErrUnsupportedSetting` before sending.
5. **Embed with no inputs** returns an empty result with zero usage at once, without pacing, sending or recording.
6. **Single Params structs.** The constructor that registers a provider and the one that hands the composed httpclient client its config took positional parameters under constant `fx.ParamTags`, which the constitution's exception doesn't cover. Each now takes a small `fx.In` struct with the tag on its field. provideNamed's builder keeps `fx.ParamTags`, since its httpclient tag depends on the instance name.

## Review fixes (round 5)

Each was reproduced with a failing test first, except 2.

1. **Standalone HTTP from config.** New with no `HTTPClient` used `http.DefaultTransport`, ignoring the `http` section and reading the environment's proxy variables. It now builds the client from `cfg.HTTP` through `httpclient.NewProvider`, with `httpclient.WithName` and Params' logger, tracer and meter providers, then applies the zero-timeout copy. Test: with `HTTP_PROXY` and `HTTPS_PROXY` set, a config proxy carries the request and the environment's doesn't.
2. **Call duration.** Structured's validation and decoding ran inside the recorded time. The provider call's return is now timed before judging; the span ends at that time, and the histogram and `Call.Duration` use it, while judging's error stays the attempt's outcome. The test (`TestCallDurationIsTheProvidersTime`) passes before and after: under `testing/synctest` the clock doesn't advance during CPU work, so judging's time can't be made visible without a hook into the judge.
3. **Validation before lookup.** ProvideClient looked the provider up before New validated, so a missing provider was `ErrUnknownProvider("")` under fx and a configvalidator error under New. It now validates first, reporting the same error and any other violations.
4. **Embedders refuse chat-only settings.** An embedder dropped `max_output_tokens` and openai's `reasoning_effort` silently. Core refuses a `max_output_tokens` on an embedder, the shared setting, and tells the provider through the new `ProviderParams.Embedding`, which openai uses to refuse `reasoning_effort`, each with `ErrUnsupportedSetting`.
5. **Tool parameters as JSON text.** A `[]byte`, string or `jsontext.Value` was marshalled into a JSON string. The new `Tool.ParametersJSON` sends JSON text as written, refusing invalid text with `ErrUnsupportedSetting`, and encodes anything else; both providers use it. While testing it, openai turned out to send an empty `description` for a tool without one; it now leaves it out, as anthropic does.

## Review fixes (round 6)

2 to 4 were reproduced with a failing test first; 1, 6 and 7 are documentation, and 5 changes no behaviour, so the existing fx and standalone tests cover it.

1. **Anthropic output caps below 16000.** The 16000 default stays. The README's Configuration table and anthropic options say to set `max_output_tokens` for any model whose cap is below it, with claude-3-5-haiku at 8192 as the example.
2. **Recorder before the span ends.** The span ended before the Recorder ran, so a recorder annotating it through its context did nothing. The span now ends, at the provider's return time, after the Recorder; Recorder's godoc says the span is open in its context.
3. **Nil Provider.** New panicked. It now fails with `ErrUnknownProvider`, naming the client.
4. **Resolved timeout from core.** anthropic resolved `Config.Timeout` against `DefaultTimeout` itself. Core now passes the resolved value in the new `ProviderParams.Timeout`, which anthropic uses for `WithRequestTimeout` and its startup check.
5. **Validate once per path.** On the fx path the Config was validated in provideNamed, then again in New. provideNamed still validates, before the provider lookup, and builds through an internal path (`buildMode.validated`) that skips the second pass; New and NewEmbedder keep their own validation for standalone use.
6. **Godoc links.** The openai and anthropic godocs now link [llmclient.Provider], [llmclient.Model], [New] and [llmclient.Request.IdempotencyKey].
7. **Task 4.1's text** names semconv v1.41.0's genaiconv, matching the code and the deviation.

## Review fixes (round 7, final)

1, 2 and 5 were reproduced with a failing test first; 3 and 4 change no behaviour, and the existing fx and standalone tests cover 3.

1. **Tool parameters before recording.** Invalid tool parameters were first read inside the provider call, so the request was recorded as a failed model call though nothing was sent. Client.prepare now reads every tool's parameters through `Tool.ParametersJSON` and checks they're a JSON object, failing with `ErrUnsupportedSetting` before pacing or recording.
2. **A stream's response model.** `StreamResult` gains `Model`, set from openai's chunks and anthropic's message_start, and Stream records it on the span as gen_ai.response.model.
3. **Validation placement, corrected.** Rounds 5 and 6 put a `configvalidator.Validate` in provideNamed's fx-wired constructor, which the constitution forbids: fx-wired constructors trust their input. provideNamed now validates nothing; it hands build the provider registry (`buildMode.registry`), and build, the Provider-closure path New also takes, validates the Config, then looks the provider up. So each path validates once, in build, and a missing provider reports the same configvalidator error under fx and standalone. `buildMode.validated` is gone.
4. **build's doc comment** sits above `func build`, not above `buildMode`.
5. **Empty earlier turns on openai.** A Structured retry after an empty first answer sent an empty assistant turn, which some compatible hosts refuse. openai's messages now leave out an empty turn before the last, as anthropic's do.

## Risks / Trade-offs

- **SDK churn.** → Each SDK is confined to its own subpackage, behind `Model`. The live tests catch request-shape regressions.
- **Provider behaviour drifts from llmschema's dated table.** → The live tests exercise the wire forms.
- **A raw `options` map trades some type safety at the config boundary.** → Each provider decodes it strictly at startup.
- **One Recorder per app.** → An app wanting several sinks fans out inside its own Recorder.
- **protobuf in core.** Every llmclient importer compiles protobuf for `Structured`'s protojson decoding (Saif, proposal review). → The cost is accepted so proto answers take the validated, retried path end to end.

## Migration Plan

New module, nothing to migrate. It releases as 0.1.0 in one PR. testing/llmclienttest and llm/llmfaults follow in the tier-3 change once `llm/llmclient/v0.1.0` is published.

At archive, the durable rationale rolls into `docs/llm.md`'s client section: decisions 1, 3, 5, 6, 7 and 8. The tasks write that section, so the archive only checks it.

## What happened

- Shipped as planned in one tier: llm/llmclient at 0.1.0, with its `openai` and `anthropic` subpackages. testing/llmschematest was dropped in proposal review (Saif).
- The proposal review ran five rounds. The implementation review ran the full seven, with every finding fixed. The Deviations section above records:
  - semconv v1.41.0's `genaiconv` used for gen_ai, since v1.43.0 has none;
  - anthropic sending `x-api-key` by header, because `option.WithAPIKey` sends a Bearer token;
  - `Response.Model`, `StreamResult.Model` and `FinishReason`;
  - `ProviderParams.StreamOnly`, `Embedding` and `Timeout`;
  - `Tool.ParametersJSON`, `ErrEmbeddingMismatch` and `ErrEmptyAPIKey`.
- Open follow-ups, not started:
  - **Live tests:** run them against real OpenAI and Anthropic hosts. They're the only check of the wire schemas, the `x-api-key` header and refusal handling.
  - **Azure and cloud config:** Azure OpenAI config on `openai`, and Bedrock or Vertex config on `anthropic`.
  - **Tier 3:** testing/llmclienttest and llm/llmfaults.
