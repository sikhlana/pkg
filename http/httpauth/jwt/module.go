package jwt

import (
	"net/http"

	"go.uber.org/fx"
)

// httpClientTag is the name tag the HTTP client [Params.HTTPClient] takes is supplied under.
const httpClientTag = `name:"httpauth/jwt:http_client"`

// Module provides [*Verifiers] through [New], from [Config] in the graph, with an optional *slog.Logger and the HTTP
// client [AsHTTPClient] or [WithHTTPClient] supplies.
var Module = fx.Module("httpauth/jwt", fx.Provide(New))

// AsHTTPClient annotates v, an *http.Client or a constructor returning one, as the client the verifiers fetch each JWKS
// through, such as httpclient's instrumented client or one trusting a private CA. Wrap it in fx.Supply or fx.Provide.
// Without one, a client with a 10-second timeout fetches.
func AsHTTPClient(v any) any {
	return fx.Annotate(v, fx.ResultTags(httpClientTag))
}

// WithHTTPClient supplies the client the verifiers fetch each JWKS through.
func WithHTTPClient(c *http.Client) fx.Option {
	return fx.Supply(AsHTTPClient(c))
}
