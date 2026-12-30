package anthropic_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/llm/llmclient"
	"go.saifmahmud.name/pkg/llm/llmclient/anthropic"
	"go.saifmahmud.name/pkg/llm/llmschema"
)

type answer struct {
	Reasoning string `json:"reasoning"`
	Summary   string `json:"summary"   jsonschema:"maxLength=40"`
}

type ordered struct {
	Zebra string `json:"zebra"`
	Apple string `json:"apple"`
}

func TestCompleteMapsTheRequestAndTheAnswer(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("Paris", "end_turn")))

	cfg := config(h)
	cfg.Config.Options = map[string]any{"thinking": "adaptive", "reasoning_effort": "high"}
	require.NoError(t, cfg.Config.APIKey.UnmarshalText([]byte("sk-1")))

	schema, err := llmschema.Reflect[answer]()
	require.NoError(t, err)

	req := llmclient.Request{
		System: "be brief",
		Messages: []llmclient.Message{
			llmclient.UserMessage("look", llmclient.ImagePart{Bytes: []byte("png"), MIME: "image/png"}),
			llmclient.AssistantMessage(""),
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
		Model:        "claude-test",
		FinishReason: "end_turn",
		Usage: llmclient.Usage{
			InputTokens:      60,
			OutputTokens:     5,
			CacheReadTokens:  30,
			CacheWriteTokens: 20,
			ReasoningTokens:  2,
		},
	}, resp)

	reqs := h.Requests()
	require.Len(t, reqs, 1)

	got := reqs[0]
	assert.Equal(t, "/v1/messages", got.path)
	assert.Equal(t, "sk-1", got.header.Get("X-Api-Key"))
	assert.Empty(t, got.header.Get("Authorization"))
	assert.Equal(t, "call-1", got.header.Get("Idempotency-Key"))
	assert.Empty(t, got.header.Get("Traceparent"))
	assert.Equal(t, "claude-test", got.body["model"])
	assert.InDelta(t, 16000, got.body["max_tokens"], 0)
	assert.Equal(t, []any{map[string]any{"type": "text", "text": "be brief"}}, got.body["system"])
	assert.Equal(t, map[string]any{"type": "adaptive"}, got.body["thinking"])

	msgs, ok := got.body["messages"].([]any)
	require.True(t, ok)
	require.Len(t, msgs, 3)
	assert.Equal(t, map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "look"},
		map[string]any{
			"type":   "image",
			"source": map[string]any{"type": "base64", "media_type": "image/png", "data": "cG5n"},
		},
	}}, msgs[0])
	assert.Equal(
		t,
		map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "I see"}}},
		msgs[1],
	)

	output, ok := got.body["output_config"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "high", output["effort"])
	assert.Equal(t, map[string]any{"type": "json_schema", "schema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"reasoning": map[string]any{"type": "string"},
			"summary":   map[string]any{"type": "string", "description": "At most 40 characters long."},
		},
		"required":             []any{"reasoning", "summary"},
		"additionalProperties": false,
	}}, output["format"])
}

func TestCompleteKeepsTheSchemasPropertyOrder(t *testing.T) {
	t.Parallel()

	var raw string

	h := newHost(t, func(w http.ResponseWriter, r received) {
		raw = r.raw
		reply(message(`{}`, "end_turn"))(w, r)
	})

	schema, err := llmschema.Reflect[ordered]()
	require.NoError(t, err)

	req := ask("hi")
	req.Schema = &llmclient.Schema{Name: "answer", Schema: schema}

	_, err = client(t, config(h), h.Client()).Complete(t.Context(), req)
	require.NoError(t, err)

	assert.Less(t, strings.Index(raw, `"zebra"`), strings.Index(raw, `"apple"`))
}

