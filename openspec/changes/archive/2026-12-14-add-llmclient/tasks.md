# Tasks

One tier (design Migration Plan). `llm/llmclient` is new and starts at 0.1.0.

## 1. Scaffolding

- [x] 1.1 Create `llm/llmclient/` with a `go.mod` for `go.saifmahmud.name/pkg/llm/llmclient` and a `VERSION` of 0.1.0. The go directive comes from `.go-version`. It requires, at their latest releases:
  - the published `llm/llmschema`, `http/httpclient` and `config/configvalue`;
  - `golang.org/x/time` and `google.golang.org/protobuf`;
  - OpenTelemetry trace, metric and `semconv/v1.43.0`;
  - `github.com/openai/openai-go/v3`, `github.com/anthropics/anthropic-sdk-go/v2`, fx and testify.

  Add a `Makefile` that includes `make/module.mk`, and `openai/` and `anthropic/` subpackage directories. Run `make gowork`. Done when `go build ./...` passes and `go.work` lists the module.

## 2. Core: config, providers and wiring

- [x] 2.1 Write tests first for "Clients are named and built from operator config", "Providers register by name" and "Provider settings are checked at startup", against an internal fake `Model` and provider. Then implement (design decisions 1 and 2):
  - `Config`, with the `timeout()` resolver and `DefaultTimeout`, `max_retries` as `*int`, and the raw `options` map;
  - `Model`, `Capabilities`, `EmbeddingModel`, `Provider` and `ProviderParams`;
  - core's `Module` (`fx.Module("llmclient", ...)`) with the registry collector over the exported `ProvidersGroup` tag and its duplicate check;
  - `ProvideProvider`, `ProvideClient` and `ProvideStreamClient` (each taking `anns ...fx.Annotation`), `NameTag`, and `New` with `Params` (including the optional `Logger` and `StreamOnly`);
  - `ErrUnknownProvider`, `ErrDuplicateProvider`, `ErrInvalidName` and `ErrUnsupportedSetting` in `errors.go`.

  Done when the tests run and pass, including a custom provider recorded as a built-in provider would be, a client built with `New` and no fx, a client name declared twice failing startup naming it, a provider registered twice failing with no client declared, and a constructor using `fx.ParamTags` through `anns`.
- [x] 2.2 Write tests first for "HTTP goes through httpclient". Then compose `httpclient.ProvideClient(name, …)` from the config's `http` section, inject it by `httpclient.NameTag(name)`, and hand the provider a copy with `Timeout` 0. Refuse a nonzero `http.timeout` (design decision 3). Done when:
  - an `httpclient.ProvideMiddleware(name, …)` sees every request;
  - a fake host that streams for longer than httpclient's `DefaultTimeout` completes, under `testing/synctest`.
- [x] 2.3 Write tests first for "API keys rotate without a restart". Then open the `api_key` reloader with the client's `Logger`, and hand providers `ProviderParams.APIKey` (design decision 5). Done when a test that replaces the key file sees the new key in requests after the reload interval, and a test logger receives the reloader's record for an unreadable key file.

## 3. Core: completion, streaming and pacing

- [x] 3.1 Write tests first for "Completion", "Refusals keep their usage" and "Streaming", over the fake model. Then implement in core (design decision 4):
  - the request, response, usage and `Stop` types;
  - `Client.Complete`, `Client.Stream`, `SupportsLogprobs` and `SupportsTemperature`, with `Request.Schema` wired through `Model.Wire`;
  - the empty-final-message check, the `timeout` context for `Complete` only, and the capability checks;
  - `ErrContentFiltered`, `ErrEmptyFinalMessage`, `ErrNoChoices` and `ErrStreamOnly`.

  Done when the tests run and pass, including a refusal mid-stream carrying its usage.
- [x] 3.2 Write tests first for "Requests are paced per client". Then implement `requests_per_minute` pacing (design decision 8). Done when the test, under `testing/synctest`, shows three concurrent calls a second apart at 60 per minute, and a cancelled wait returns the context's error.

