package llmclient

import (
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httpclient"
)

// Config is one client's operator config: one model on one host. The fields every provider shares sit here; a
// provider's own settings go in Options, which it decodes strictly when the client is built. The client's call bound,
// SDK retries, output cap and HTTP client settings are the developer's [Settings].
type Config struct {
	// Provider names the registered provider the client's calls go through, such as openai or anthropic. Unset, it
	// resolves to the only registered provider; with several registered it's required.
	Provider string `mapstructure:"provider"`

	// Model is the model every call sends.
	Model string `mapstructure:"model" validate:"required"`

	// BaseURL is the provider's endpoint. Empty means the provider's production endpoint, never one from the
	// environment.
	BaseURL string `mapstructure:"base_url" validate:"omitempty,url"`

	// APIKey is sent on every call. A file-backed key is re-read as the file rotates, without a restart. Unset sends
	// none.
	APIKey configvalue.String `mapstructure:"api_key"`

	// RequestsPerMinute paces the client's calls in this process, waiting rather than failing. Zero doesn't pace.
	RequestsPerMinute int `mapstructure:"requests_per_minute" validate:"gte=0"`

	// HTTP configures the http/httpclient client the calls go through, under the client's name: its TLS, proxy and
	// external keys.
	HTTP httpclient.Config `mapstructure:"http"`

	// Options holds the provider's own settings, which it decodes strictly: an unknown key fails startup.
	Options map[string]any `mapstructure:"options"`
}
