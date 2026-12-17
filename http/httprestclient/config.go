package httprestclient

import (
	"go.saifmahmud.name/pkg/http/httpclient"
)

// Config is a REST client's operator config, its httpclient client's among them. The httpclient keys sit beside the
// REST keys. Every check is a validate tag, so every problem, the embedded config's TLS section's included, is reported
// at once. The retry policy and the httpclient client's timeouts are the developer's [Settings].
type Config struct {
	httpclient.Config `mapstructure:",squash"`

	// BaseURL is the absolute http or https URL a request's relative URL is joined under. It can't carry a query or a
	// fragment, which the joined path would land in.
	BaseURL string `mapstructure:"base_url" validate:"required,http_url,excludesall=?#"`
}