func TestCompleteMapsToolCalls(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-test",`+
		`"content":[{"type":"tool_use","id":"t1","name":"lookup","input":{"q":"x"}}],"stop_reason":"tool_use",`+
		`"stop_sequence":null,"usage":{"input_tokens":3,"output_tokens":1}}`))

	req := ask("find x")
	req.Tools = []llmclient.Tool{{
		Name:        "lookup",
		Description: "Looks things up.",
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{"q": map[string]any{"type": "string"}},
			"required":   []string{"q"},
		},
	}}

	resp, err := client(t, config(h), h.Client()).Complete(t.Context(), req)
	require.NoError(t, err)

	assert.Equal(t, llmclient.StopToolCalls, resp.Stop)
	assert.Equal(t, []llmclient.ToolCall{{Name: "lookup", Arguments: `{"q":"x"}`}}, resp.ToolCalls)

	body := h.Requests()[0].body
	assert.Equal(t, map[string]any{"type": "auto", "disable_parallel_tool_use": true}, body["tool_choice"])
	assert.Equal(t, []any{map[string]any{
		"name":        "lookup",
		"description": "Looks things up.",
		"input_schema": map[string]any{
			"type":       "object",
			"properties": map[string]any{"q": map[string]any{"type": "string"}},
			"required":   []any{"q"},
		},
	}}, body["tools"])
}

func TestCompleteMapsStops(t *testing.T) {
	t.Parallel()

	cases := map[string]llmclient.Stop{
		"end_turn":                      llmclient.StopEnd,
		"stop_sequence":                 llmclient.StopEnd,
		"pause_turn":                    llmclient.StopEnd,
		"max_tokens":                    llmclient.StopLength,
		"model_context_window_exceeded": llmclient.StopLength,
	}

	for reason, want := range cases {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, reply(message("x", reason)))

			resp, err := client(t, config(h), h.Client()).Complete(t.Context(), ask("hi"))
			require.NoError(t, err)

			assert.Equal(t, want, resp.Stop)
		})
	}
}

func TestCompleteReturnsARefusalWithUsage(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("", "refusal")))

	resp, err := client(t, config(h), h.Client()).Complete(t.Context(), ask("hi"))

	require.ErrorIs(t, err, llmclient.ErrContentFiltered)
	assert.Equal(t, llmclient.StopContentFilter, resp.Stop)
	assert.Equal(t, int64(60), resp.Usage.InputTokens)
}

func TestStreamHandsPiecesAndRevisedUsage(t *testing.T) {
	t.Parallel()

	h := newHost(t, sse(
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test",`+
			`"content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1,`+
			`"cache_read_input_tokens":30,"cache_creation_input_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"lo"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},`+
			`"usage":{"output_tokens":7,"cache_creation_input_tokens":20}}`,
		`{"type":"message_stop"}`,
	))

	var got []string

	result, err := client(t, config(h), h.Client()).Stream(t.Context(), ask("hi"), func(s string) error {
		got = append(got, s)

		return nil
	})
	require.NoError(t, err)

	assert.Equal(t, []string{"Hel", "lo"}, got)
	assert.Equal(t, llmclient.StreamResult{
		Usage: llmclient.Usage{
			InputTokens:      60,
			OutputTokens:     7,
			CacheReadTokens:  30,
			CacheWriteTokens: 20,
		},
		UsageReported: true,
		Stop:          llmclient.StopEnd,
		FinishReason:  "end_turn",
		Model:         "claude-test",
	}, result)
	assert.Equal(t, true, h.Requests()[0].body["stream"])
}

func TestStreamRefusalKeepsTheUsage(t *testing.T) {
	t.Parallel()

	h := newHost(t, sse(
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test",`+
			`"content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":120,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"I"}}`,
		`{"type":"message_delta","delta":{"stop_reason":"refusal","stop_sequence":null},"usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`,
	))

	result, err := client(t, config(h), h.Client()).Stream(t.Context(), ask("hi"), func(string) error { return nil })

	require.ErrorIs(t, err, llmclient.ErrContentFiltered)
	assert.Equal(t, llmclient.Usage{InputTokens: 120, OutputTokens: 2}, result.Usage)
}

