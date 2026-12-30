package openai_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/llm/llmclient"
	"go.saifmahmud.name/pkg/llm/llmclient/openai"
	"go.saifmahmud.name/pkg/llm/llmschema"
)

type answer struct {
	Summary string `json:"summary" jsonschema:"maxLength=40"`
}

func TestCompleteMapsTheRequestAndTheAnswer(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(completion("Paris", "stop")))

	cfg := config(h)
	cfg.MaxOutputTokens = 300
	cfg.Config.Options = map[string]any{"reasoning_effort": "low", "organization": "org-1"}
	require.NoError(t, cfg.Config.APIKey.UnmarshalText([]byte("sk-1")))

	schema, err := llmschema.Reflect[answer]()
	require.NoError(t, err)

	req := llmclient.Request{
		System: "be brief",
		Messages: []llmclient.Message{
			llmclient.UserMessage("look", llmclient.ImagePart{Bytes: []byte("png"), MIME: "image/png", Detail: "low"}),
			llmclient.AssistantMessage("I see"),
			llmclient.UserMessage("Capital of France?"),
		},
		Schema:         &llmclient.Schema{Name: "answer", Schema: schema},
		IdempotencyKey: "call-1",
	}

	resp, err := client(t, cfg, h.Client()).Complete(t.Context(), req)
	require.NoError(t, err)

	assert.Equal(t, llmclient.Response{
		Text:         "Paris",
		Stop:         llmclient.StopEnd,
		Model:        "gpt-test",
		FinishReason: "stop",
		Usage: llmclient.Usage{
			InputTokens:     20,
			OutputTokens:    5,
			CacheReadTokens: 8,
			ReasoningTokens: 2,
		},
	}, resp)

	reqs := h.Requests()
	require.Len(t, reqs, 1)

	got := reqs[0]
	assert.Equal(t, "/v1/chat/completions", got.path)
	assert.Equal(t, "Bearer sk-1", got.header.Get("Authorization"))
	assert.Equal(t, "org-1", got.header.Get("Openai-Organization"))
	assert.Equal(t, "call-1", got.header.Get("Idempotency-Key"))
	assert.Equal(t, "gpt-test", got.body["model"])
	assert.Equal(t, "low", got.body["reasoning_effort"])
	assert.InDelta(t, 300, got.body["max_completion_tokens"], 0)

	msgs, ok := got.body["messages"].([]any)
	require.True(t, ok)
	require.Len(t, msgs, 4)
	assert.Equal(t, map[string]any{"role": "system", "content": "be brief"}, msgs[0])
	assert.Equal(t, map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "look"},
		map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": "data:image/png;base64,cG5n", "detail": "low"},
		},
	}}, msgs[1])
	assert.Equal(t, map[string]any{"role": "assistant", "content": "I see"}, msgs[2])

	format, ok := got.body["response_format"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "json_schema", format["type"])

	jsonSchema, ok := format["json_schema"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "answer", jsonSchema["name"])
	assert.Equal(t, true, jsonSchema["strict"])
	assert.Equal(t, map[string]any{
		"type": "object",
		"properties": map[string]any{
			"summary": map[string]any{"type": "string", "description": "At most 40 characters long."},
		},
		"required":             []any{"summary"},
		"additionalProperties": false,
	}, jsonSchema["schema"])
}

func TestCompleteMapsToolCalls(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(`{"id":"c1","object":"chat.completion","created":1,"model":"gpt-test",`+
		`"choices":[{"index":0,"finish_reason":"tool_calls","logprobs":null,"message":{"role":"assistant",`+
		`"content":null,"tool_calls":[{"id":"t1","type":"function","function":{"name":"lookup",`+
		`"arguments":"{\"q\":\"x\"}"}}]}}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`))

	req := ask("find x")
	req.Tools = []llmclient.Tool{
		{
			Name:        "lookup",
			Description: "Looks things up.",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{"q": map[string]any{"type": "string"}},
			},
		},
	}
	req.ParallelToolCalls = true

	resp, err := client(t, config(h), h.Client()).Complete(t.Context(), req)
	require.NoError(t, err)

	assert.Equal(t, llmclient.StopToolCalls, resp.Stop)
	assert.Equal(t, []llmclient.ToolCall{{Name: "lookup", Arguments: `{"q":"x"}`}}, resp.ToolCalls)

	body := h.Requests()[0].body
	assert.Equal(t, true, body["parallel_tool_calls"])
	assert.Equal(t, "auto", body["tool_choice"])

	tools, ok := body["tools"].([]any)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"type": "function", "function": map[string]any{
		"name":        "lookup",
		"description": "Looks things up.",
		"parameters": map[string]any{
			"type":       "object",
			"properties": map[string]any{"q": map[string]any{"type": "string"}},
		},
	}}, tools[0])
}