## 4. Core: usage recording and telemetry

- [x] 4.1 Write tests first for "Every attempt's usage is recorded". Then implement in `usage.go` (design decision 7):
  - the per-call span with the gen_ai attributes from semconv v1.41.0, and the `gen_ai.client.token.usage` and `gen_ai.client.operation.duration` histograms from its `genaiconv`, through injected optional providers (design.md Deviations: v1.43.0 has no gen_ai);
  - `Recorder`, `Call`, `AsRecorder` and `WithRecorder`, with `Record` given `context.WithoutCancel(ctx)`.

  Done when the tests pass with an in-memory span recorder and metric reader, covering a success, a refusal, a provider error and a cancelled call, with the recorder's context uncancelled but carrying the caller's values, and no globals touched.

## 5. Core: structured answers

- [x] 5.1 Write tests first for "Structured answers" and "One retry on violations". Then implement `Structured[T]`, `ErrInvalidAnswer` and `ErrTruncated` (design decision 6). The tests cover:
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
- [x] 5.2 Write tests first for "Embeddings". Then implement `ProvideEmbedder` (taking `anns ...fx.Annotation`), `Embedder` and `Embedder.Embed` over `EmbeddingModel`, with support decided by the type assertion (design decision 9). Done when the tests pass, including a provider without the capability failing startup.

## 6. openai provider

- [x] 6.1 Write tests first against a fake Chat Completions host built on `httptest.Server`. Then implement `llmclient/openai`'s provider and `Module` over openai-go v3 (design decisions 2–5). It needs:
  - its options (`reasoning_effort`, `organization`);
  - request mapping, including images as data URLs and the schema as strict `json_schema` from `Wire`;
  - the stop, usage and logprob mappings, with the content-filter stop as `ErrContentFiltered`;
  - streaming with usage;
  - `Capabilities` (logprobs only at effort `none`, temperature), and the key applied per request from `ProviderParams.APIKey`;
  - `EmbeddingModel` over the embeddings endpoint;
  - services built with `NewChatCompletionService` and `NewEmbeddingService` and an explicit base URL, so no environment default applies (design decision 5).

  Done when the tests run and pass, including the anthropic-only `thinking` option failing startup, `max_retries: 0` disabling the SDK's retries, and `OPENAI_BASE_URL`, `OPENAI_API_KEY`, `OPENAI_PROJECT_ID` and `OPENAI_CUSTOM_HEADERS` set with `t.Setenv` never reaching the fake host.
- [x] 6.2 Add the openai live test, which skips under `-short` and unless `LLMCLIENT_OPENAI_LIVE_BASE_URL`, `_API_KEY` and `_MODEL` are set. It runs one `Complete` and one `Structured` call (design decision 10). Done when it is skipped in `make test` and its skip message names the variables.

## 7. anthropic provider

- [x] 7.1 Write tests first against a fake Messages host. Then implement `llmclient/anthropic`'s provider and `Module` over anthropic-sdk-go v2. It needs:
  - its options (`thinking`, `reasoning_effort`);
  - the 16000 default for `max_output_tokens`, and the startup check against the SDK's non-streaming guard on clients that can complete;
  - request mapping with images as base64 blocks, and the schema as structured output from `Wire`;
  - the refusal as `ErrContentFiltered`;
  - the stop mapping;
  - the usage mapping with cache tokens added into Input, including streamed revisions;
  - `Capabilities` with no logprobs or temperature, no `EmbeddingModel`, and the key applied per request from `ProviderParams.APIKey`;
  - the SDK client built with `option.WithoutEnvironmentDefaults()` and an explicit base URL (design decision 5).

  Done when the tests run and pass, including a cached call whose Input counts the cache-read and cache-write tokens, and `ANTHROPIC_BASE_URL`, `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` and `ANTHROPIC_CUSTOM_HEADERS` set with `t.Setenv` never reaching the fake host.
