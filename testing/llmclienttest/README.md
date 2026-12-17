# testing/llmclienttest

Answers shaped as OpenAI's and Anthropic's for [testing/httpclienttest](../httpclienttest/README.md)'s fake, so a test scripts what an [llm/llmclient](../../llm/llmclient/README.md) client receives (text, tool calls, streams, refusals, embeddings and provider errors) and asserts what it sent. It runs no server and records nothing itself: the fake matches, answers and records the requests, and fails the test on one nobody scripted.

## Configuration

None. The fake and its answers take no settings of their own.

## Exported Members

| Name | Description |
|------|-------------|
| OpenAIChat | The pattern for OpenAI's Chat Completions calls, POST /v1/chat/completions. |
| OpenAIEmbeddings | The pattern for OpenAI's embeddings calls, POST /v1/embeddings. |
| AnthropicMessages | The pattern for Anthropic's Messages calls, streamed or not, POST /v1/messages. |
| Option | Sets what a success answer reports. |
| Usage | Sets the input and output tokens a success answer reports; an embedding reports input only. Without it, an answer reports none. |
| ToolCall | One tool call an answer asks for: Name and the JSON Arguments. |
| OpenAIText | A Chat Completions answer of text, finish reason stop. |
| OpenAIToolCalls | A Chat Completions answer asking for tool calls, in order, finish reason tool_calls. |
| OpenAIRefusal | A Chat Completions answer declining with a refusal, finish reason stop, as OpenAI declines under a strict schema. llmclient returns ErrContentFiltered. |
| OpenAIStream | A streamed Chat Completions answer: one chunk per piece, a chunk finishing it, the usage chunk with no choices, then [DONE]. |
| OpenAIEmbedding | An embeddings answer of one embedding per vector, at its index. |
| OpenAIError | A status with OpenAI's error body carrying a code, such as rate_limit_exceeded or content_filter, under the type OpenAI sends with it: insufficient_quota for OpenAI's quota and spend codes, such as insufficient_quota or credit_balance_exhausted, and otherwise by status, invalid_request_error for 400 and other 4xx, authentication_error for 401, permission_error for 403, not_found_error for 404, rate_limit_error for 429, service_unavailable_error for 503 and server_error for other 5xx. An empty code is sent as null. |
| AnthropicText | A Messages answer of text, stop reason end_turn. |
| AnthropicToolUse | A Messages answer asking for tool calls, in order, stop reason tool_use. Each call's Arguments must be a JSON object; anything else panics, naming the tool. |
| AnthropicRefusal | A Messages answer with stop reason refusal and no content. llmclient returns ErrContentFiltered. |
| AnthropicStream | A streamed Messages answer: message_start with the input tokens, one text delta per piece, then message_delta with the output tokens and message_stop. |
| AnthropicStreamError | A streamed Messages answer that fails part-way: message_start, then an error event of a type such as overloaded_error, as Anthropic reports a failure inside a stream. |
| AnthropicError | A status with Anthropic's error body of a type, such as rate_limit_error or overloaded_error. |

Every error answer, AnthropicStreamError's included, carries x-should-retry: false, so the SDKs' own retries don't use up a one-shot answer. The answers are httpclienttest answers, so they go anywhere one does: in httpclienttest.Sequence to script a retry, or picked by httpclienttest.Func from the request.

## Usage

The client under test needs two values in its llmclient Spec for the fake to answer it:

- **base_url**, in its Config, empty, or a host with no path for anthropic and with /v1 for openai: the patterns match the paths each provider's default base URL produces, /v1/chat/completions, /v1/embeddings and /v1/messages, on any host.
- **MaxRetries** 0, in its Settings: an unscripted request gets the fake's transport error with no response, which openai-go retries as a connection error, so without it every stray repeats with backoff waits. Script a retry with httpclienttest.Sequence instead.

### Standalone

Hand the client a transport from the fake, and leave base_url empty:

```go
func TestSummarise(t *testing.T) {
	fake := httpclienttest.New(t)
	fake.Handle(llmclienttest.OpenAIChat, llmclienttest.OpenAIText("A short summary.", llmclienttest.Usage(120, 8)))
	fake.Handle(llmclienttest.AnthropicMessages, llmclienttest.AnthropicError(529, "overloaded_error"))

	hc := &http.Client{Transport: fake.Transport(nil)}

	gpt, err := llmclient.New(llmclient.Params{
		Name: "gpt",
		Spec: llmclient.Spec{
			Config:   llmclient.Config{Provider: "openai", Model: "gpt-5"},
			Settings: llmclient.Settings{MaxRetries: new(0)},
		},
		Provider:   openai.New,
		HTTPClient: hc,
	})
	require.NoError(t, err)

	claude, err := llmclient.New(llmclient.Params{
		Name: "claude",
		Spec: llmclient.Spec{
			Config:   llmclient.Config{Provider: "anthropic", Model: "claude-opus-4-5"},
			Settings: llmclient.Settings{MaxRetries: new(0)},
		},
		Provider:   anthropic.New,
		HTTPClient: hc,
	})
	require.NoError(t, err)

	req := llmclient.Request{Messages: []llmclient.Message{llmclient.UserMessage("Summarise this.")}}

	resp, err := gpt.Complete(t.Context(), req)
	require.NoError(t, err)
	assert.Equal(t, "A short summary.", resp.Text)
	assert.Equal(t, int64(120), resp.Usage.InputTokens)

	_, err = claude.Complete(t.Context(), req)
	require.ErrorIs(t, err, llmclient.ErrOverloaded)

	category, _ := faults.CategoryOf(err)
	assert.Equal(t, faults.Capacity, category)

	records := fake.Matched(llmclienttest.OpenAIChat)
	require.Len(t, records, 1)
	assert.Contains(t, string(records[0].Body), "Summarise this.")
}
```

### With fx

`fake.Option()` decorates httpclient.Provider, and llmclient builds each client's HTTP through it, so every client the app provides sends through the fake:

```go
func TestAnswerer(t *testing.T) {
	fake := httpclienttest.New(t)
	fake.Handle(llmclienttest.AnthropicMessages, llmclienttest.AnthropicStream([]string{"Hel", "lo"}))

	var chat struct {
		fx.In

		Client *llmclient.Client `name:"llmclient:client:chat"`
	}

	app := fxtest.New(t,
		httpclient.Module, llmclient.Module, anthropic.Module,
		llmclient.ProvideClient("chat", func() llmclient.Spec {
			return llmclient.Spec{
				Config:   llmclient.Config{Provider: "anthropic", Model: "claude-opus-4-5"},
				Settings: llmclient.Settings{MaxRetries: new(0)},
			}
		}),
		fake.Option(),
		fx.Populate(&chat),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	var got strings.Builder

	_, err := chat.Client.Stream(t.Context(), llmclient.Request{
		Messages: []llmclient.Message{llmclient.UserMessage("Hi")},
	}, func(piece string) error {
		got.WriteString(piece)

		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, "Hello", got.String())
}
```