func TestCompleteMapsLogprobsAtEffortNone(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(`{"id":"c1","object":"chat.completion","created":1,"model":"gpt-test",`+
		`"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"yes"},`+
		`"logprobs":{"content":[{"token":"yes","logprob":-0.25,"bytes":null,"top_logprobs":[]}]}}],`+
		`"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`))

	cfg := config(h)
	cfg.Config.Options = map[string]any{"reasoning_effort": "none"}

	c := client(t, cfg, h.Client())
	require.True(t, c.SupportsLogprobs())
	require.True(t, c.SupportsTemperature())

	req := ask("yes?")
	req.Logprobs = true

	resp, err := c.Complete(t.Context(), req)
	require.NoError(t, err)

	assert.Equal(t, []llmclient.TokenLogprob{{Token: "yes", Logprob: -0.25}}, resp.Logprobs)
	assert.Equal(t, true, h.Requests()[0].body["logprobs"])

	other := config(h)
	other.Config.Options = map[string]any{"reasoning_effort": "low"}
	assert.False(t, client(t, other, h.Client()).SupportsLogprobs())
}

func TestCompleteReturnsContentFilteredWithUsage(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(completion("", "content_filter")))

	resp, err := client(t, config(h), h.Client()).Complete(t.Context(), ask("hi"))

	require.ErrorIs(t, err, llmclient.ErrContentFiltered)
	assert.Equal(t, llmclient.StopContentFilter, resp.Stop)
	assert.Equal(t, int64(20), resp.Usage.InputTokens)
}

func TestCompleteReturnsNoChoicesWithUsage(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(`{"id":"c1","object":"chat.completion","created":1,"model":"gpt-test",`+
		`"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":0,"total_tokens":9}}`))

	resp, err := client(t, config(h), h.Client()).Complete(t.Context(), ask("hi"))

	require.ErrorIs(t, err, llmclient.ErrNoChoices)
	assert.Equal(t, int64(9), resp.Usage.InputTokens)
}

func TestCompleteMapsTheLengthStop(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(completion(`{"summ`, "length")))

	resp, err := client(t, config(h), h.Client()).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)

	assert.Equal(t, llmclient.StopLength, resp.Stop)
}

func TestStreamHandsPiecesAndUsage(t *testing.T) {
	t.Parallel()

	h := newHost(t, sse(
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"Hel"}}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":"stop"}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[],"usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}`,
	))

	var got []string

	result, err := client(t, config(h), h.Client()).Stream(t.Context(), ask("hi"), func(s string) error {
		got = append(got, s)

		return nil
	})
	require.NoError(t, err)

	assert.Equal(t, []string{"Hel", "lo"}, got)
	assert.Equal(t, llmclient.StreamResult{
		Usage:         llmclient.Usage{InputTokens: 4, OutputTokens: 2},
		UsageReported: true,
		Stop:          llmclient.StopEnd,
		FinishReason:  "stop",
		Model:         "gpt-test",
	}, result)

	options, ok := h.Requests()[0].body["stream_options"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, true, options["include_usage"])
}

func TestStreamRefusalKeepsTheUsage(t *testing.T) {
	t.Parallel()

	h := newHost(t, sse(
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"I"}}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"content_filter"}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[],"usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}`,
	))

	result, err := client(t, config(h), h.Client()).Stream(t.Context(), ask("hi"), func(string) error { return nil })

	require.ErrorIs(t, err, llmclient.ErrContentFiltered)
	assert.Equal(t, llmclient.Usage{InputTokens: 4, OutputTokens: 1}, result.Usage)
}