- [x] 7.2 Add the anthropic live test, which skips under `-short` and unless the `LLMCLIENT_ANTHROPIC_LIVE_*` variables are set. It runs one `Complete` and one `Structured` call. Done when it is skipped in `make test` and its skip message names the variables.

## 8. Docs

- [x] 8.1 Write `llm/llmclient/README.md`:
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
- [x] 8.2 Add a client section to `docs/llm.md` from design decisions 1, 3, 5, 6, 7 and 8, and a root README Modules row. Done when the links resolve.

## 9. Verification

- [x] 9.1 Verification on `llm/llmclient`: `make fix`, `make lint`, `make test` (race), `make vulncheck`, then `make check-generated` at the repo root for the proto fixtures. Done when all five pass.
- [x] 9.2 `make sweep` across every module. If it fails, fix it and repeat 9.1–9.2 until it passes.

## 10. Review fixes (round 1)

- [x] 10.1 openai: a non-empty `refusal`, in the message or a stream delta, sets `StopContentFilter` and returns `ErrContentFiltered` with usage in Complete and Stream, so Structured doesn't retry it.
- [x] 10.2 Client.Stream refuses a request carrying Tools or Logprobs with `ErrUnsupportedSetting`.
- [x] 10.3 openai: logprobs supported when `reasoning_effort` is empty or `none`.
- [x] 10.4 openai: temperature supported only when `reasoning_effort` is empty or `none`; README capability notes updated.
- [x] 10.5 anthropic: Complete passes `option.WithRequestTimeout` with the client's timeout, tested through the request's `X-Stainless-Timeout` header; the startup guard still applies.
- [x] 10.6 Structured compiles the full schema before the first call and fails with `llmschema.ErrInvalidSchema` without sending.
- [x] 10.7 openai: Embed fails with `ErrEmbeddingMismatch` unless every input got exactly one vector.
- [x] 10.8 Spans set the gen_ai usage attributes only when the provider reported usage.
- [x] 10.9 Client.prepare refuses images on an assistant turn with `ErrUnsupportedSetting`.
- [x] 10.10 Re-run 9.1 and 9.2.

## 11. Review fixes (round 2)

- [x] 11.1 Move the embedding-count check into core: `Embedder.Embed` fails with `llmclient.ErrEmbeddingMismatch` unless the model returned exactly one non-nil vector per input, for every provider; `openai.ErrEmbeddingMismatch` is dropped and the openai index checks report through the core sentinel.
- [x] 11.2 anthropic: an unset `max_output_tokens` defaults to 16000 lowered to the model's non-streaming limit where the SDK has one; only a configured cap is refused.
- [x] 11.3 Structured builds a proto message's schema with `protobuf.FromProto` from its descriptor when no schema is given; tested with a `Timestamp`.
- [x] 11.4 anthropic: the startup check uses the client's timeout, keeping the per-model non-streaming token limit; README matches.
- [x] 11.5 A paced wait that would outlast the call's deadline returns an error matching `context.DeadlineExceeded`.
- [x] 11.6 Token-usage samples are recorded only for a token type with tokens, so embeddings record no zero output sample.
- [x] 11.7 Structured doesn't add a second "validating answer" prefix to a non-violation Validate failure.
- [x] 11.8 Godoc symbol references are [Name] / [pkg.Name] links, and comment lines are wrapped within 120 columns.
- [x] 11.9 Re-run 9.1 and 9.2.

## 12. Review fixes (round 3)

- [x] 12.1 openai: `reasoning_effort` is checked against openai-go's efforts (none, minimal, low, medium, high, xhigh, max) and an unknown one fails with `ErrUnsupportedSetting` naming the value and provider.
- [x] 12.2 README: reasoning models should set `reasoning_effort` explicitly so the capability checks are accurate; the capability rule is unchanged.
- [x] 12.3 openai: `parallel_tool_calls` is sent only when `Request.ParallelToolCalls` is true.
- [x] 12.4 Each Structured attempt is recorded with its outcome: an answer failing its schema or decoding as `ErrInvalidAnswer` (`error.type` invalid_answer), one cut off as `ErrTruncated`.
- [x] 12.5 `Response.FinishReason` and `StreamResult.FinishReason` carry the provider's own finish reason, recorded on the span.
- [x] 12.6 An option of the wrong type fails with `ErrUnsupportedSetting` naming the setting and provider.
- [x] 12.7 The api_key reloader's Check rejects an empty key with `ErrEmptyAPIKey`, keeping the last good key and logging the rejection.
- [x] 12.8 Re-run 9.1 and 9.2.

