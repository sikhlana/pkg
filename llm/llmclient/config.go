package llmclient

import (
	"cmp"
	"time"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpclient"
)

// DefaultTimeout bounds each non-streaming call when Timeout is zero. It matches the anthropic SDK's own guard on
// non-streaming calls.
const DefaultTimeout = 10 * time.Minute

// Config is one client's operator settings: one model on one host. The fields every provider shares sit here; a
// provider's own settings go in Options, which it decodes strictly when the client is built.
type Config struct {
	// Provider names the registered provider the client's calls go through, such as openai or anthropic.
	Provider string `mapstructure:"provider" validate:"required"`

	// Model is the model every call sends.
	Model string `mapstructure:"model" validate:"required"`

	// BaseURL is the provider's endpoint. Empty means the provider's production endpoint, never one from the
	// environment.
	BaseURL string `mapstructure:"base_url" validate:"omitempty,url"`

	// APIKey is sent on every call. A file-backed key is re-read as the file rotates, without a restart. Unset sends
	// none.
	APIKey configvalue.String `mapstructure:"api_key"`

	// Timeout bounds each non-streaming call, [Client.Complete] and [Embedder.Embed], across the SDK's retries. Zero
	// means [DefaultTimeout]. It never applies to Stream.
	Timeout time.Duration `mapstructure:"timeout" validate:"gte=0"`

	// MaxRetries sets the SDK's retry count for rate limits and server errors. Unset leaves the SDK's default, and 0
	// turns its retries off.
	MaxRetries *int `mapstructure:"max_retries" validate:"omitempty,gte=0"`

	// RequestsPerMinute paces the client's calls in this process, waiting rather than failing. Zero doesn't pace.
	RequestsPerMinute int `mapstructure:"requests_per_minute" validate:"gte=0"`

	// MaxOutputTokens caps each answer. Zero leaves the provider's default.
	MaxOutputTokens int `mapstructure:"max_output_tokens" validate:"gte=0"`

	// HTTP configures the http/httpclient client the calls go through, under the client's name. Its timeout must be
	// zero: Timeout bounds calls, and an HTTP timeout would cut every stream.
	HTTP httpclient.Config `mapstructure:"http"`

	// Options holds the provider's own settings, which it decodes strictly: an unknown key fails startup.
	Options map[string]any `mapstructure:"options"`
}

func (c Config) timeout() time.Duration {
	return cmp.Or(c.Timeout, DefaultTimeout)
}
