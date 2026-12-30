// Package openai is llmclient's openai provider: Chat Completions and embeddings over openai-go, against OpenAI or
// any OpenAI-compatible host a client's base_url names. It takes the options reasoning_effort and organization, and
// reads nothing from the environment.
package openai

import (
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"strings"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/shared"

	"go.saifmahmud.name/pkg/llm/llmclient"
	"go.saifmahmud.name/pkg/llm/llmschema"
)

// name is the provider's registered name.
const name = llmschema.OpenAI

// productionURL is the endpoint a client with no base_url calls.
const productionURL = "https://api.openai.com/v1/"

// effortNone is the reasoning effort at which a model still returns token logprobs.
const effortNone = "none"

// idempotencyHeader carries [llmclient.Request.IdempotencyKey].
const idempotencyHeader = "Idempotency-Key"

// New is the openai [llmclient.Provider]: it builds a [llmclient.Model] over spec, failing with
// [llmclient.ErrUnsupportedSetting] for an option it doesn't take. Its services are built without openai-go's
// environment defaults, against the Config's BaseURL or OpenAI's production endpoint, so no OPENAI_* variable reaches
// a request. An embedder refuses reasoning_effort, which only chat calls take. The API key is applied on every call.
func New(spec llmclient.Spec, p llmclient.ProviderParams) (llmclient.Model, error) {
	cfg := spec.Config

	o, err := decodeOptions(cfg.Options)
	if err != nil {
		return nil, err
	}

	if p.Embedding && o.ReasoningEffort != "" {
		return nil, fmt.Errorf(
			"%w: reasoning_effort on an embedder on provider %s",
			llmclient.ErrUnsupportedSetting,
			name,
		)
	}

	base := cfg.BaseURL

	if base == "" {
		base = productionURL
	}

	opts := []option.RequestOption{option.WithHTTPClient(p.HTTPClient), option.WithBaseURL(base)}

	if spec.MaxRetries != nil {
		opts = append(opts, option.WithMaxRetries(*spec.MaxRetries))
	}

	if o.Organization != "" {
		opts = append(opts, option.WithOrganization(o.Organization))
	}

	return &model{
		chat:            sdk.NewChatCompletionService(opts...),
		embeddings:      sdk.NewEmbeddingService(opts...),
		apiKey:          p.APIKey,
		model:           cfg.Model,
		effort:          o.ReasoningEffort,
		maxOutputTokens: int64(spec.MaxOutputTokens),
	}, nil
}

// model is one model on an OpenAI-compatible host.
type model struct {
	chat            sdk.ChatCompletionService
	embeddings      sdk.EmbeddingService
	apiKey          func() string
	model           string
	effort          string
	maxOutputTokens int64
}

// Capabilities reports logprobs and temperature with no reasoning effort set, for a model that doesn't reason, or at
// effort none: a reasoning model at any other effort refuses both.
func (m *model) Capabilities() llmclient.Capabilities {
	sampling := m.effort == "" || m.effort == effortNone

	return llmclient.Capabilities{Logprobs: sampling, Temperature: sampling}
}

// Wire returns schema in OpenAI's structured-output form.
func (m *model) Wire(schema any) (jsontext.Value, error) {
	return llmschema.Wire(name, schema)
}

// Complete sends one Chat Completions call. A content-filter stop, or a refusal under a strict schema, returns
// [llmclient.ErrContentFiltered] with the usage, and a prompt the content filter refused returns it with none.
func (m *model) Complete(ctx context.Context, req llmclient.Request) (llmclient.Response, error) {
	params, err := m.params(req)
	if err != nil {
		return llmclient.Response{}, err
	}

	var answer *http.Response

	resp, err := m.chat.New(ctx, params, m.requestOptions(req, &answer)...)
	if err != nil {
		return llmclient.Response{}, fmt.Errorf("calling chat completions: %w", providerError(err, answer))
	}

	// Usage first: a response with no choice, or a filtered one, was still billed.
	out := llmclient.Response{Usage: usage(resp.Usage), Model: resp.Model}

	if len(resp.Choices) == 0 {
		return out, llmclient.ErrNoChoices
	}

	choice := resp.Choices[0]
	out.Stop = stop(choice.FinishReason)
	out.FinishReason = choice.FinishReason

	// Under a strict schema the model declines in refusal, with finish reason stop.
	if choice.Message.Refusal != "" {
		out.Stop = llmclient.StopContentFilter
	}

	if out.Stop == llmclient.StopContentFilter {
		return out, llmclient.ErrContentFiltered
	}

	out.Text = choice.Message.Content

	for _, call := range choice.Message.ToolCalls {
		out.ToolCalls = append(
			out.ToolCalls,
			llmclient.ToolCall{Name: call.Function.Name, Arguments: call.Function.Arguments},
		)
	}

	for _, tok := range choice.Logprobs.Content {
		out.Logprobs = append(out.Logprobs, llmclient.TokenLogprob{Token: tok.Token, Logprob: tok.Logprob})
	}

	return out, nil
}

