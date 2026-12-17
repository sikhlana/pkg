package anthropic_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/llm/llmclient"
	"go.saifmahmud.name/pkg/llm/llmclient/anthropic"
)

type capital struct {
	City string `json:"city"`
}

// TestLive runs one Complete and one Structured call against a real host, checking that it accepts the request and
// structured-output shapes the provider sends.
func TestLive(t *testing.T) {
	if testing.Short() {
		t.Skip("live test: skipped under -short")
	}

	base, key, model := os.Getenv("LLMCLIENT_ANTHROPIC_LIVE_BASE_URL"), os.Getenv("LLMCLIENT_ANTHROPIC_LIVE_API_KEY"),
		os.Getenv("LLMCLIENT_ANTHROPIC_LIVE_MODEL")

	if base == "" || key == "" || model == "" {
		t.Skip("live test: set LLMCLIENT_ANTHROPIC_LIVE_BASE_URL, LLMCLIENT_ANTHROPIC_LIVE_API_KEY and " +
			"LLMCLIENT_ANTHROPIC_LIVE_MODEL to run it")
	}

	cfg := llmclient.Spec{Config: llmclient.Config{Provider: "anthropic", Model: model, BaseURL: base}}
	require.NoError(t, cfg.Config.APIKey.UnmarshalText([]byte(key)))

	c, err := llmclient.New(llmclient.Params{Name: "live", Spec: cfg, Provider: anthropic.New})
	require.NoError(t, err)

	resp, err := c.Complete(t.Context(), ask("Reply with the single word ok."))
	require.NoError(t, err)

	assert.NotEmpty(t, resp.Text)
	assert.Equal(t, llmclient.StopEnd, resp.Stop)
	assert.Positive(t, resp.Usage.InputTokens)

	got, usage, err := llmclient.Structured[capital](t.Context(), c, ask("What is the capital of France?"))
	require.NoError(t, err)

	assert.Contains(t, got.City, "Paris")
	assert.Positive(t, usage.OutputTokens)
}
