// Package llmclienttest gives testing/httpclienttest's fake answers shaped as OpenAI's and Anthropic's, so a test
// scripts what an llmclient client receives: text, tool calls, streams, refusals, embeddings and provider errors,
// registered under the path patterns this package exports. It runs no server and records nothing itself:
// [httpclienttest.Fake] matches, answers and records the requests.
//
// Every error answer carries x-should-retry: false, so the SDKs' own retries don't use up a one-shot answer; script a
// retry with [httpclienttest.Sequence].
package llmclienttest

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"strings"

	"go.saifmahmud.name/pkg/testing/httpclienttest"
)

// The patterns to register answers under, matching the paths each provider's default base URL produces, on any host.
const (
	// OpenAIChat matches OpenAI's Chat Completions calls.
	OpenAIChat = "POST /v1/chat/completions"

	// OpenAIEmbeddings matches OpenAI's embeddings calls.
	OpenAIEmbeddings = "POST /v1/embeddings"

	// AnthropicMessages matches Anthropic's Messages calls, streamed or not.
	AnthropicMessages = "POST /v1/messages"
)

// The model every answer reports answering with.
const (
	openAIModel    = "gpt-test"
	anthropicModel = "claude-test"
)

// The content types the answers are sent under.
const (
	contentJSON = "application/json"
	contentSSE  = "text/event-stream"
)

// shouldRetry is the header both SDKs read before retrying a response.
const shouldRetry = "x-should-retry"

// The words several shapes share.
const (
	roleAssistant = "assistant"
	typeText      = "text"
	scriptedError = "llmclienttest: scripted error"
)

// Option sets what a success answer reports.
type Option func(*options)

// options holds what an answer's Options set.
type options struct {
	input  int64
	output int64
}

// Usage sets the input and output tokens a success answer reports. An embedding reports input only. Without it, an
// answer reports none.
func Usage(input, output int64) Option {
	return func(o *options) {
		o.input, o.output = input, output
	}
}

// apply returns the options opts set.
func apply(opts []Option) options {
	var o options

	for _, opt := range opts {
		opt(&o)
	}

	return o
}

// ToolCall is one tool call a model answer asks for: the tool's Name and its Arguments as JSON text.
type ToolCall struct {
	Name      string
	Arguments string
}

// OpenAIText answers a Chat Completions call with text, finished.
func OpenAIText(text string, opts ...Option) httpclienttest.Answer {
	return openAICompletion(openAIMessage{Role: roleAssistant, Content: &text}, "stop", apply(opts))
}

// OpenAIToolCalls answers a Chat Completions call asking for calls, in order.
func OpenAIToolCalls(calls []ToolCall, opts ...Option) httpclienttest.Answer {
	msg := openAIMessage{Role: roleAssistant}

	for i, c := range calls {
		msg.ToolCalls = append(msg.ToolCalls, openAIToolCall{
			ID:       fmt.Sprintf("call_%d", i),
			Type:     "function",
			Function: openAIFunction(c),
		})
	}

	return openAICompletion(msg, "tool_calls", apply(opts))
}

// OpenAIRefusal answers a Chat Completions call declining with refusal, as OpenAI does under a strict schema: finish
// reason stop and the refusal set. llmclient returns it as ErrContentFiltered.
func OpenAIRefusal(refusal string, opts ...Option) httpclienttest.Answer {
	return openAICompletion(openAIMessage{Role: roleAssistant, Refusal: &refusal}, "stop", apply(opts))
}

// OpenAIStream answers a streamed Chat Completions call with one chunk per piece, then a chunk finishing it, then the
// usage chunk with no choices, then [DONE].
func OpenAIStream(pieces []string, opts ...Option) httpclienttest.Answer {
	o := apply(opts)

	var b strings.Builder

	for _, p := range pieces {
		writeData(&b, chunk([]openAIChunkChoice{{Delta: openAIDelta{Content: p}}}, nil))
	}

	stop := "stop"

	writeData(&b, chunk([]openAIChunkChoice{{FinishReason: &stop}}, nil))
	writeData(&b, chunk([]openAIChunkChoice{}, openAIUsageOf(o)))
	b.WriteString("data: [DONE]\n\n")

	return httpclienttest.Body(http.StatusOK, contentSSE, []byte(b.String()))
}

