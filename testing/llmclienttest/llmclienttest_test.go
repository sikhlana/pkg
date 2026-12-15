package llmclienttest_test

import (
	"bufio"
	"encoding/json/v2"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/testing/httpclienttest"
	"go.saifmahmud.name/pkg/testing/llmclienttest"
)

// send registers a under pattern on a fresh fake, posts to url through it and returns the response and its body.
func send(t *testing.T, pattern string, a httpclienttest.Answer, url string) (*http.Response, []byte) {
	t.Helper()

	fake := httpclienttest.New(t)
	fake.Handle(pattern, a)

	client := &http.Client{Transport: fake.Transport(nil)}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(`{}`))
	require.NoError(t, err)

	resp, err := client.Do(req)
	require.NoError(t, err)

	t.Cleanup(func() { _ = resp.Body.Close() })

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp, body
}

// decode decodes body as JSON into a map.
func decode(t *testing.T, body []byte) map[string]any {
	t.Helper()

	var out map[string]any

	require.NoError(t, json.Unmarshal(body, &out))

	return out
}

// event is one server-sent event.
type event struct {
	name string
	data string
}

// events splits body into its server-sent events.
func events(t *testing.T, body []byte) []event {
	t.Helper()

	var (
		out []event
		cur event
	)

	sc := bufio.NewScanner(strings.NewReader(string(body)))

	for sc.Scan() {
		line := sc.Text()

		switch {
		case line == "":
			if cur != (event{}) {
				out = append(out, cur)
			}

			cur = event{}
		case strings.HasPrefix(line, "event: "):
			cur.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			cur.data = strings.TrimPrefix(line, "data: ")
		default:
			require.Failf(t, "unexpected line", "%q", line)
		}
	}

	require.NoError(t, sc.Err())
	require.Equal(t, event{}, cur, "the stream doesn't end with a blank line")

	return out
}

func TestPatternsMatchTheProvidersDefaultPaths(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		llmclienttest.OpenAIChat:        "https://api.openai.com/v1/chat/completions",
		llmclienttest.OpenAIEmbeddings:  "https://api.openai.com/v1/embeddings",
		llmclienttest.AnthropicMessages: "https://api.anthropic.com/v1/messages",
	}

	for pattern, url := range cases {
		t.Run(pattern, func(t *testing.T) {
			t.Parallel()

			resp, _ := send(t, pattern, httpclienttest.Status(http.StatusOK), url)
			assert.Equal(t, http.StatusOK, resp.StatusCode)
		})
	}
}

func TestOpenAIText(t *testing.T) {
	t.Parallel()

	resp, body := send(t, llmclienttest.OpenAIChat, llmclienttest.OpenAIText("ok", llmclienttest.Usage(10, 2)),
		"https://api.openai.com/v1/chat/completions")

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))

	got := decode(t, body)
	assert.Equal(t, "chat.completion", got["object"])

	choice := got["choices"].([]any)[0].(map[string]any)
	assert.Equal(t, "stop", choice["finish_reason"])
	assert.Equal(t, map[string]any{"role": "assistant", "content": "ok", "refusal": nil}, choice["message"])
	assert.Equal(t, map[string]any{"prompt_tokens": 10.0, "completion_tokens": 2.0, "total_tokens": 12.0}, got["usage"])
}

func TestOpenAIToolCalls(t *testing.T) {
	t.Parallel()

	_, body := send(t, llmclienttest.OpenAIChat, llmclienttest.OpenAIToolCalls([]llmclienttest.ToolCall{
		{Name: "lookup", Arguments: `{"q":"a"}`},
		{Name: "fetch", Arguments: `{}`},
	}), "https://api.openai.com/v1/chat/completions")

	choice := decode(t, body)["choices"].([]any)[0].(map[string]any)
	assert.Equal(t, "tool_calls", choice["finish_reason"])

	calls := choice["message"].(map[string]any)["tool_calls"].([]any)
	require.Len(t, calls, 2)
	assert.Equal(t, map[string]any{"name": "lookup", "arguments": `{"q":"a"}`}, calls[0].(map[string]any)["function"])
	assert.Equal(t, "call_1", calls[1].(map[string]any)["id"])
}

