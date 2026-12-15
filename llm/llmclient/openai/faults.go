package openai

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/ssestream"

	"go.saifmahmud.name/pkg/llm/llmclient"
)

// providerError returns err as a [llmclient.ProviderError], carrying the error's type and code, when it's the SDK's
// API error or a mid-stream error, which has no status, and as it is otherwise. The client reads the code first, so a
// prompt the content filter refused, code content_filter, reads as a refusal and not a rejected request.
func providerError(err error) error {
	if apiErr, ok := errors.AsType[*sdk.Error](err); ok {
		return &llmclient.ProviderError{
			Provider:   name,
			StatusCode: apiErr.StatusCode,
			Type:       apiErr.Type,
			Code:       apiErr.Code,
			Err:        apiErr,
		}
	}

	if streamErr, ok := errors.AsType[*ssestream.StreamError](err); ok {
		errorType, code := streamError(streamErr)

		return &llmclient.ProviderError{Provider: name, Type: errorType, Code: code, Err: streamErr}
	}

	return err
}

// streamError returns a mid-stream error's type and code, each "" when its event doesn't carry it.
func streamError(e *ssestream.StreamError) (string, string) {
	var event struct {
		Error struct {
			Code jsontext.Value `json:"code"`
			Type string         `json:"type"`
		} `json:"error"`
	}

	// The code is read raw, so one that isn't a string, such as a compatible host's numeric 429, doesn't stop the type
	// decoding; it's kept only when it's a string. An event that isn't JSON leaves both empty, and the error is still
	// classified.
	_ = json.Unmarshal(e.Event.Data, &event)

	var code string

	if event.Error.Code.Kind() == '"' {
		_ = json.Unmarshal(event.Error.Code, &code)
	}

	return event.Error.Type, code
}
