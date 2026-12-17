// Package anthropic is llmclient's anthropic provider: the Messages API over anthropic-sdk-go, against Anthropic or any
// Messages-API host a client's base_url names. It takes the options thinking and reasoning_effort, has no embeddings,
// and reads nothing from the environment.
package anthropic

import (
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
	"github.com/anthropics/anthropic-sdk-go/v2/shared/constant"

	"go.saifmahmud.name/pkg/llm/llmclient"
	"go.saifmahmud.name/pkg/llm/llmschema"
)

// name is the provider's registered name.
const name = llmschema.Anthropic

// productionURL is the endpoint a client with no base_url calls.
const productionURL = "https://api.anthropic.com/"

// defaultMaxTokens is the output cap when the config sets none: the Messages API requires one, and this keeps a
// non-streaming call under the SDK's ten-minute guard.
const defaultMaxTokens = 16000

// apiKeyHeader carries the API key.
const apiKeyHeader = "X-Api-Key" //nolint:gosec // a header name, not a credential

// idempotencyHeader carries [llmclient.Request.IdempotencyKey].
const idempotencyHeader = "Idempotency-Key"

// New is the anthropic [llmclient.Provider]: it builds a [llmclient.Model] over spec, failing with
// [llmclient.ErrUnsupportedSetting] for an option it doesn't take or a value no model takes.
//
// An unset Settings.MaxOutputTokens is 16000, lowered on a client that completes to the model's non-streaming limit
// where the SDK knows one. On a client that completes, a MaxOutputTokens set above that limit, or one the SDK expects
// to take longer than the client's timeout, fails here rather than on every call; a stream-only client skips the
// check, and an unset one is never refused.
//
// The SDK client is built without its environment defaults or its own OpenTelemetry spans, against the Config's
// BaseURL or Anthropic's production endpoint, so no ANTHROPIC_* variable reaches a request. The API key is sent as the
// x-api-key header on every call.
func New(spec llmclient.Spec, p llmclient.ProviderParams) (llmclient.Model, error) {
	cfg := spec.Config

	o, err := decodeOptions(cfg.Options)
	if err != nil {
		return nil, err
	}

	timeout := p.Timeout
	maxTokens := int64(spec.MaxOutputTokens)
	limit, limited := constant.ModelNonStreamingTokens[cfg.Model]

	if maxTokens == 0 {
		maxTokens = defaultMaxTokens

		if limited && !p.StreamOnly {
			maxTokens = min(maxTokens, int64(limit))
		}
	}

	// Only a cap the developer set is refused: the default already fits the model's limit, and a short timeout bounds a
	// call that runs long.
	if spec.MaxOutputTokens != 0 && !p.StreamOnly {
		if err = checkNonStreaming(maxTokens, limit, limited, timeout); err != nil {
			return nil, fmt.Errorf("%w: Settings.MaxOutputTokens %d on provider %s on a client that completes: %w",
				llmclient.ErrUnsupportedSetting, maxTokens, name, err)
		}
	}

	base := cfg.BaseURL

	if base == "" {
		base = productionURL
	}

	opts := []option.RequestOption{
		option.WithoutEnvironmentDefaults(),
		option.WithoutOpenTelemetry(),
		option.WithHTTPClient(p.HTTPClient),
		option.WithBaseURL(base),
	}

	if spec.MaxRetries != nil {
		opts = append(opts, option.WithMaxRetries(*spec.MaxRetries))
	}

	return &model{
		client:    sdk.NewClient(opts...),
		apiKey:    p.APIKey,
		model:     cfg.Model,
		thinking:  o.Thinking,
		effort:    o.ReasoningEffort,
		maxTokens: maxTokens,
		timeout:   timeout,
	}, nil
}

// checkNonStreaming applies the SDK's guard on non-streaming calls with the client's timeout in place of its fixed ten
// minutes: maxTokens must be within the model's non-streaming limit, when it has one, and the SDK's estimate of an hour
// per 128000 tokens must fit in timeout. Complete sets timeout as the request timeout, which skips the SDK's own guard.
func checkNonStreaming(maxTokens int64, limit int, limited bool, timeout time.Duration) error {
	if limited && maxTokens > int64(limit) {
		return fmt.Errorf("streaming required above the model's non-streaming limit of %d", limit)
	}

	if expected := time.Duration(float64(time.Hour) * float64(maxTokens) / 128000); expected > timeout {
		return fmt.Errorf("streaming required: expected to take %s, beyond the timeout of %s", expected, timeout)
	}

	return nil
}

// model is one model on a Messages-API host.
type model struct {
	client    sdk.Client
	apiKey    func() string
	model     string
	thinking  string
	effort    string
	maxTokens int64

	// timeout is the client's bound on a Complete, set as the SDK's request timeout too, which would otherwise cut each
	// attempt at its own ten minutes.
	timeout time.Duration
}

// Capabilities reports neither logprobs nor temperature.
func (m *model) Capabilities() llmclient.Capabilities {
	return llmclient.Capabilities{}
}

