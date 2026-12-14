package openai

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/openai/openai-go/v3/shared"

	"go.saifmahmud.name/pkg/llm/llmclient"
)

// options are the openai provider's own settings, from a client's Config.Options.
type options struct {
	// ReasoningEffort is sent on every chat call. Empty leaves the model's default. Logprobs and temperature need it
	// empty or none.
	ReasoningEffort string `json:"reasoning_effort"`

	// Organization is sent as the OpenAI-Organization header. Empty sends none.
	Organization string `json:"organization"`
}

// decodeOptions decodes raw strictly, and checks reasoning_effort against the efforts openai-go knows: a key options
// doesn't hold, a value of the wrong type or an unknown effort fails with [llmclient.ErrUnsupportedSetting] naming
// it and the provider.
func decodeOptions(raw map[string]any) (options, error) {
	for _, key := range slices.Sorted(maps.Keys(raw)) {
		switch key {
		case "reasoning_effort", "organization":
		default:
			return options{}, fmt.Errorf("%w: %s on provider %s", llmclient.ErrUnsupportedSetting, key, name)
		}
	}

	var o options

	if len(raw) == 0 {
		return o, nil
	}

	text, err := json.Marshal(raw)
	if err != nil {
		return options{}, fmt.Errorf("encoding options: %w", err)
	}

	if err = json.Unmarshal(text, &o); err != nil {
		return options{}, decodeError(err)
	}

	switch shared.ReasoningEffort(o.ReasoningEffort) {
	case "", shared.ReasoningEffortNone, shared.ReasoningEffortMinimal, shared.ReasoningEffortLow,
		shared.ReasoningEffortMedium, shared.ReasoningEffortHigh, shared.ReasoningEffortXhigh, shared.ReasoningEffortMax:
	default:
		return options{}, fmt.Errorf("%w: reasoning_effort %q on provider %s",
			llmclient.ErrUnsupportedSetting, o.ReasoningEffort, name)
	}

	return o, nil
}

// decodeError wraps a failure to decode the options with [llmclient.ErrUnsupportedSetting], naming the provider and,
// when the decoder reports it, the setting.
func decodeError(err error) error {
	if se, ok := errors.AsType[*json.SemanticError](err); ok && se.JSONPointer != "" {
		return fmt.Errorf("%w: %s on provider %s: %w",
			llmclient.ErrUnsupportedSetting, strings.TrimPrefix(string(se.JSONPointer), "/"), name, err)
	}

	return fmt.Errorf("%w: options on provider %s: %w", llmclient.ErrUnsupportedSetting, name, err)
}