func TestAStreamWithoutAFinishReasonIsIncomplete(t *testing.T) {
	t.Parallel()

	const piece = `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"The refund limit is"}}]}`

	cases := map[string]func(http.ResponseWriter, received){
		"response ends": unmarked(piece),
		"[DONE]":        sse(piece),
	}

	for name, respond := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, respond)

			var got []string

			result, err := client(t, config(h), h.Client()).Stream(t.Context(), ask("hi"), func(s string) error {
				got = append(got, s)

				return nil
			})

			require.ErrorIs(t, err, llmclient.ErrStreamIncomplete)
			assert.Equal(t, []string{"The refund limit is"}, got)
			assert.Equal(t, llmclient.StreamResult{Model: "gpt-test"}, result)
		})
	}
}

func TestAStreamCutAfterItsFinishReasonIsComplete(t *testing.T) {
	t.Parallel()

	h := newHost(t, unmarked(
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"Hello"}}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
	))

	result, err := client(t, config(h), h.Client()).Stream(t.Context(), ask("hi"), func(string) error { return nil })

	require.NoError(t, err)
	assert.Equal(t, llmclient.StopEnd, result.Stop)
	assert.False(t, result.UsageReported)
}

func TestEmbedReturnsVectorsInInputOrder(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(`{"object":"list","model":"emb","data":[`+
		`{"object":"embedding","index":1,"embedding":[0.5,0.25]},{"object":"embedding","index":0,"embedding":[1,2]}],`+
		`"usage":{"prompt_tokens":6,"total_tokens":6}}`))

	cfg := config(h)
	require.NoError(t, cfg.Config.APIKey.UnmarshalText([]byte("sk-e")))

	e, err := llmclient.NewEmbedder(
		llmclient.Params{Name: "vectors", Spec: cfg, Provider: openai.New, HTTPClient: h.Client()},
	)
	require.NoError(t, err)

	vectors, usage, err := e.Embed(t.Context(), []string{"a", "b"})
	require.NoError(t, err)

	assert.Equal(t, [][]float32{{1, 2}, {0.5, 0.25}}, vectors)
	assert.Equal(t, llmclient.Usage{InputTokens: 6}, usage)

	got := h.Requests()[0]
	assert.Equal(t, "/v1/embeddings", got.path)
	assert.Equal(t, "Bearer sk-e", got.header.Get("Authorization"))
	assert.Equal(t, []any{"a", "b"}, got.body["input"])
}

func TestTheAPIKeyIsReadOnEveryCall(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(completion("ok", "stop")))

	model, err := openai.New(
		config(h),
		llmclient.ProviderParams{HTTPClient: h.Client(), APIKey: rotating("k-1", "k-2")},
	)
	require.NoError(t, err)

	for range 2 {
		_, err = model.Complete(t.Context(), ask("hi"))
		require.NoError(t, err)
	}

	reqs := h.Requests()
	require.Len(t, reqs, 2)
	assert.Equal(t, "Bearer k-1", reqs[0].header.Get("Authorization"))
	assert.Equal(t, "Bearer k-2", reqs[1].header.Get("Authorization"))
}

