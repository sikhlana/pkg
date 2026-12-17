package openai

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/llm/llmclient"
)

// Module registers the openai provider, [New], through [llmclient.ProvideProvider], so a client whose config names
// openai is built through it, as is one whose config names no provider while openai is the only one registered. The
// app also lists [llmclient.Module].
var Module = fx.Module("llm/llmclient/openai",
	llmclient.ProvideProvider(name, func() llmclient.Provider { return New }),
)