## 13. Review fixes (round 4)

- [x] 13.1 A file-backed API key that's empty when the client is built fails New with `ErrEmptyAPIKey`, naming the client.
- [x] 13.2 A request with no messages fails with `ErrEmptyFinalMessage` before sending; godoc and README cover it.
- [x] 13.3 Request.ParallelToolCalls and the README say false disables parallel calls on anthropic but leaves openai at its default, which allows them; round 3's behaviour stays.
- [x] 13.4 Client.prepare checks Schema.Name with Structured's rule and fails with `ErrUnsupportedSetting` before sending.
- [x] 13.5 Embed with no inputs returns no vectors and zero usage, before pacing and without recording.
- [x] 13.6 The registration and the composed httpclient config constructors take an fx.In struct with the tag on its field, not constant fx.ParamTags.
- [x] 13.7 Re-run 9.1 and 9.2.

## 14. Review fixes (round 5)

- [x] 14.1 New with no HTTPClient builds one from the config's http section through httpclient's NewProvider, named and instrumented through Params' providers, then applies the zero-timeout copy.
- [x] 14.2 A call's span, duration histogram and Call.Duration measure the provider's time, before a Structured attempt's judging.
- [x] 14.3 ProvideClient validates the Config before the provider lookup, so a missing provider reports as New reports it.
- [x] 14.4 `ProviderParams.Embedding` tells the provider it's building an embedder; core refuses max_output_tokens and openai refuses reasoning_effort on an embedder.
- [x] 14.5 `Tool.ParametersJSON` treats []byte, string and jsontext.Value as raw JSON; both providers send parameters through it.
- [x] 14.6 Re-run 9.1 and 9.2 after the last edit.

## 15. Review fixes (round 6)

- [x] 15.1 README: operators set max_output_tokens for any anthropic model whose output cap is below 16000, such as claude-3-5-haiku at 8192; the default stays.
- [x] 15.2 The Recorder runs before the span ends, so a recorder can annotate the gen_ai span through its context.
- [x] 15.3 New with a nil Provider fails with `ErrUnknownProvider`, naming the client.
- [x] 15.4 `ProviderParams.Timeout` carries core's resolved timeout; anthropic uses it for its request timeout and startup check.
- [x] 15.5 The Config is validated once on each path: provideNamed on the fx path, New and NewEmbedder standalone.
- [x] 15.6 Provider godocs link [llmclient.Provider], [llmclient.Model] and [New].
- [x] 15.7 Task 4.1's text names semconv v1.41.0's genaiconv.
- [x] 15.8 Re-run 9.1 and 9.2 after the last edit.

## 16. Review fixes (round 7, final)

- [x] 16.1 Client.prepare checks every tool's parameters decode to a JSON object, failing with `ErrUnsupportedSetting` before pacing or recording.
- [x] 16.2 `StreamResult.Model`, set by both providers, is recorded on a stream's span as gen_ai.response.model.
- [x] 16.3 The fx path validates in build, not in an fx-wired constructor: provideNamed hands build the registry, which looks the provider up after validating.
- [x] 16.4 build's doc comment sits above func build.
- [x] 16.5 openai leaves out an empty earlier turn, as anthropic does.
- [x] 16.6 Re-run 9.1 and 9.2 after the last edit.

## Workflow follow-up

- Archive the change on its branch, recording deviations and review fixes in design.md and checking `docs/llm.md`'s client section against the flagged rationale.
