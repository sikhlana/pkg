package llmclient

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
)

// Role is who wrote a [Message].
type Role string

// The roles a [Message] can have. The system prompt is [Request.System].
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is one turn of a request: text, then any inline images.
type Message struct {
	Role   Role
	Text   string
	Images []ImagePart
}

// UserMessage returns a user turn of text followed by images.
func UserMessage(text string, images ...ImagePart) Message {
	return Message{Role: RoleUser, Text: text, Images: images}
}

// AssistantMessage returns an earlier assistant turn.
func AssistantMessage(text string) Message {
	return Message{Role: RoleAssistant, Text: text}
}

// empty reports whether m has no text, whitespace aside, and no images.
func (m Message) empty() bool {
	return strings.TrimSpace(m.Text) == "" && len(m.Images) == 0
}

// ImagePart is one inline image in a [Message], sent as base64 so the model never fetches a URL itself.
type ImagePart struct {
	Bytes []byte

	// MIME is the image's media type, such as image/png.
	MIME string

	// Detail is OpenAI's vision fidelity: auto, low or high. Empty leaves the default; anthropic ignores it.
	Detail string
}

// Schema is the JSON schema a structured answer must match.
type Schema struct {
	// Name names the schema to the provider.
	Name string

	// Schema is the full schema, a *jsonschema.Schema or JSON text, as [llmschema.Wire] takes it. A [Model]'s Complete
	// and Stream receive the wire form [Model.Wire] returned in its place, as a jsontext.Value.
	Schema any
}

// Tool is one tool the model may call.
type Tool struct {
	Name        string
	Description string

	// Parameters is the tool's parameters as a JSON schema, sent as written: JSON text as a []byte, string or
	// jsontext.Value, or a value that encodes to it. See [Tool.ParametersJSON]. A [Model]'s Complete receives it encoded,
	// as a jsontext.Value. anthropic adds a type of object to a schema without one, which its API refuses.
	Parameters any
}

// ToolCall is one call the model asked for.
type ToolCall struct {
	Name string

	// Arguments is the JSON the model wrote.
	Arguments string
}

// ParametersJSON returns the tool's parameters as JSON: a []byte, string or jsontext.Value as written, failing with
// [ErrUnsupportedSetting] when it isn't valid JSON, and anything else encoded with encoding/json/v2. A provider calls
// it to send Parameters, so every provider reads them the same way.
func (t Tool) ParametersJSON() (jsontext.Value, error) {
	var text jsontext.Value

	switch p := t.Parameters.(type) {
	case jsontext.Value:
		text = p
	case []byte:
		text = p
	case string:
		text = jsontext.Value(p)
	default:
		raw, err := json.Marshal(p)
		if err != nil {
			return nil, fmt.Errorf("encoding the parameters of tool %s: %w", t.Name, err)
		}

		return raw, nil
	}

	if !text.IsValid() {
		return nil, fmt.Errorf("%w: parameters of tool %s aren't valid JSON", ErrUnsupportedSetting, t.Name)
	}

	return text, nil
}

// TokenLogprob is one output token's log probability.
type TokenLogprob struct {
	Token   string
	Logprob float64
}

// Stop is how an answer ended, the same for every provider. It's empty when the provider reported none, which fails a
// stream with [ErrStreamIncomplete] unless its result has a FinishReason.
type Stop string

// The ways an answer ends.
const (
	// StopEnd is a finished answer.
	StopEnd Stop = "end"

	// StopLength is an answer cut off at the output cap.
	StopLength Stop = "length"

	// StopToolCalls is an answer that asks for tool calls.
	StopToolCalls Stop = "tool_calls"

	// StopContentFilter is an answer the provider declined to give.
	StopContentFilter Stop = "content_filter"
)

// Request is one model call. The model and provider options come from the client's [Config], and the output cap from
// its [Settings].
type Request struct {
	System   string
	Messages []Message

	// Schema constrains the answer to JSON matching it. Nil leaves the answer free text.
	Schema *Schema

	Tools []Tool

	// ParallelToolCalls lets the model ask for several tool calls in one answer. False means different things per
	// provider: anthropic disables parallel calls, while openai sends nothing and stays at its default, which allows
	// them, since some models and compatible hosts refuse parallel_tool_calls outright.
	ParallelToolCalls bool

	// Logprobs asks for token log probabilities. A client whose [Client.SupportsLogprobs] is false refuses it with
	// [ErrUnsupportedSetting].
	Logprobs bool

	// Temperature is sent when set. A client whose [Client.SupportsTemperature] is false refuses it with
	// [ErrUnsupportedSetting].
	Temperature *float64

	// IdempotencyKey is sent as the Idempotency-Key header when set.
	IdempotencyKey string
}

// Response is one answer. [Usage] is set whenever the provider answered, alongside an error included.
type Response struct {
	Text      string
	ToolCalls []ToolCall
	Usage     Usage
	Stop      Stop
	Logprobs  []TokenLogprob

	// Model is the model the provider reports answering with, empty when it reports none.
	Model string

	// FinishReason is the provider's own finish reason, such as stop or end_turn, which Stop normalises. Empty when the
	// provider reported none; the span then records Stop.
	FinishReason string
}

// StreamResult is how a streamed answer ended. A finished one has a Stop, a FinishReason or both. One with neither
// didn't finish, and [Client.Stream] returns it beside the provider's error, or [ErrStreamIncomplete] when the provider
// gave no error.
type StreamResult struct {
	// Usage is the provider's usage report, which UsageReported says arrived.
	Usage         Usage
	UsageReported bool
	Stop          Stop

	// FinishReason is the provider's own finish reason, as on [Response].
	FinishReason string

	// Model is the model the provider reports answering with, as on [Response].
	Model string
}