func TestMaxRetriesZeroTurnsOffTheSDKsRetries(t *testing.T) {
	t.Parallel()

	failing := func(w http.ResponseWriter, _ received) {
		w.Header().Set("Retry-After-Ms", "1")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"boom"}}`)
	}

	cases := map[string]struct {
		retries *int
		want    int
	}{
		"zero":  {retries: new(0), want: 1},
		"unset": {want: 3},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, failing)

			cfg := config(h)
			cfg.MaxRetries = tc.retries

			_, err := client(t, cfg, h.Client()).Complete(t.Context(), ask("hi"))

			require.Error(t, err)
			assert.Len(t, h.Requests(), tc.want)
		})
	}
}

func TestThinkingFailsStartup(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(completion("ok", "stop")))

	a := fx.New(
		fx.NopLogger,
		httpclient.Module,
		llmclient.Module,
		openai.Module,
		llmclient.ProvideClient("chat", func() llmclient.Spec {
			cfg := config(h)
			cfg.Config.Options = map[string]any{"thinking": "adaptive"}

			return cfg
		}),
		fx.Invoke(fx.Annotate(func(*llmclient.Client) {}, fx.ParamTags(llmclient.NameTag("chat")))),
	)

	require.ErrorIs(t, a.Err(), llmclient.ErrUnsupportedSetting)
	assert.Contains(t, a.Err().Error(), "thinking on provider openai")
	assert.Empty(t, h.Requests())
}

func TestModuleRegistersOpenAI(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(completion("ok", "stop")))

	var got struct {
		fx.In

		Client *llmclient.Client `name:"llmclient:client:chat"`
	}

	fxtest.New(t,
		fx.NopLogger,
		httpclient.Module,
		llmclient.Module,
		openai.Module,
		llmclient.ProvideClient("chat", func() llmclient.Spec { return config(h) }),
		fx.Populate(&got),
	).RequireStart().RequireStop()

	resp, err := got.Client.Complete(t.Context(), ask("hi"))
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Text)
}

func TestTheEnvironmentNeverReachesARequest(t *testing.T) {
	leak := newHost(t, reply(completion("leak", "stop")))
	h := newHost(t, reply(completion("ok", "stop")))

	t.Setenv("OPENAI_BASE_URL", leak.URL+"/v1")
	t.Setenv("OPENAI_API_KEY", "sk-env")
	t.Setenv("OPENAI_ORG_ID", "org-env")
	t.Setenv("OPENAI_PROJECT_ID", "proj-env")
	t.Setenv("OPENAI_CUSTOM_HEADERS", "X-Leak: yes")

	cfg := config(h)
	require.NoError(t, cfg.Config.APIKey.UnmarshalText([]byte("sk-config")))

	_, err := client(t, cfg, h.Client()).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)

	e, err := llmclient.NewEmbedder(
		llmclient.Params{Name: "vectors", Spec: config(h), Provider: openai.New, HTTPClient: h.Client()},
	)
	require.NoError(t, err)

	_, _, _ = e.Embed(t.Context(), []string{"a"})

	assert.Empty(t, leak.Requests())

	reqs := h.Requests()
	require.Len(t, reqs, 2)

	for _, r := range reqs {
		assert.Empty(t, r.header.Get("X-Leak"))
		assert.Empty(t, r.header.Get("Openai-Project"))
		assert.Empty(t, r.header.Get("Openai-Organization"))
	}

	assert.Equal(t, "Bearer sk-config", reqs[0].header.Get("Authorization"))
	assert.Empty(t, reqs[1].header.Get("Authorization"))

	var sent *http.Request

	captured := &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		sent = r

		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(completion("ok", "stop"))),
			Request:    r,
		}, nil
	})}

	production := llmclient.Spec{Config: llmclient.Config{Provider: "openai", Model: "gpt-test"}}

	_, err = client(t, production, captured).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)
	require.NotNil(t, sent)
	assert.Equal(t, "https://api.openai.com/v1/chat/completions", sent.URL.String())
}

func TestAKeyFileRotatesThroughTheProvider(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(completion("ok", "stop")))

	path := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(path, []byte("sk-file\n"), 0o600))

	cfg := config(h)
	require.NoError(t, cfg.Config.APIKey.UnmarshalText([]byte("file://"+path)))

	_, err := client(t, cfg, h.Client()).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)

	assert.Equal(t, "Bearer sk-file", h.Requests()[0].header.Get("Authorization"))
}

// rotating returns an APIKey func giving each key in turn, then the last.
func rotating(keys ...string) func() string {
	next := 0

	return func() string {
		key := keys[min(next, len(keys)-1)]
		next++

		return key
	}
}

// roundTripper adapts a function to an http.RoundTripper.
type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestCapabilitiesFollowTheReasoningEffort(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{"": true, "none": true, "low": false, "high": false}

	for effort, want := range cases {
		t.Run("effort "+effort, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, reply(completion("ok", "stop")))

			cfg := config(h)

			if effort != "" {
				cfg.Config.Options = map[string]any{"reasoning_effort": effort}
			}

			c := client(t, cfg, h.Client())

			assert.Equal(t, want, c.SupportsLogprobs())
			assert.Equal(t, want, c.SupportsTemperature())

			temperature := 0.5
			req := ask("hi")
			req.Temperature = &temperature

			_, err := c.Complete(t.Context(), req)

			if !want {
				require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
				assert.Empty(t, h.Requests())

				return
			}

			require.NoError(t, err)
			assert.InDelta(t, 0.5, h.Requests()[0].body["temperature"], 0)
		})
	}
}

func TestCompleteReturnsARefusalAsContentFiltered(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(refusal))

	resp, err := client(t, config(h), h.Client()).Complete(t.Context(), ask("hi"))

	require.ErrorIs(t, err, llmclient.ErrContentFiltered)
	assert.Equal(t, llmclient.StopContentFilter, resp.Stop)
	assert.Equal(t, int64(20), resp.Usage.InputTokens)
}

func TestStructuredDoesNotRetryARefusal(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(refusal))

	_, usage, err := llmclient.Structured[answer](t.Context(), client(t, config(h), h.Client()), ask("hi"))

	require.ErrorIs(t, err, llmclient.ErrContentFiltered)
	assert.Equal(t, int64(20), usage.InputTokens)
	assert.Len(t, h.Requests(), 1)
}

func TestStreamReturnsARefusalAsContentFiltered(t *testing.T) {
	t.Parallel()

	h := newHost(t, sse(
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{"refusal":"I can't"}}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[],"usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}`,
	))

	var got []string

	result, err := client(t, config(h), h.Client()).Stream(t.Context(), ask("hi"), func(s string) error {
		got = append(got, s)

		return nil
	})

	require.ErrorIs(t, err, llmclient.ErrContentFiltered)
	assert.Empty(t, got)
	assert.Equal(t, llmclient.StopContentFilter, result.Stop)
	assert.Equal(t, llmclient.Usage{InputTokens: 4, OutputTokens: 2}, result.Usage)
}