func TestAStreamWithoutAStopReasonIsIncomplete(t *testing.T) {
	t.Parallel()

	h := newHost(t, sse(
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test",`+
			`"content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":120,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"The refund limit is"}}`,
	))

	var got []string

	result, err := client(t, config(h), h.Client()).Stream(t.Context(), ask("hi"), func(s string) error {
		got = append(got, s)

		return nil
	})

	require.ErrorIs(t, err, llmclient.ErrStreamIncomplete)
	assert.Equal(t, []string{"The refund limit is"}, got)
	assert.Equal(t, llmclient.StreamResult{
		Usage:         llmclient.Usage{InputTokens: 120, OutputTokens: 1},
		UsageReported: true,
		Model:         "claude-test",
	}, result)
}

func TestCapabilitiesAreNone(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("x", "end_turn")))
	c := client(t, config(h), h.Client())

	assert.False(t, c.SupportsLogprobs())
	assert.False(t, c.SupportsTemperature())

	temperature := 0.1
	req := ask("hi")
	req.Temperature = &temperature

	_, err := c.Complete(t.Context(), req)

	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
	assert.Empty(t, h.Requests())
}

func TestEmbeddingsAreRefused(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("x", "end_turn")))

	_, err := llmclient.NewEmbedder(llmclient.Params{Name: "vectors", Spec: config(h), Provider: anthropic.New})

	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
	assert.Contains(t, err.Error(), "embeddings on provider anthropic")
}

func TestMaxOutputTokensIsCheckedOnClientsThatComplete(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("x", "end_turn")))

	cfg := config(h)
	cfg.MaxOutputTokens = 64000

	_, err := llmclient.New(llmclient.Params{Name: "chat", Spec: cfg, Provider: anthropic.New})

	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
	assert.Contains(t, err.Error(), "Settings.MaxOutputTokens 64000 on provider anthropic")

	_, err = llmclient.New(llmclient.Params{Name: "chat", Spec: cfg, Provider: anthropic.New, StreamOnly: true})
	require.NoError(t, err)
}

func TestOptionsAreChecked(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		options map[string]any
		want    string
	}{
		"unknown key":      {options: map[string]any{"organization": "o"}, want: "organization on provider anthropic"},
		"effort":           {options: map[string]any{"reasoning_effort": "none"}, want: `reasoning_effort "none"`},
		"thinking":         {options: map[string]any{"thinking": "enabled"}, want: `thinking "enabled"`},
		"thinking off max": {options: map[string]any{"thinking": "disabled", "reasoning_effort": "max"}, want: `"max"`},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, reply(message("x", "end_turn")))

			cfg := config(h)
			cfg.Config.Options = tc.options

			_, err := llmclient.New(llmclient.Params{Name: "chat", Spec: cfg, Provider: anthropic.New})

			require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestTheAPIKeyIsReadOnEveryCall(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("ok", "end_turn")))

	model, err := anthropic.New(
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
	assert.Equal(t, "k-1", reqs[0].header.Get("X-Api-Key"))
	assert.Equal(t, "k-2", reqs[1].header.Get("X-Api-Key"))
	assert.Empty(t, reqs[0].header.Get("Authorization"))
	assert.Empty(t, reqs[1].header.Get("Authorization"))
}