// Wire returns schema in Anthropic's structured-output form.
func (m *model) Wire(schema any) (jsontext.Value, error) {
	return llmschema.Wire(name, schema)
}

// Complete sends one Messages call, with the client's timeout as the SDK's request timeout. Setting it skips the SDK's
// own non-streaming guard on max_tokens, which New has already applied.
func (m *model) Complete(ctx context.Context, req llmclient.Request) (llmclient.Response, error) {
	params, err := m.params(req)
	if err != nil {
		return llmclient.Response{}, err
	}

	opts := append(m.requestOptions(req), option.WithRequestTimeout(m.timeout))

	msg, err := m.client.Messages.New(ctx, params, opts...)
	if err != nil {
		return llmclient.Response{}, fmt.Errorf("calling messages: %w", providerError(err))
	}

	out := llmclient.Response{
		Usage:        usage(msg.Usage),
		Stop:         stop(msg.StopReason),
		FinishReason: string(msg.StopReason),
		Model:        msg.Model,
	}

	var text strings.Builder

	for _, block := range msg.Content {
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "tool_use":
			out.ToolCalls = append(out.ToolCalls, llmclient.ToolCall{Name: block.Name, Arguments: string(block.Input)})
		}
	}

	out.Text = text.String()

	if out.Stop == llmclient.StopContentFilter {
		return out, llmclient.ErrContentFiltered
	}

	return out, nil
}

// Stream sends one streamed Messages call. Input and cache usage come from message_start and the cumulative counts
// from each message_delta, so a refusal part-way still reports what was billed.
func (m *model) Stream(
	ctx context.Context,
	req llmclient.Request,
	onDelta func(string) error,
) (llmclient.StreamResult, error) {
	params, err := m.params(req)
	if err != nil {
		return llmclient.StreamResult{}, err
	}

	stream := m.client.Messages.NewStreaming(ctx, params, m.requestOptions(req)...)
	defer stream.Close()

	var (
		result llmclient.StreamResult
		used   sdk.Usage
	)

	for stream.Next() {
		event := stream.Current()

		switch event.Type {
		case "message_start":
			result.Model = event.Message.Model
			used = event.Message.Usage
			result.Usage = usage(used)
			result.UsageReported = true
		case "message_delta":
			revise(&used, event.Usage)

			result.Usage = usage(used)
			result.UsageReported = true

			if event.Delta.StopReason != "" {
				result.Stop = stop(event.Delta.StopReason)
				result.FinishReason = string(event.Delta.StopReason)
			}
		case "content_block_delta":
			if event.Delta.Type != "text_delta" || event.Delta.Text == "" {
				continue
			}

			if err = onDelta(event.Delta.Text); err != nil {
				return result, err
			}
		}
	}

	if err = stream.Err(); err != nil {
		return result, fmt.Errorf("streaming messages: %w", providerError(err))
	}

	if result.Stop == llmclient.StopContentFilter {
		return result, llmclient.ErrContentFiltered
	}

	return result, nil
}

// requestOptions returns the per-call options: the API key's current value as the x-api-key header, when there is
// one, and the idempotency key. The Messages API authenticates with x-api-key; the SDK's WithAPIKey sends an
// Authorization bearer header instead.
func (m *model) requestOptions(req llmclient.Request) []option.RequestOption {
	var opts []option.RequestOption

	if key := m.apiKey(); key != "" {
		opts = append(opts, option.WithHeader(apiKeyHeader, key))
	}

	if req.IdempotencyKey != "" {
		opts = append(opts, option.WithHeader(idempotencyHeader, req.IdempotencyKey))
	}

	return opts
}

// params maps req to a Messages call.
func (m *model) params(req llmclient.Request) (sdk.MessageNewParams, error) {
	params := sdk.MessageNewParams{
		Model:     m.model,
		MaxTokens: m.maxTokens,
		Messages:  messages(req.Messages),
	}

	if req.System != "" {
		params.System = []sdk.TextBlockParam{{Text: req.System}}
	}

	if m.effort != "" {
		params.OutputConfig.Effort = sdk.OutputConfigEffort(m.effort)
	}

	if req.Schema != nil {
		wire, err := json.Marshal(req.Schema.Schema)
		if err != nil {
			return sdk.MessageNewParams{}, fmt.Errorf("encoding schema %s: %w", req.Schema.Name, err)
		}

		// Raw, so the schema keeps its property order, which a map would lose.
		format := jsontext.Value(`{"type":"json_schema","schema":` + string(wire) + `}`)
		params.OutputConfig.Format = param.Override[sdk.JSONOutputFormatParam](format)
	}

	switch m.thinking {
	case thinkingAdaptive:
		params.Thinking = sdk.ThinkingConfigParamUnion{OfAdaptive: &sdk.ThinkingConfigAdaptiveParam{}}
	case thinkingDisabled:
		params.Thinking = sdk.ThinkingConfigParamUnion{OfDisabled: &sdk.ThinkingConfigDisabledParam{}}
	case thinkingBetweenTools:
		params.Thinking = sdk.ThinkingConfigParamUnion{OfBetweenTools: &sdk.ThinkingConfigBetweenToolsParam{}}
	}

	if len(req.Tools) > 0 {
		tools := make([]sdk.ToolUnionParam, 0, len(req.Tools))

		for _, t := range req.Tools {
			schema, err := inputSchema(t)
			if err != nil {
				return sdk.MessageNewParams{}, fmt.Errorf("encoding the parameters of tool %s: %w", t.Name, err)
			}

			tool := sdk.ToolParam{Name: t.Name, InputSchema: schema}

			if t.Description != "" {
				tool.Description = sdk.String(t.Description)
			}

			tools = append(tools, sdk.ToolUnionParam{OfTool: &tool})
		}

		params.Tools = tools
		params.ToolChoice = sdk.ToolChoiceUnionParam{OfAuto: &sdk.ToolChoiceAutoParam{
			DisableParallelToolUse: sdk.Bool(!req.ParallelToolCalls),
		}}
	}

	return params, nil
}