func TestEmbedFailsUnlessEveryInputGetsOneVector(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"missing":  `[{"object":"embedding","index":0,"embedding":[1]}]`,
		"repeated": `[{"object":"embedding","index":0,"embedding":[1]},{"object":"embedding","index":0,"embedding":[2]}]`,
		"outside":  `[{"object":"embedding","index":0,"embedding":[1]},{"object":"embedding","index":2,"embedding":[2]}]`,
	}

	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHost(
				t,
				reply(`{"object":"list","model":"emb","data":`+data+`,"usage":{"prompt_tokens":2,"total_tokens":2}}`),
			)

			e, err := llmclient.NewEmbedder(
				llmclient.Params{Name: "vectors", Spec: config(h), Provider: openai.New, HTTPClient: h.Client()},
			)
			require.NoError(t, err)

			vectors, _, err := e.Embed(t.Context(), []string{"a", "b"})

			require.ErrorIs(t, err, llmclient.ErrEmbeddingMismatch)
			assert.Nil(t, vectors)
		})
	}
}

// refusal is a Chat Completions response whose strict-schema answer the model refused.
const refusal = `{"id":"c1","object":"chat.completion","created":1,"model":"gpt-test","choices":[{"index":0,` +
	`"message":{"role":"assistant","content":null,"refusal":"I can't help with that."},"finish_reason":"stop",` +
	`"logprobs":null}],"usage":{"prompt_tokens":20,"completion_tokens":5,"total_tokens":25}}`

func TestReasoningEffortIsChecked(t *testing.T) {
	t.Parallel()

	for _, effort := range []string{"hgih", "None"} {
		t.Run(effort, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, reply(completion("ok", "stop")))

			cfg := config(h)
			cfg.Config.Options = map[string]any{"reasoning_effort": effort}

			_, err := llmclient.New(llmclient.Params{Name: "chat", Spec: cfg, Provider: openai.New})

			require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
			assert.Contains(t, err.Error(), `reasoning_effort "`+effort+`" on provider openai`)
		})
	}

	for _, effort := range []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"} {
		cfg := llmclient.Spec{Config: llmclient.Config{
			Provider: "openai",
			Model:    "gpt-test",
			Options:  map[string]any{"reasoning_effort": effort},
		}}

		_, err := llmclient.New(llmclient.Params{Name: "chat", Spec: cfg, Provider: openai.New})
		require.NoError(t, err, effort)
	}
}

func TestAnOptionOfTheWrongTypeNamesItAndTheProvider(t *testing.T) {
	t.Parallel()

	cfg := llmclient.Spec{
		Config: llmclient.Config{Provider: "openai", Model: "gpt-test", Options: map[string]any{"organization": 5}},
	}

	_, err := llmclient.New(llmclient.Params{Name: "chat", Spec: cfg, Provider: openai.New})

	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
	assert.Contains(t, err.Error(), "organization on provider openai")
}

