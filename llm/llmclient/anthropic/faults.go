package anthropic

import (
	"errors"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"

	"go.saifmahmud.name/pkg/llm/llmclient"
)

// providerError returns err as a [llmclient.ProviderError] when it's the SDK's API error, a mid-stream error event
// included, which carries the stream's own status, and as it is otherwise. It carries both the error's type and its
// code, from error.details.error_code, when Anthropic sends one: a code names one cause of the several a type covers,
// such as a spend cap among 429 rate_limit_errors.
func providerError(err error) error {
	apiErr, ok := errors.AsType[*sdk.Error](err)

	if !ok {
		return err
	}

	return &llmclient.ProviderError{
		Provider:   name,
		StatusCode: apiErr.StatusCode,
		Type:       string(apiErr.Type()),
		Code:       string(apiErr.ErrorCode()),
		Err:        apiErr,
	}
}