// Stream sends one streamed Chat Completions call with usage included. It reads to the end after a content-filter
// stop or a refusal, since the usage arrives in a last chunk with no choices.
func (m *model) Stream(
	ctx context.Context,
	req llmclient.Request,
	onDelta func(string) error,
) (llmclient.StreamResult, error) {
	params, err := m.params(req)
	if err != nil {
		return llmclient.StreamResult{}, err
	}

	params.StreamOptions = sdk.ChatCompletionStreamOptionsParam{IncludeUsage: sdk.Bool(true)}

	var answer *http.Response

	stream := m.chat.NewStreaming(ctx, params, m.requestOptions(req, &answer)...)
	defer stream.Close()

	var (
		result  llmclient.StreamResult
		refused bool
	)

	for stream.Next() {
		chunk := stream.Current()

		if result.Model == "" {
			result.Model = chunk.Model
		}

		if chunk.JSON.Usage.Valid() {
			result.Usage = usage(chunk.Usage)
			result.UsageReported = true
		}

		if len(chunk.Choices) == 0 {
			continue
		}

		choice := chunk.Choices[0]

		if choice.Delta.Refusal != "" {
			refused = true
		}

		if choice.FinishReason != "" && result.Stop == "" {
			result.Stop = stop(choice.FinishReason)
			result.FinishReason = choice.FinishReason
		}

		if choice.Delta.Content == "" {
			continue
		}

		if err = onDelta(choice.Delta.Content); err != nil {
			return result, err
		}
	}

	if err = stream.Err(); err != nil {
		return result, fmt.Errorf("streaming chat completion: %w", providerError(err, answer))
	}

	if refused {
		result.Stop = llmclient.StopContentFilter
	}

	if result.Stop == llmclient.StopContentFilter {
		return result, llmclient.ErrContentFiltered
	}

	return result, nil
}

// Embed sends one embeddings call for every input, placing each vector at its index. An index repeated or outside the
// inputs fails with [llmclient.ErrEmbeddingMismatch]; the [llmclient.Embedder] catches an input left without one.
func (m *model) Embed(ctx context.Context, inputs []string) ([][]float32, llmclient.Usage, error) {
	var answer *http.Response

	resp, err := m.embeddings.New(ctx, sdk.EmbeddingNewParams{
		Model: m.model,
		Input: sdk.EmbeddingNewParamsInputUnion{OfArrayOfStrings: inputs},
	}, option.WithAPIKey(m.apiKey()), option.WithResponseInto(&answer))
	if err != nil {
		return nil, llmclient.Usage{}, fmt.Errorf("calling embeddings: %w", providerError(err, answer))
	}

	used := llmclient.Usage{InputTokens: resp.Usage.PromptTokens}

	out := make([][]float32, len(inputs))

	for _, e := range resp.Data {
		if e.Index < 0 || int(e.Index) >= len(out) || out[e.Index] != nil {
			return nil, used, fmt.Errorf(
				"%w: index %d repeated or outside %d inputs",
				llmclient.ErrEmbeddingMismatch,
				e.Index,
				len(inputs),
			)
		}

		vector := make([]float32, len(e.Embedding))

		for i, f := range e.Embedding {
			vector[i] = float32(f)
		}

		out[e.Index] = vector
	}

	return out, used, nil
}

// requestOptions returns the per-call options: the API key's current value, the idempotency key and answer, which the
// SDK points at the host's last answer, or leaves nil when the last attempt got none.
func (m *model) requestOptions(req llmclient.Request, answer **http.Response) []option.RequestOption {
	opts := []option.RequestOption{option.WithAPIKey(m.apiKey()), option.WithResponseInto(answer)}

	if req.IdempotencyKey != "" {
		opts = append(opts, option.WithHeader(idempotencyHeader, req.IdempotencyKey))
	}

	return opts
}