func TestParallelToolCallsIsSentOnlyWhenAskedFor(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(completion("ok", "stop")))

	req := ask("find x")
	req.Tools = []llmclient.Tool{{Name: "lookup", Parameters: map[string]any{"type": "object"}}}

	_, err := client(t, config(h), h.Client()).Complete(t.Context(), req)
	require.NoError(t, err)

	body := h.Requests()[0].body
	assert.NotContains(t, body, "parallel_tool_calls")
	assert.Equal(t, "auto", body["tool_choice"])
}

func TestTheProvidersFinishReasonIsKept(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(completion("ok", "stop")))

	resp, err := client(t, config(h), h.Client()).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)
	assert.Equal(t, "stop", resp.FinishReason)

	s := newHost(t, sse(
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"length"}]}`,
	))

	result, err := client(t, config(s), s.Client()).Stream(t.Context(), ask("hi"), func(string) error { return nil })
	require.NoError(t, err)
	assert.Equal(t, "length", result.FinishReason)
	assert.Equal(t, llmclient.StopLength, result.Stop)
}

func TestAnEmbedderRefusesReasoningEffort(t *testing.T) {
	t.Parallel()

	cfg := llmclient.Spec{
		Config: llmclient.Config{Provider: "openai", Model: "emb", Options: map[string]any{"reasoning_effort": "low"}},
	}

	_, err := llmclient.NewEmbedder(llmclient.Params{Name: "vectors", Spec: cfg, Provider: openai.New})

	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
	assert.Contains(t, err.Error(), "reasoning_effort on an embedder on provider openai")
}

func TestToolParametersGivenAsJSONTextAreSentAsWritten(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(completion("ok", "stop")))

	req := ask("find x")
	req.Tools = []llmclient.Tool{{Name: "lookup", Parameters: `{"type":"object","properties":{"q":{"type":"string"}}}`}}

	_, err := client(t, config(h), h.Client()).Complete(t.Context(), req)
	require.NoError(t, err)

	tools, ok := h.Requests()[0].body["tools"].([]any)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"type": "function", "function": map[string]any{
		"name": "lookup",
		"parameters": map[string]any{
			"type":       "object",
			"properties": map[string]any{"q": map[string]any{"type": "string"}},
		},
	}}, tools[0])
}

func TestToolParametersKeepTheirOrderAndNumbers(t *testing.T) {
	t.Parallel()

	const parameters = `{"type":"object","properties":{"reasoning":{"type":"string"},` +
		`"answer":{"type":"integer","maximum":9007199254740993}},"required":["reasoning","answer"]}`

	h := newHost(t, reply(completion("ok", "stop")))

	req := ask("decide")
	req.Tools = []llmclient.Tool{{Name: "decide", Description: "Decides.", Parameters: parameters}}

	_, err := client(t, config(h), h.Client()).Complete(t.Context(), req)
	require.NoError(t, err)

	assert.Contains(t, h.Requests()[0].raw, `"parameters":`+parameters)
}

func TestAnEmptyEarlierTurnIsLeftOut(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(completion("ok", "stop")))

	req := llmclient.Request{Messages: []llmclient.Message{
		llmclient.UserMessage("hi"),
		llmclient.AssistantMessage(""),
		llmclient.UserMessage("again"),
	}}

	_, err := client(t, config(h), h.Client()).Complete(t.Context(), req)
	require.NoError(t, err)

	msgs, ok := h.Requests()[0].body["messages"].([]any)
	require.True(t, ok)
	assert.Equal(t, []any{
		map[string]any{"role": "user", "content": "hi"},
		map[string]any{"role": "user", "content": "again"},
	}, msgs)
}

func TestAStreamReportsItsModel(t *testing.T) {
	t.Parallel()

	h := newHost(t, sse(
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-test-2026","choices":[{"index":0,"delta":{"content":"x"},"finish_reason":"stop"}]}`,
	))

	result, err := client(t, config(h), h.Client()).Stream(t.Context(), ask("hi"), func(string) error { return nil })
	require.NoError(t, err)
	assert.Equal(t, "gpt-test-2026", result.Model)
}