// OpenAIEmbedding answers an embeddings call with one embedding per vector, at its index.
func OpenAIEmbedding(vectors [][]float32, opts ...Option) httpclienttest.Answer {
	o := apply(opts)

	data := make([]openAIEmbedding, len(vectors))

	for i, v := range vectors {
		data[i] = openAIEmbedding{Object: "embedding", Index: i, Embedding: v}
	}

	return jsonBody(http.StatusOK, openAIEmbeddings{
		Object: "list",
		Model:  openAIModel,
		Data:   data,
		Usage:  openAIEmbeddingUsage{PromptTokens: o.input, TotalTokens: o.input},
	})
}

// OpenAIError answers with status and OpenAI's error body carrying code, such as rate_limit_exceeded or
// content_filter, under the type OpenAI sends with that status and code. An empty code is sent as null.
func OpenAIError(status int, code string) httpclienttest.Answer {
	var c *string

	if code != "" {
		c = &code
	}

	return jsonBody(status, openAIErrorResponse{Error: openAIErrorBody{
		Message: scriptedError,
		Type:    openAIErrorType(status, code),
		Code:    c,
	}}).WithHeader(shouldRetry, "false")
}

// AnthropicText answers a Messages call with text, finished.
func AnthropicText(text string, opts ...Option) httpclienttest.Answer {
	return anthropicMessage([]anthropicBlock{{Type: typeText, Text: &text}}, "end_turn", apply(opts))
}

// AnthropicToolUse answers a Messages call asking for calls, in order. Each call's Arguments must be a JSON object,
// as Anthropic sends a tool's input; anything else panics, naming the tool.
func AnthropicToolUse(calls []ToolCall, opts ...Option) httpclienttest.Answer {
	blocks := make([]anthropicBlock, len(calls))

	for i, c := range calls {
		if args := jsontext.Value(c.Arguments); !args.IsValid() || args.Kind() != '{' {
			panic(fmt.Sprintf("llmclienttest: AnthropicToolUse: arguments of tool %s aren't a JSON object: %q",
				c.Name, c.Arguments))
		}

		blocks[i] = anthropicBlock{
			Type:  "tool_use",
			ID:    fmt.Sprintf("toolu_%d", i),
			Name:  c.Name,
			Input: jsontext.Value(c.Arguments),
		}
	}

	return anthropicMessage(blocks, "tool_use", apply(opts))
}

// AnthropicRefusal answers a Messages call with stop reason refusal and no content. llmclient returns it as
// ErrContentFiltered.
func AnthropicRefusal(opts ...Option) httpclienttest.Answer {
	return anthropicMessage([]anthropicBlock{}, "refusal", apply(opts))
}

// AnthropicStream answers a streamed Messages call with one text delta per piece, between the events that start and
// stop the message, its input usage in message_start and its output usage in message_delta.
func AnthropicStream(pieces []string, opts ...Option) httpclienttest.Answer {
	o := apply(opts)

	var b strings.Builder

	first, empty := 0, ""
	endTurn := "end_turn"

	writeAnthropicStart(&b, o)
	writeEvent(&b, anthropicEvent{
		Type:         "content_block_start",
		Index:        &first,
		ContentBlock: &anthropicBlock{Type: typeText, Text: &empty},
	})

	for _, p := range pieces {
		writeEvent(&b, anthropicEvent{
			Type:  "content_block_delta",
			Index: &first,
			Delta: &anthropicDelta{Type: "text_delta", Text: p},
		})
	}

	writeEvent(&b, anthropicEvent{Type: "content_block_stop", Index: &first})
	writeEvent(&b, anthropicEvent{
		Type:  "message_delta",
		Delta: &anthropicDelta{StopReason: &endTurn},
		Usage: &anthropicDeltaUsage{OutputTokens: o.output},
	})
	writeEvent(&b, anthropicEvent{Type: "message_stop"})

	return httpclienttest.Body(http.StatusOK, contentSSE, []byte(b.String()))
}

// AnthropicStreamError answers a streamed Messages call with a message_start, then an error event of errorType, such
// as overloaded_error, as Anthropic reports a failure part-way through a stream.
func AnthropicStreamError(errorType string) httpclienttest.Answer {
	var b strings.Builder

	writeAnthropicStart(&b, options{})
	writeEvent(&b, anthropicErrorOf(errorType))

	return httpclienttest.Body(http.StatusOK, contentSSE, []byte(b.String())).WithHeader(shouldRetry, "false")
}

// AnthropicError answers with status and Anthropic's error body of errorType, such as rate_limit_error or
// overloaded_error.
func AnthropicError(status int, errorType string) httpclienttest.Answer {
	return jsonBody(status, anthropicErrorOf(errorType)).WithHeader(shouldRetry, "false")
}