func TestOpenAIStreamEndsWithUsage(t *testing.T) {
	t.Parallel()

	resp, body := send(t, llmclienttest.OpenAIChat,
		llmclienttest.OpenAIStream([]string{"He", "llo"}, llmclienttest.Usage(11, 7)),
		"https://api.openai.com/v1/chat/completions")

	assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))

	evs := events(t, body)
	require.Len(t, evs, 5)

	var pieces []string

	for _, e := range evs[:2] {
		delta := decode(t, []byte(e.data))["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
		pieces = append(pieces, delta["content"].(string))
	}

	assert.Equal(t, []string{"He", "llo"}, pieces)

	finish := decode(t, []byte(evs[2].data))["choices"].([]any)[0].(map[string]any)
	assert.Equal(t, "stop", finish["finish_reason"])

	last := decode(t, []byte(evs[3].data))
	assert.Empty(t, last["choices"])
	assert.Equal(
		t,
		map[string]any{"prompt_tokens": 11.0, "completion_tokens": 7.0, "total_tokens": 18.0},
		last["usage"],
	)

	assert.Equal(t, "[DONE]", evs[4].data)
}

func TestOpenAIRefusal(t *testing.T) {
	t.Parallel()

	_, body := send(t, llmclienttest.OpenAIChat, llmclienttest.OpenAIRefusal("I can't help with that."),
		"https://api.openai.com/v1/chat/completions")

	choice := decode(t, body)["choices"].([]any)[0].(map[string]any)
	assert.Equal(t, "stop", choice["finish_reason"])
	assert.Equal(t, "I can't help with that.", choice["message"].(map[string]any)["refusal"])
}

func TestOpenAIEmbedding(t *testing.T) {
	t.Parallel()

	_, body := send(t, llmclienttest.OpenAIEmbeddings,
		llmclienttest.OpenAIEmbedding([][]float32{{0.5, 1}, {0, -1}}, llmclienttest.Usage(4, 0)),
		"https://api.openai.com/v1/embeddings")

	got := decode(t, body)
	assert.Equal(t, "list", got["object"])
	assert.Equal(t, []any{
		map[string]any{"object": "embedding", "index": 0.0, "embedding": []any{0.5, 1.0}},
		map[string]any{"object": "embedding", "index": 1.0, "embedding": []any{0.0, -1.0}},
	}, got["data"])
	assert.Equal(t, map[string]any{"prompt_tokens": 4.0, "total_tokens": 4.0}, got["usage"])
}

func TestOpenAIErrorNamesItsCode(t *testing.T) {
	t.Parallel()

	resp, body := send(t, llmclienttest.OpenAIChat,
		llmclienttest.OpenAIError(http.StatusBadRequest, "content_filter"),
		"https://api.openai.com/v1/chat/completions")

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Equal(t, "false", resp.Header.Get("X-Should-Retry"))

	errBody := decode(t, body)["error"].(map[string]any)
	assert.Equal(t, "content_filter", errBody["code"])
	assert.NotEmpty(t, errBody["message"])
	assert.NotEmpty(t, errBody["type"])
}

func TestOpenAIErrorTypeFollowsTheStatus(t *testing.T) {
	t.Parallel()

	cases := map[int]string{
		400: "invalid_request_error",
		401: "authentication_error",
		403: "permission_error",
		404: "not_found_error",
		422: "invalid_request_error",
		429: "rate_limit_error",
		500: "server_error",
		503: "service_unavailable_error",
	}

	for status, want := range cases {
		t.Run(want, func(t *testing.T) {
			t.Parallel()

			_, body := send(t, llmclienttest.OpenAIChat, llmclienttest.OpenAIError(status, "some_code"),
				"https://api.openai.com/v1/chat/completions")

			errBody := decode(t, body)["error"].(map[string]any)
			assert.Equal(t, want, errBody["type"])
			assert.Equal(t, "some_code", errBody["code"])
		})
	}
}