func TestMaxRetriesZeroTurnsOffTheSDKsRetries(t *testing.T) {
	t.Parallel()

	h := newHost(t, func(w http.ResponseWriter, _ received) {
		w.Header().Set("Retry-After-Ms", "1")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"api_error","message":"boom"}}`)
	})

	cfg := config(h)
	cfg.MaxRetries = new(0)

	_, err := client(t, cfg, h.Client()).Complete(t.Context(), ask("hi"))

	require.Error(t, err)
	assert.Len(t, h.Requests(), 1)
}

func TestModuleRegistersAnthropic(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("ok", "end_turn")))

	var got struct {
		fx.In

		Client *llmclient.Client `name:"llmclient:client:chat"`
	}

	fxtest.New(t,
		fx.NopLogger,
		httpclient.Module,
		llmclient.Module,
		anthropic.Module,
		llmclient.ProvideClient("chat", func() llmclient.Spec { return config(h) }),
		fx.Populate(&got),
	).RequireStart().RequireStop()

	resp, err := got.Client.Complete(t.Context(), ask("hi"))
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Text)
}

func TestTheEnvironmentNeverReachesARequest(t *testing.T) {
	leak := newHost(t, reply(message("leak", "end_turn")))
	h := newHost(t, reply(message("ok", "end_turn")))

	t.Setenv("ANTHROPIC_BASE_URL", leak.URL)
	t.Setenv("ANTHROPIC_API_KEY", "sk-env")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "token-env")
	t.Setenv("ANTHROPIC_CUSTOM_HEADERS", "X-Leak: yes")

	cfg := config(h)
	require.NoError(t, cfg.Config.APIKey.UnmarshalText([]byte("sk-config")))

	_, err := client(t, cfg, h.Client()).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)

	_, err = client(t, config(h), h.Client()).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)

	assert.Empty(t, leak.Requests())

	reqs := h.Requests()
	require.Len(t, reqs, 2)

	for _, r := range reqs {
		assert.Empty(t, r.header.Get("X-Leak"))
		assert.Empty(t, r.header.Get("Authorization"))
	}

	assert.Equal(t, "sk-config", reqs[0].header.Get("X-Api-Key"))
	assert.Empty(t, reqs[1].header.Get("X-Api-Key"))

	var sent *http.Request

	captured := &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		sent = r

		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(message("ok", "end_turn"))),
			Request:    r,
		}, nil
	})}

	production := llmclient.Spec{Config: llmclient.Config{Provider: "anthropic", Model: "claude-test"}}

	_, err = client(t, production, captured).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)
	require.NotNil(t, sent)
	assert.Equal(t, "https://api.anthropic.com/v1/messages", sent.URL.String())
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

func TestCompleteCarriesTheConfiguredTimeout(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		timeout time.Duration
		want    string
	}{
		"default":        {want: "600"},
		"above ten mins": {timeout: 20 * time.Minute, want: "1200"},
		"below ten mins": {timeout: time.Minute, want: "60"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, reply(message("ok", "end_turn")))

			cfg := config(h)
			cfg.Timeout = tc.timeout

			_, err := client(t, cfg, h.Client()).Complete(t.Context(), ask("hi"))
			require.NoError(t, err)

			assert.Equal(t, tc.want, h.Requests()[0].header.Get("X-Stainless-Timeout"))
		})
	}
}

func TestUnsetMaxOutputTokensFitsTheModelsNonStreamingLimit(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("ok", "end_turn")))

	cfg := config(h)
	cfg.Config.Model = "claude-opus-4-0"

	_, err := client(t, cfg, h.Client()).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)

	assert.InDelta(t, 8192, h.Requests()[0].body["max_tokens"], 0)

	cfg.MaxOutputTokens = 16000

	_, err = llmclient.New(llmclient.Params{Name: "chat", Spec: cfg, Provider: anthropic.New})

	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
	assert.Contains(t, err.Error(), "Settings.MaxOutputTokens 16000")
}

func TestMaxOutputTokensIsCheckedAgainstTheTimeout(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("ok", "end_turn")))

	cfg := config(h)
	cfg.MaxOutputTokens = 40000

	_, err := llmclient.New(llmclient.Params{Name: "chat", Spec: cfg, Provider: anthropic.New})
	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)

	cfg.Timeout = 20 * time.Minute

	_, err = client(t, cfg, h.Client()).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)

	assert.InDelta(t, 40000, h.Requests()[0].body["max_tokens"], 0)
}

func TestAnOptionOfTheWrongTypeNamesItAndTheProvider(t *testing.T) {
	t.Parallel()

	cfg := llmclient.Spec{
		Config: llmclient.Config{Provider: "anthropic", Model: "claude-test", Options: map[string]any{"thinking": 5}},
	}

	_, err := llmclient.New(llmclient.Params{Name: "chat", Spec: cfg, Provider: anthropic.New})

	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
	assert.Contains(t, err.Error(), "thinking on provider anthropic")
}

func TestTheProvidersFinishReasonIsKept(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("ok", "end_turn")))

	resp, err := client(t, config(h), h.Client()).Complete(t.Context(), ask("hi"))
	require.NoError(t, err)
	assert.Equal(t, "end_turn", resp.FinishReason)

	s := newHost(t, sse(
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test",`+
			`"content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"max_tokens","stop_sequence":null},"usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`,
	))

	result, err := client(t, config(s), s.Client()).Stream(t.Context(), ask("hi"), func(string) error { return nil })
	require.NoError(t, err)
	assert.Equal(t, "max_tokens", result.FinishReason)
}