// The OpenAI shapes, their fields in the order OpenAI sends them.
type (
	openAICompletionBody struct {
		ID      string         `json:"id"`
		Object  string         `json:"object"`
		Created int64          `json:"created"`
		Model   string         `json:"model"`
		Choices []openAIChoice `json:"choices"`
		Usage   openAIUsage    `json:"usage"`
	}

	openAIChoice struct {
		Index        int           `json:"index"`
		Message      openAIMessage `json:"message"`
		FinishReason string        `json:"finish_reason"`
		Logprobs     *struct{}     `json:"logprobs"`
	}

	openAIMessage struct {
		Role      string           `json:"role"`
		Content   *string          `json:"content"`
		Refusal   *string          `json:"refusal"`
		ToolCalls []openAIToolCall `json:"tool_calls,omitempty"`
	}

	openAIToolCall struct {
		ID       string         `json:"id"`
		Type     string         `json:"type"`
		Function openAIFunction `json:"function"`
	}

	openAIFunction struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}

	openAIUsage struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
		TotalTokens      int64 `json:"total_tokens"`
	}

	openAIChunk struct {
		ID      string              `json:"id"`
		Object  string              `json:"object"`
		Created int64               `json:"created"`
		Model   string              `json:"model"`
		Choices []openAIChunkChoice `json:"choices"`
		Usage   *openAIUsage        `json:"usage,omitempty"`
	}

	openAIChunkChoice struct {
		Index        int         `json:"index"`
		Delta        openAIDelta `json:"delta"`
		FinishReason *string     `json:"finish_reason"`
	}

	openAIDelta struct {
		Content string `json:"content,omitempty"`
	}

	openAIEmbeddings struct {
		Object string               `json:"object"`
		Model  string               `json:"model"`
		Data   []openAIEmbedding    `json:"data"`
		Usage  openAIEmbeddingUsage `json:"usage"`
	}

	openAIEmbedding struct {
		Object    string    `json:"object"`
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	}

	openAIEmbeddingUsage struct {
		PromptTokens int64 `json:"prompt_tokens"`
		TotalTokens  int64 `json:"total_tokens"`
	}

	openAIErrorResponse struct {
		Error openAIErrorBody `json:"error"`
	}

	openAIErrorBody struct {
		Message string  `json:"message"`
		Type    string  `json:"type"`
		Param   *string `json:"param"`
		Code    *string `json:"code"`
	}
)

// openAIErrorType returns the error type OpenAI sends with status and code: insufficient_quota for its quota and spend
// codes, as its error-code guide says, the SDK error class's name for the statuses the guide doesn't document, and
// service_unavailable_error for 503, which it does.
func openAIErrorType(status int, code string) string {
	switch {
	case quotaCode(code):
		return "insufficient_quota"
	case status == http.StatusUnauthorized:
		return "authentication_error"
	case status == http.StatusForbidden:
		return "permission_error"
	case status == http.StatusNotFound:
		return "not_found_error"
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status == http.StatusServiceUnavailable:
		return "service_unavailable_error"
	case status >= http.StatusInternalServerError:
		return "server_error"
	default:
		return "invalid_request_error"
	}
}

// quotaCode reports whether code is one of OpenAI's codes for exhausted quota or a reached spend limit.
func quotaCode(code string) bool {
	switch code {
	case "insufficient_quota",
		"credit_balance_exhausted",
		"organization_spend_limit_exceeded",
		"project_spend_limit_exceeded",
		"api_key_spend_limit_exceeded",
		"organization_usage_limit_exceeded":
		return true
	default:
		return false
	}
}

// openAICompletion answers with a completion of one choice holding msg.
func openAICompletion(msg openAIMessage, finish string, o options) httpclienttest.Answer {
	return jsonBody(http.StatusOK, openAICompletionBody{
		ID:      "chatcmpl-llmclienttest",
		Object:  "chat.completion",
		Created: 1,
		Model:   openAIModel,
		Choices: []openAIChoice{{Message: msg, FinishReason: finish}},
		Usage:   *openAIUsageOf(o),
	})
}

// chunk returns a stream chunk of choices and, for the last, usage.
func chunk(choices []openAIChunkChoice, usage *openAIUsage) openAIChunk {
	return openAIChunk{
		ID:      "chatcmpl-llmclienttest",
		Object:  "chat.completion.chunk",
		Created: 1,
		Model:   openAIModel,
		Choices: choices,
		Usage:   usage,
	}
}