// messages maps each turn to text, then images as base64 blocks. The Messages API refuses a turn with no content, so
// an empty turn before the last is left out; the client refuses an empty last turn before it gets here.
func messages(msgs []llmclient.Message) []sdk.MessageParam {
	out := make([]sdk.MessageParam, 0, len(msgs))

	for i, msg := range msgs {
		hasText := strings.TrimSpace(msg.Text) != ""

		if !hasText && len(msg.Images) == 0 && i < len(msgs)-1 {
			continue
		}

		blocks := make([]sdk.ContentBlockParamUnion, 0, len(msg.Images)+1)

		if hasText {
			blocks = append(blocks, sdk.NewTextBlock(msg.Text))
		}

		for _, img := range msg.Images {
			blocks = append(blocks, sdk.NewImageBlockBase64(img.MIME, base64.StdEncoding.EncodeToString(img.Bytes)))
		}

		if msg.Role == llmclient.RoleAssistant {
			out = append(out, sdk.NewAssistantMessage(blocks...))
		} else {
			out = append(out, sdk.NewUserMessage(blocks...))
		}
	}

	return out
}

// inputSchema splits a tool's parameter schema into the SDK's fields, sent as written.
func inputSchema(t llmclient.Tool) (sdk.ToolInputSchemaParam, error) {
	raw, err := t.ParametersJSON()
	if err != nil {
		return sdk.ToolInputSchemaParam{}, err
	}

	var fields map[string]any

	if err = json.Unmarshal(raw, &fields); err != nil {
		return sdk.ToolInputSchemaParam{}, err
	}

	out := sdk.ToolInputSchemaParam{Properties: fields["properties"], ExtraFields: map[string]any{}}

	if required, ok := fields["required"].([]any); ok {
		for _, field := range required {
			if s, isString := field.(string); isString {
				out.Required = append(out.Required, s)
			}
		}
	}

	for key, value := range fields {
		switch key {
		case "type", "properties", "required":
		default:
			out.ExtraFields[key] = value
		}
	}

	return out, nil
}

// revise folds a message_delta's usage into message_start's. Its counts are cumulative: output always replaces, and
// input, cache and thinking counts replace when present.
func revise(used *sdk.Usage, delta sdk.MessageDeltaUsage) {
	used.OutputTokens = delta.OutputTokens

	if delta.JSON.InputTokens.Valid() {
		used.InputTokens = delta.InputTokens
	}

	if delta.JSON.CacheReadInputTokens.Valid() {
		used.CacheReadInputTokens = delta.CacheReadInputTokens
	}

	if delta.JSON.CacheCreationInputTokens.Valid() {
		used.CacheCreationInputTokens = delta.CacheCreationInputTokens
	}

	if delta.JSON.OutputTokensDetails.Valid() {
		used.OutputTokensDetails = delta.OutputTokensDetails
	}
}

// stop maps a stop reason.
func stop(reason sdk.StopReason) llmclient.Stop {
	switch reason {
	case "":
		return ""
	case sdk.StopReasonEndTurn, sdk.StopReasonStopSequence, sdk.StopReasonPauseTurn:
		return llmclient.StopEnd
	case sdk.StopReasonMaxTokens, sdk.StopReasonModelContextWindowExceeded:
		return llmclient.StopLength
	case sdk.StopReasonToolUse:
		return llmclient.StopToolCalls
	case sdk.StopReasonRefusal:
		return llmclient.StopContentFilter
	default:
		return llmclient.StopEnd
	}
}

// usage maps a message's usage. Anthropic counts cache reads and writes outside input_tokens, so they're added back
// into Input, keeping them parts of it.
func usage(u sdk.Usage) llmclient.Usage {
	return llmclient.Usage{
		InputTokens:      u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  u.CacheReadInputTokens,
		CacheWriteTokens: u.CacheCreationInputTokens,
		ReasoningTokens:  u.OutputTokensDetails.ThinkingTokens,
	}
}
