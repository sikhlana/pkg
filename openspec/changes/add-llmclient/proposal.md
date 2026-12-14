# Proposal

## Why

Services that call a model need the same client every time:
- one model per configured client;
- OpenAI or Anthropic chosen by config;
- every call's usage recorded, failed calls included;
- structured answers validated, with one retry carrying the violations.

Without a shared client each service rebuilds that loop and gets parts of it wrong. llmschema (released in tier 1 of this wave) already generates, shapes and validates the schemas. This is tier 2, the client that uses them. testing/llmclienttest and llmfaults follow in tier 3, since both depend on llmclient.

## What Changes

- New module `llm/llmclient`:
  - **Named clients:** `ProvideClient(name, constructor)` builds a client from operator config for one model on one host. It composes an http/httpclient client of the same name, so httpclient's TLS, middleware and OpenTelemetry spans apply. `New` builds one without fx.
  - **Providers:** a `Provider` is the function that turns a `Config` into a `Model`. `ProvideProvider(name, constructor)` registers one by name, and the config's `provider` key picks among those registered. A `Model` completes, streams, shapes schemas for its own wire format, and reports its capabilities. Consumers register their own providers the same way the built-in ones are registered.
  - **Completion and streaming:** `Complete` and `Stream` take one provider-neutral request and return text, tool calls, how the answer stopped, and usage. A provider's refusal returns `ErrContentFiltered` with the usage still set.
  - **Structured answers:** `Structured[T]` takes a schema the caller built (runtime enums, proto messages) or reflects one from `T`, then completes and validates the answer against the full schema. On violations it retries once with the failed answer and the violations. It decodes into `T`, through protojson when `T` is a proto message. A truncated answer fails at once; a second violation returns `ErrInvalidAnswer` wrapping the violations.
  - **Embeddings:** for any provider whose model can embed.
  - **Usage:** every attempt is recorded, refusals and failures included. That covers OpenTelemetry spans and gen_ai metrics through injected providers, and an optional app `Recorder` given the call's context, so the app can attach its tenant and metered service.
  - **Pacing and keys:** optional client-side request pacing, and an API key re-read as its file rotates.
- Subpackage `llm/llmclient/openai`: the `openai` provider over openai-go (Chat Completions and embeddings, any OpenAI-compatible host through `base_url`).
- Subpackage `llm/llmclient/anthropic`: the `anthropic` provider over anthropic-sdk-go (Messages API).
- Docs: `docs/llm.md` gains the client's design, and the root README gains a row.

testing/llmschematest is dropped from the wave. llmschema makes every schema it builds strict or refuses it, so an assertion would only ever check hand-built schemas, and llmschema's answer for those is `StrictFragment`.

## Capabilities

### New Capabilities

- `llmclient`: named model clients over registered providers, with completion, streaming, validated structured answers, embeddings, usage recording, pacing and rotating keys.

### Modified Capabilities

None.

## Impact

- **llm/llmclient:** new module at 0.1.0.
  - Exposure:
    - the Provider shape: registered `Provider` functions build a `Model`;
    - fx options `ProvideClient`, `ProvideStreamClient`, `ProvideEmbedder` and `ProvideProvider`, each taking `anns ...fx.Annotation` in the style of `httpclient.ProvideClient`, plus `AsRecorder` and `WithRecorder` for the developer-wired `Recorder`;
    - plain functions `Structured[T]`, and `New` with its `Params` for use without fx.
  - Modules:
    - Core's `Module` provides the provider registry and refuses a provider name registered twice. Apps also list `httpclient.Module`, which core doesn't include.
    - Each provider subpackage has a `Module` that registers its provider.
  - Config: one `Config` per client, with shared fields plus a raw `options` map each provider reads its own settings from. There's no runner.
  - Dependencies:
    - core: `llm/llmschema`, `http/httpclient`, `config/configvalue`, `golang.org/x/time` (pacing), `google.golang.org/protobuf` (protojson decoding in `Structured`), and OpenTelemetry trace, metric and semconv;
    - `openai`: `github.com/openai/openai-go/v3`;
    - `anthropic`: `github.com/anthropics/anthropic-sdk-go/v2`.

    Each SDK is imported only by its own subpackage.
- **http/httpclient:** unchanged. llmclient composes `httpclient.ProvideClient`.
- **go.work:** gains the module (`make gowork`).
- **Root README:** a row.
- **docs/llm.md:** gains a client section.
- **No existing module's API changes.**