// openAIUsageOf returns o's usage in OpenAI's shape.
func openAIUsageOf(o options) *openAIUsage {
	return &openAIUsage{PromptTokens: o.input, CompletionTokens: o.output, TotalTokens: o.input + o.output}
}

// The Anthropic shapes, their fields in the order Anthropic sends them.
type (
	anthropicMessageBody struct {
		ID           string           `json:"id"`
		Type         string           `json:"type"`
		Role         string           `json:"role"`
		Model        string           `json:"model"`
		Content      []anthropicBlock `json:"content"`
		StopReason   *string          `json:"stop_reason"`
		StopSequence *string          `json:"stop_sequence"`
		Usage        anthropicUsage   `json:"usage"`
	}

	anthropicBlock struct {
		Type  string         `json:"type"`
		Text  *string        `json:"text,omitempty"`
		ID    string         `json:"id,omitempty"`
		Name  string         `json:"name,omitempty"`
		Input jsontext.Value `json:"input,omitzero"`
	}

	anthropicUsage struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
	}

	// anthropicEvent is one streamed event, or an error body, which has the same outer shape.
	anthropicEvent struct {
		Type         string                `json:"type"`
		Index        *int                  `json:"index,omitempty"`
		Message      *anthropicMessageBody `json:"message,omitempty"`
		ContentBlock *anthropicBlock       `json:"content_block,omitempty"`
		Delta        *anthropicDelta       `json:"delta,omitempty"`
		Usage        *anthropicDeltaUsage  `json:"usage,omitempty"`
		Error        *anthropicErrorBody   `json:"error,omitempty"`
	}

	// anthropicDelta is a text delta, or a message_delta's stop.
	anthropicDelta struct {
		Type       string  `json:"type,omitempty"`
		Text       string  `json:"text,omitempty"`
		StopReason *string `json:"stop_reason,omitempty"`
	}

	anthropicDeltaUsage struct {
		OutputTokens int64 `json:"output_tokens"`
	}

	anthropicErrorBody struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
)

// anthropicMessage answers with a message of blocks, stopped for stopReason.
func anthropicMessage(blocks []anthropicBlock, stopReason string, o options) httpclienttest.Answer {
	return jsonBody(http.StatusOK, anthropicBody(blocks, &stopReason, o))
}

// anthropicBody returns a message of blocks, stopped for stopReason, nil for a stream's opening message.
func anthropicBody(blocks []anthropicBlock, stopReason *string, o options) anthropicMessageBody {
	return anthropicMessageBody{
		ID:         "msg_llmclienttest",
		Type:       "message",
		Role:       "assistant",
		Model:      anthropicModel,
		Content:    blocks,
		StopReason: stopReason,
		Usage:      anthropicUsage{InputTokens: o.input, OutputTokens: o.output},
	}
}

// writeAnthropicStart writes a stream's message_start, with no content and o's input tokens.
func writeAnthropicStart(b *strings.Builder, o options) {
	start := anthropicBody([]anthropicBlock{}, nil, options{input: o.input})

	writeEvent(b, anthropicEvent{Type: "message_start", Message: &start})
}

// anthropicErrorOf returns Anthropic's error body of errorType.
func anthropicErrorOf(errorType string) anthropicEvent {
	return anthropicEvent{Type: "error", Error: &anthropicErrorBody{Type: errorType, Message: scriptedError}}
}

// jsonBody answers with status and v encoded as JSON.
func jsonBody(status int, v any) httpclienttest.Response {
	return httpclienttest.Body(status, contentJSON, encode(v))
}

// writeData writes c as a server-sent event with data only, as OpenAI streams.
func writeData(b *strings.Builder, c openAIChunk) {
	b.WriteString("data: ")
	b.Write(encode(c))
	b.WriteString("\n\n")
}

// writeEvent writes e as a server-sent event named by its type, as Anthropic streams.
func writeEvent(b *strings.Builder, e anthropicEvent) {
	b.WriteString("event: ")
	b.WriteString(e.Type)
	b.WriteString("\ndata: ")
	b.Write(encode(e))
	b.WriteString("\n\n")
}

// encode returns v as JSON, panicking on a value that can't encode; the builders check what they're given first, so
// only a bug in this package's own shapes reaches it.
func encode(v any) []byte {
	raw, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		panic(fmt.Sprintf("llmclienttest: encoding %T: %v", v, err))
	}

	return raw
}