// params maps req to a Chat Completions call.
func (m *model) params(req llmclient.Request) (sdk.ChatCompletionNewParams, error) {
	params := sdk.ChatCompletionNewParams{
		Model:           m.model,
		Messages:        messages(req),
		ReasoningEffort: shared.ReasoningEffort(m.effort),
	}

	if m.maxOutputTokens > 0 {
		params.MaxCompletionTokens = sdk.Int(m.maxOutputTokens)
	}

	if req.Schema != nil {
		params.ResponseFormat = sdk.ChatCompletionNewParamsResponseFormatUnion{
			OfJSONSchema: &shared.ResponseFormatJSONSchemaParam{
				JSONSchema: shared.ResponseFormatJSONSchemaJSONSchemaParam{
					Name:   req.Schema.Name,
					Schema: req.Schema.Schema,
					Strict: sdk.Bool(true),
				},
			},
		}
	}

	if len(req.Tools) > 0 {
		tools := make([]sdk.ChatCompletionToolUnionParam, 0, len(req.Tools))

		for _, t := range req.Tools {
			parameters, err := functionParameters(t)
			if err != nil {
				return sdk.ChatCompletionNewParams{}, fmt.Errorf("encoding the parameters of tool %s: %w", t.Name, err)
			}

			function := shared.FunctionDefinitionParam{Name: t.Name, Parameters: parameters}

			if t.Description != "" {
				function.Description = sdk.String(t.Description)
			}

			tools = append(tools, sdk.ChatCompletionFunctionTool(function))
		}

		params.Tools = tools
		params.ToolChoice = sdk.ChatCompletionToolChoiceOptionUnionParam{OfAuto: sdk.String("auto")}
	}

	// Sent only when asked for: some reasoning models and compatible hosts refuse the parameter outright.
	if req.ParallelToolCalls {
		params.ParallelToolCalls = sdk.Bool(true)
	}

	if req.Logprobs {
		params.Logprobs = sdk.Bool(true)
	}

	if req.Temperature != nil {
		params.Temperature = sdk.Float(*req.Temperature)
	}

	return params, nil
}

// messages maps req's system prompt and turns, images as data URLs.
func messages(req llmclient.Request) []sdk.ChatCompletionMessageParamUnion {
	out := make([]sdk.ChatCompletionMessageParamUnion, 0, len(req.Messages)+1)

	if req.System != "" {
		out = append(out, sdk.SystemMessage(req.System))
	}

	for i, msg := range req.Messages {
		// An empty earlier turn, such as a refused first answer before a retry, is left out: some compatible hosts refuse
		// it. The client refuses an empty last turn before it gets here.
		if strings.TrimSpace(msg.Text) == "" && len(msg.Images) == 0 && i < len(req.Messages)-1 {
			continue
		}

		switch {
		case msg.Role == llmclient.RoleAssistant:
			out = append(out, sdk.AssistantMessage(msg.Text))
		case len(msg.Images) > 0:
			out = append(out, imageMessage(msg))
		default:
			out = append(out, sdk.UserMessage(msg.Text))
		}
	}

	return out
}

// imageMessage is a user turn of its text, then one inline data-URL part per image.
func imageMessage(msg llmclient.Message) sdk.ChatCompletionMessageParamUnion {
	parts := make([]sdk.ChatCompletionContentPartUnionParam, 0, len(msg.Images)+1)

	if msg.Text != "" {
		parts = append(parts, sdk.TextContentPart(msg.Text))
	}

	for _, img := range msg.Images {
		parts = append(parts, sdk.ImageContentPart(sdk.ChatCompletionContentPartImageImageURLParam{
			URL:    "data:" + img.MIME + ";base64," + base64.StdEncoding.EncodeToString(img.Bytes),
			Detail: img.Detail,
		}))
	}

	return sdk.UserMessage(parts)
}

// functionParameters converts a tool's parameter schema to the SDK's map.
func functionParameters(t llmclient.Tool) (shared.FunctionParameters, error) {
	raw, err := t.ParametersJSON()
	if err != nil {
		return nil, err
	}

	var out shared.FunctionParameters

	if err = json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}

	return out, nil
}

// stop maps a finish reason.
func stop(finish string) llmclient.Stop {
	switch finish {
	case "":
		return ""
	case "length":
		return llmclient.StopLength
	case "tool_calls", "function_call":
		return llmclient.StopToolCalls
	case "content_filter":
		return llmclient.StopContentFilter
	default:
		return llmclient.StopEnd
	}
}

// usage maps a completion's usage, whose prompt tokens already include the cached ones. A detail object left out
// reads as 0.
func usage(u sdk.CompletionUsage) llmclient.Usage {
	return llmclient.Usage{
		InputTokens:      u.PromptTokens,
		OutputTokens:     u.CompletionTokens,
		CacheReadTokens:  u.PromptTokensDetails.CachedTokens,
		CacheWriteTokens: u.PromptTokensDetails.CacheWriteTokens,
		ReasoningTokens:  u.CompletionTokensDetails.ReasoningTokens,
	}
}
