# Tasks

One tier (design Migration Plan). `llm/llmclient` is new and starts at 0.1.0.

## 1. Scaffolding

- [ ] 1.1 Create `llm/llmclient/` with a `go.mod` for `go.saifmahmud.name/pkg/llm/llmclient` and a `VERSION` of 0.1.0. The go directive comes from `.go-version`. It requires, at their latest releases:
  - the published `llm/llmschema`, `http/httpclient` and `config/configvalue`;
  - `golang.org/x/time` and `google.golang.org/protobuf`;
  - OpenTelemetry trace, metric and `semconv/v1.43.0`;
  - `github.com/openai/openai-go/v3`, `github.com/anthropics/anthropic-sdk-go/v2`, fx and testify.

  Add a `Makefile` that includes `make/module.mk`, and `openai/` and `anthropic/` subpackage directories. Run `make gowork`. Done when `go build ./...` passes and `go.work` lists the module.

## 2. Core: config, providers and wiring

- [ ] 2.1 Write tests first for "Clients are named and built from operator config", "Providers register by name" and "Provider settings are checked at startup", against an internal fake `Model` and provider. Then implement (design decisions 1 and 2):
  - `Config`, with the `timeout()` resolver and `DefaultTimeout`, `max_retries` as `*int`, and the raw `options` map;
  - `Model`, `Capabilities`, `EmbeddingModel`, `Provider` and `ProviderParams`;
  - core's `Module` (`fx.Module("llmclient", ...)`) with the registry collector over the exported `ProvidersGroup` tag and its duplicate check;
  - `ProvideProvider`, `ProvideClient` and `ProvideStreamClient` (each taking `anns ...fx.Annotation`), `NameTag`, and `New` with `Params` (including the optional `Logger` and `StreamOnly`);
  - `ErrUnknownProvider`, `ErrDuplicateProvider`, `ErrInvalidName` and `ErrUnsupportedSetting` in `errors.go`.

  Done when the tests run and pass, including a custom provider recorded as a built-in provider would be, a client built with `New` and no fx, a client name declared twice failing startup naming it, a provider registered twice failing with no client declared, and a constructor using `fx.ParamTags` through `anns`.
- [ ] 2.2 Write tests first for "HTTP goes through httpclient". Then compose `httpclient.ProvideClient(name, …)` from the config's `http` section, inject it by `httpclient.NameTag(name)`, and hand the provider a copy with `Timeout` 0. Refuse a nonzero `http.timeout` (design decision 3). Done when:
  - an `httpclient.ProvideMiddleware(name, …)` sees every request;
  - a fake host that streams for longer than httpclient's `DefaultTimeout` completes, under `testing/synctest`.
- [ ] 2.3 Write tests first for "API keys rotate without a restart". Then open the `api_key` reloader with the client's `Logger`, and hand providers `ProviderParams.APIKey` (design decision 5). Done when a test that replaces the key file sees the new key in requests after the reload interval, and a test logger receives the reloader's record for an unreadable key file.

## 3. Core: completion, streaming and pacing

- [ ] 3.1 Write tests first for "Completion", "Refusals keep their usage" and "Streaming", over the fake model. Then implement in core (design decision 4):
  - the request, response, usage and `Stop` types;
  - `Client.Complete`, `Client.Stream`, `SupportsLogprobs` and `SupportsTemperature`, with `Request.Schema` wired through `Model.Wire`;
  - the empty-final-message check, the `timeout` context for `Complete` only, and the capability checks;
  - `ErrContentFiltered`, `ErrEmptyFinalMessage`, `ErrNoChoices` and `ErrStreamOnly`.

  Done when the tests run and pass, including a refusal mid-stream carrying its usage.
- [ ] 3.2 Write tests first for "Requests are paced per client". Then implement `requests_per_minute` pacing (design decision 8). Done when the test, under `testing/synctest`, shows three concurrent calls a second apart at 60 per minute, and a cancelled wait returns the context's error.

## 4. Core: usage recording and telemetry

- [ ] 4.1 Write tests first for "Every attempt's usage is recorded". Then implement in `usage.go` (design decision 7):
  - the per-call span with semconv v1.43.0 gen_ai attributes, and the `gen_ai.client.token.usage` and `gen_ai.client.operation.duration` histograms, through injected optional providers;
  - `Recorder`, `Call`, `AsRecorder` and `WithRecorder`, with `Record` given `context.WithoutCancel(ctx)`.

  Done when the tests pass with an in-memory span recorder and metric reader, covering a success, a refusal, a provider error and a cancelled call, with the recorder's context uncancelled but carrying the caller's values, and no globals touched.

## 5. Core: structured answers

