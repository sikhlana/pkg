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

- **Telemetry,** built against the semconv version the repo already imports (`go.opentelemetry.io/otel/semconv/v1.43.0`), with the gen_ai attributes from that version:
  - a client span per call (operation `chat` or `embeddings`, provider, request and response model, input and output tokens, stop), with an error status on failure;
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

## Risks / Trade-offs

- **SDK churn.** → Each SDK is confined to its own subpackage, behind `Model`. The live tests catch request-shape regressions.
- **Provider behaviour drifts from llmschema's dated table.** → The live tests exercise the wire forms.
- **A raw `options` map trades some type safety at the config boundary.** → Each provider decodes it strictly at startup.
- **One Recorder per app.** → An app wanting several sinks fans out inside its own Recorder.
- **protobuf in core.** Every llmclient importer compiles protobuf for `Structured`'s protojson decoding (Saif, proposal review). → The cost is accepted so proto answers take the validated, retried path end to end.

## Migration Plan

New module, nothing to migrate. It releases as 0.1.0 in one PR. testing/llmclienttest and llm/llmfaults follow in the tier-3 change once `llm/llmclient/v0.1.0` is published.

At archive, the durable rationale rolls into `docs/llm.md`'s client section: decisions 1, 3, 5, 6, 7 and 8. The tasks write that section, so the archive only checks it.