func TestOpenAIErrorTypeIsInsufficientQuotaForQuotaCodes(t *testing.T) {
	t.Parallel()

	for _, code := range []string{
		"insufficient_quota", "credit_balance_exhausted", "organization_spend_limit_exceeded",
		"project_spend_limit_exceeded", "api_key_spend_limit_exceeded", "organization_usage_limit_exceeded",
	} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()

			_, body := send(t, llmclienttest.OpenAIChat, llmclienttest.OpenAIError(http.StatusTooManyRequests, code),
				"https://api.openai.com/v1/chat/completions")

			errBody := decode(t, body)["error"].(map[string]any)
			assert.Equal(t, "insufficient_quota", errBody["type"])
			assert.Equal(t, code, errBody["code"])
		})
	}
}

func TestAnthropicToolUsePanicsOnArgumentsThatArentAJSONObject(t *testing.T) {
	t.Parallel()

	for _, args := range []string{`{"q":`, `["a"]`, ``} {
		t.Run(args, func(t *testing.T) {
			t.Parallel()

			assert.PanicsWithValue(t,
				"llmclienttest: AnthropicToolUse: arguments of tool lookup aren't a JSON object: "+strconv.Quote(args),
				func() { llmclienttest.AnthropicToolUse([]llmclienttest.ToolCall{{Name: "lookup", Arguments: args}}) })
		})
	}
}

func TestAnthropicText(t *testing.T) {
	t.Parallel()

	_, body := send(t, llmclienttest.AnthropicMessages,
		llmclienttest.AnthropicText("ok", llmclienttest.Usage(10, 2)),
		"https://api.anthropic.com/v1/messages")

	got := decode(t, body)
	assert.Equal(t, "message", got["type"])
	assert.Equal(t, "end_turn", got["stop_reason"])
	assert.Equal(t, []any{map[string]any{"type": "text", "text": "ok"}}, got["content"])
	assert.Equal(t, map[string]any{"input_tokens": 10.0, "output_tokens": 2.0}, got["usage"])
}

func TestAnthropicToolUse(t *testing.T) {
	t.Parallel()

	_, body := send(t, llmclienttest.AnthropicMessages,
		llmclienttest.AnthropicToolUse([]llmclienttest.ToolCall{{Name: "lookup", Arguments: `{"q":"a"}`}}),
		"https://api.anthropic.com/v1/messages")

	got := decode(t, body)
	assert.Equal(t, "tool_use", got["stop_reason"])

	block := got["content"].([]any)[0].(map[string]any)
	assert.Equal(t, "tool_use", block["type"])
	assert.Equal(t, "lookup", block["name"])
	assert.Equal(t, map[string]any{"q": "a"}, block["input"])
}

func TestAnthropicToolUseWithoutArgumentsKeepsItsInput(t *testing.T) {
	t.Parallel()

	_, body := send(t, llmclienttest.AnthropicMessages,
		llmclienttest.AnthropicToolUse([]llmclienttest.ToolCall{{Name: "now", Arguments: `{}`}}),
		"https://api.anthropic.com/v1/messages")

	block := decode(t, body)["content"].([]any)[0].(map[string]any)
	assert.Equal(t, map[string]any{}, block["input"])
}

func TestAnthropicTextHasNoInput(t *testing.T) {
	t.Parallel()

	_, body := send(t, llmclienttest.AnthropicMessages, llmclienttest.AnthropicText("ok"),
		"https://api.anthropic.com/v1/messages")

	block := decode(t, body)["content"].([]any)[0].(map[string]any)
	assert.NotContains(t, block, "input")
}

