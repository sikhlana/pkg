package anthropic

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.saifmahmud.name/pkg/llm/llmclient"
)

// The thinking modes the thinking option takes.
const (
	thinkingAdaptive     = "adaptive"
	thinkingDisabled     = "disabled"
	thinkingBetweenTools = "between_tools"
)

// options are the anthropic provider's own settings, from a client's Config.Options.
type options struct {
	// Thinking is the thinking mode: adaptive, disabled or between_tools. Empty leaves the model's default.
	Thinking string `json:"thinking"`

	// ReasoningEffort is the effort level: low, medium, high, xhigh or max. Empty leaves the model's default.
	ReasoningEffort string `json:"reasoning_effort"`
}

// decodeOptions decodes raw strictly and checks its values: a key options doesn't hold, a value no model takes, and
// thinking off above high effort each fail with [llmclient.ErrUnsupportedSetting] naming the setting and the provider.
// A value only some models refuse is left to the first call.
func decodeOptions(raw map[string]any) (options, error) {
	for _, key := range slices.Sorted(maps.Keys(raw)) {
		switch key {
		case "thinking", "reasoning_effort":
		default:
			return options{}, fmt.Errorf("%w: %s on provider %s", llmclient.ErrUnsupportedSetting, key, name)
		}
	}

	var o options

	if len(raw) > 0 {
		text, err := json.Marshal(raw)
		if err != nil {
			return options{}, fmt.Errorf("encoding options: %w", err)
		}

		if err = json.Unmarshal(text, &o); err != nil {
			return options{}, decodeError(err)
		}
	}

	switch o.ReasoningEffort {
	case "", "low", "medium", "high", "xhigh", "max":
	default:
		return options{}, fmt.Errorf("%w: reasoning_effort %q on provider %s",
			llmclient.ErrUnsupportedSetting, o.ReasoningEffort, name)
	}

	switch o.Thinking {
	case "", thinkingAdaptive:
	case thinkingDisabled, thinkingBetweenTools:
		// No model takes thinking off above high effort.
		if o.ReasoningEffort == "xhigh" || o.ReasoningEffort == "max" {
			return options{}, fmt.Errorf("%w: thinking %q with reasoning_effort %q on provider %s",
				llmclient.ErrUnsupportedSetting, o.Thinking, o.ReasoningEffort, name)
		}
	default:
		return options{}, fmt.Errorf(
			"%w: thinking %q on provider %s",
			llmclient.ErrUnsupportedSetting,
			o.Thinking,
			name,
		)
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
