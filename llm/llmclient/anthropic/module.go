package anthropic

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/llm/llmclient"
)

// Module registers the anthropic provider, [New], through [llmclient.ProvideProvider], so a client whose config names
// anthropic is built through it, as is one whose config names no provider while anthropic is the only one registered.
// The app also lists [llmclient.Module].
var Module = fx.Module("llm/llmclient/anthropic",
	llmclient.ProvideProvider(name, func() llmclient.Provider { return New }),
)