func TestAnthropicStreamEndsWithUsage(t *testing.T) {
	t.Parallel()

	resp, body := send(t, llmclienttest.AnthropicMessages,
		llmclienttest.AnthropicStream([]string{"He", "llo"}, llmclienttest.Usage(10, 7)),
		"https://api.anthropic.com/v1/messages")

	assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))

	evs := events(t, body)

	var names []string

	for _, e := range evs {
		names = append(names, e.name)
		assert.Equal(t, e.name, decode(t, []byte(e.data))["type"], "event %s names its data's type", e.name)
	}

	assert.Equal(t, []string{
		"message_start", "content_block_start", "content_block_delta", "content_block_delta",
		"content_block_stop", "message_delta", "message_stop",
	}, names)

	start := decode(t, []byte(evs[0].data))["message"].(map[string]any)
	assert.Equal(t, map[string]any{"input_tokens": 10.0, "output_tokens": 0.0}, start["usage"])

	delta := decode(t, []byte(evs[5].data))
	assert.Equal(t, "end_turn", delta["delta"].(map[string]any)["stop_reason"])
	assert.Equal(t, map[string]any{"output_tokens": 7.0}, delta["usage"])
}

func TestAnthropicRefusal(t *testing.T) {
	t.Parallel()

	_, body := send(t, llmclienttest.AnthropicMessages, llmclienttest.AnthropicRefusal(),
		"https://api.anthropic.com/v1/messages")

	assert.Equal(t, "refusal", decode(t, body)["stop_reason"])
}

func TestAnthropicErrorNamesItsType(t *testing.T) {
	t.Parallel()

	resp, body := send(t, llmclienttest.AnthropicMessages,
		llmclienttest.AnthropicError(529, "overloaded_error"),
		"https://api.anthropic.com/v1/messages")

	assert.Equal(t, 529, resp.StatusCode)
	assert.Equal(t, "false", resp.Header.Get("X-Should-Retry"))

	got := decode(t, body)
	assert.Equal(t, "error", got["type"])

	errBody := got["error"].(map[string]any)
	assert.Equal(t, "overloaded_error", errBody["type"])
	assert.NotEmpty(t, errBody["message"])
}

func TestAnthropicStreamErrorEndsWithAnErrorEvent(t *testing.T) {
	t.Parallel()

	resp, body := send(t, llmclienttest.AnthropicMessages,
		llmclienttest.AnthropicStreamError("overloaded_error"),
		"https://api.anthropic.com/v1/messages")

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))

	evs := events(t, body)
	require.NotEmpty(t, evs)
	assert.Equal(t, "message_start", evs[0].name)

	last := evs[len(evs)-1]
	assert.Equal(t, "error", last.name)
	assert.Equal(t, "overloaded_error", decode(t, []byte(last.data))["error"].(map[string]any)["type"])
}

func TestEveryErrorAnswerTellsTheSDKsNotToRetry(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		pattern string
		answer  httpclienttest.Answer
		url     string
	}{
		"openai 429": {
			llmclienttest.OpenAIChat,
			llmclienttest.OpenAIError(http.StatusTooManyRequests, "rate_limit_exceeded"),
			"https://api.openai.com/v1/chat/completions",
		},
		"openai 500": {
			llmclienttest.OpenAIEmbeddings,
			llmclienttest.OpenAIError(http.StatusInternalServerError, ""),
			"https://api.openai.com/v1/embeddings",
		},
		"anthropic 429": {
			llmclienttest.AnthropicMessages,
			llmclienttest.AnthropicError(http.StatusTooManyRequests, "rate_limit_error"),
			"https://api.anthropic.com/v1/messages",
		},
		"anthropic mid-stream": {
			llmclienttest.AnthropicMessages,
			llmclienttest.AnthropicStreamError("api_error"),
			"https://api.anthropic.com/v1/messages",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			resp, _ := send(t, tc.pattern, tc.answer, tc.url)
			assert.Equal(t, "false", resp.Header.Get("X-Should-Retry"))
		})
	}
}