func TestToolParametersGivenAsJSONTextAreSentAsWritten(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("ok", "end_turn")))

	req := ask("find x")
	req.Tools = []llmclient.Tool{{
		Name:       "lookup",
		Parameters: []byte(`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}`),
	}}

	_, err := client(t, config(h), h.Client()).Complete(t.Context(), req)
	require.NoError(t, err)

	assert.Equal(t, []any{map[string]any{
		"name": "lookup",
		"input_schema": map[string]any{
			"type":       "object",
			"properties": map[string]any{"q": map[string]any{"type": "string"}},
			"required":   []any{"q"},
		},
	}}, h.Requests()[0].body["tools"])
}

func TestToolParametersKeepTheirOrderAndNumbers(t *testing.T) {
	t.Parallel()

	const parameters = `{"title":"Decide","properties":{"reasoning":{"type":"string"},` +
		`"answer":{"type":"integer","maximum":9007199254740993}},"required":["reasoning","answer"]`

	for name, tt := range map[string]struct{ given, sent string }{
		"as written": {parameters + `,"type":"object"}`, parameters + `,"type":"object"}`},

		// The Messages API refuses a tool whose schema names no type.
		"without a type": {parameters + `}`, `{"type":"object",` + parameters[1:] + `}`},
		"empty":          {`{}`, `{"type":"object"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHost(t, reply(message("ok", "end_turn")))

			req := ask("decide")
			req.Tools = []llmclient.Tool{{Name: "decide", Description: "Decides.", Parameters: tt.given}}

			_, err := client(t, config(h), h.Client()).Complete(t.Context(), req)
			require.NoError(t, err)

			assert.Contains(t, h.Requests()[0].raw, `"input_schema":`+tt.sent)
		})
	}
}

func TestCompleteUsesTheTimeoutCoreResolved(t *testing.T) {
	t.Parallel()

	h := newHost(t, reply(message("ok", "end_turn")))

	model, err := anthropic.New(config(h), llmclient.ProviderParams{
		HTTPClient: h.Client(),
		APIKey:     func() string { return "" },
		Timeout:    3 * time.Minute,
	})
	require.NoError(t, err)

	_, err = model.Complete(t.Context(), ask("hi"))
	require.NoError(t, err)

	assert.Equal(t, "180", h.Requests()[0].header.Get("X-Stainless-Timeout"))
}

func TestAStreamReportsItsModel(t *testing.T) {
	t.Parallel()

	h := newHost(t, sse(
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-test-2026",`+
			`"content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`,
	))

	result, err := client(t, config(h), h.Client()).Stream(t.Context(), ask("hi"), func(string) error { return nil })
	require.NoError(t, err)
	assert.Equal(t, "claude-test-2026", result.Model)
}