- [ ] 5.1 Write tests first for "Structured answers" and "One retry on violations". Then implement `Structured[T]`, `ErrInvalidAnswer` and `ErrTruncated` (design decision 6). The tests cover:
  - a valid first answer;
  - a caller-built schema with a runtime enum used for validation;
  - a proto answer decoded with protojson, using generated test messages built the way `llm/llmschema/protobuf` builds its fixtures (`testdata/` buf module behind `//go:generate`);
  - a proto answer setting two oneof members retried with the decode error, then decoded;
  - a fix on the retry, with the retry's messages and its `-retry` idempotency key asserted;
  - two violations failing with `ErrInvalidAnswer`, its violations reachable through `errors.AsType`;
  - a `length` stop failing with `ErrTruncated` and no second request;
  - a provider error not retried;
  - an unshapeable type sending nothing;
  - tools refused, and the schema name derived and sanitised from a generic type name;
  - usage summed across both attempts and recorded once per attempt.

  Done when the tests run and pass.
- [ ] 5.2 Write tests first for "Embeddings". Then implement `ProvideEmbedder` (taking `anns ...fx.Annotation`), `Embedder` and `Embedder.Embed` over `EmbeddingModel`, with support decided by the type assertion (design decision 9). Done when the tests pass, including a provider without the capability failing startup.

## 6. openai provider

- [ ] 6.1 Write tests first against a fake Chat Completions host built on `httptest.Server`. Then implement `llmclient/openai`'s provider and `Module` over openai-go v3 (design decisions 2–5). It needs:
  - its options (`reasoning_effort`, `organization`);
  - request mapping, including images as data URLs and the schema as strict `json_schema` from `Wire`;
  - the stop, usage and logprob mappings, with the content-filter stop as `ErrContentFiltered`;
  - streaming with usage;
  - `Capabilities` (logprobs only at effort `none`, temperature), and the key applied per request from `ProviderParams.APIKey`;
  - `EmbeddingModel` over the embeddings endpoint;
  - services built with `NewChatCompletionService` and `NewEmbeddingService` and an explicit base URL, so no environment default applies (design decision 5).

  Done when the tests run and pass, including the anthropic-only `thinking` option failing startup, `max_retries: 0` disabling the SDK's retries, and `OPENAI_BASE_URL`, `OPENAI_API_KEY`, `OPENAI_PROJECT_ID` and `OPENAI_CUSTOM_HEADERS` set with `t.Setenv` never reaching the fake host.
- [ ] 6.2 Add the openai live test, which skips under `-short` and unless `LLMCLIENT_OPENAI_LIVE_BASE_URL`, `_API_KEY` and `_MODEL` are set. It runs one `Complete` and one `Structured` call (design decision 10). Done when it is skipped in `make test` and its skip message names the variables.

## 7. anthropic provider

- [ ] 7.1 Write tests first against a fake Messages host. Then implement `llmclient/anthropic`'s provider and `Module` over anthropic-sdk-go v2. It needs:
  - its options (`thinking`, `reasoning_effort`);
  - the 16000 default for `max_output_tokens`, and the startup check against the SDK's non-streaming guard on clients that can complete;
  - request mapping with images as base64 blocks, and the schema as structured output from `Wire`;
  - the refusal as `ErrContentFiltered`;
  - the stop mapping;
  - the usage mapping with cache tokens added into Input, including streamed revisions;
  - `Capabilities` with no logprobs or temperature, no `EmbeddingModel`, and the key applied per request from `ProviderParams.APIKey`;
  - the SDK client built with `option.WithoutEnvironmentDefaults()` and an explicit base URL (design decision 5).

  Done when the tests run and pass, including a cached call whose Input counts the cache-read and cache-write tokens, and `ANTHROPIC_BASE_URL`, `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` and `ANTHROPIC_CUSTOM_HEADERS` set with `t.Setenv` never reaching the fake host.
- [ ] 7.2 Add the anthropic live test, which skips under `-short` and unless the `LLMCLIENT_ANTHROPIC_LIVE_*` variables are set. It runs one `Complete` and one `Structured` call. Done when it is skipped in `make test` and its skip message names the variables.

## 8. Docs

- [ ] 8.1 Write `llm/llmclient/README.md`:
  - `## Configuration`: shared fields, and each built-in provider's `options` in YAML;
  - `## Exported Members`: core and both subpackages;
  - `## Usage`, with `### Standalone` (`New`) and `### With fx`.

  The usage shows:
  - `httpclient.Module` with a provider Module and a named client;
  - `Complete`, `Stream`, and `Structured[T]` with the `ErrInvalidAnswer` and `ErrTruncated` fallbacks and a runtime enum;
  - a `Recorder` reading a tenant from context through `AsRecorder`;
  - a custom provider registered through `ProvideProvider`;
  - an `Embedder`.

  Done when every exported symbol has a row and the examples compile as written, checked by copying them into a test file under `.scratch/`.
- [ ] 8.2 Add a client section to `docs/llm.md` from design decisions 1, 3, 5, 6, 7 and 8, and a root README Modules row. Done when the links resolve.

## 9. Verification

- [ ] 9.1 Verification on `llm/llmclient`: `make fix`, `make lint`, `make test` (race), `make vulncheck`, then `make check-generated` at the repo root for the proto fixtures. Done when all five pass.
- [ ] 9.2 `make sweep` across every module. If it fails, fix it and repeat 9.1–9.2 until it passes.

## Workflow follow-up

- Archive the change on its branch, recording deviations and review fixes in design.md and checking `docs/llm.md`'s client section against the flagged rationale.
