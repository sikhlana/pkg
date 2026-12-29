package jwt

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// httpClientTag is the name tag the HTTP client [Params.HTTPClient] takes is supplied under.
const httpClientTag = `name:"httpauth/jwt:http_client"`

// wiring wires the jwt package's Module and its declared issuers.
var wiring = fxwiring.For("httpauth/jwt")

// Module provides [*Verifiers] through [New], from [Config] in the graph and the issuers [DeclareIssuer] declares,
// with an optional *slog.Logger and the HTTP client [AsHTTPClient] or [WithHTTPClient] supplies. While the app is
// built, before anything starts and whether or not anything asks for a verifier, it fails with [ErrUndeclared] for an
// entry in [Config.Issuers] naming no declared issuer, and with [ErrUnconfiguredIssuer] for a declared issuer without
// an entry.
var Module = wiring.Module(
	fx.Provide(New),
	fx.Provide(fx.Private, fx.Annotate(collectDeclarations, fx.ResultTags(declaredTag))),
	wiring.CheckNames(issuerKind, "issuers", configuredIssuers),
	fx.Invoke(checkConfigured),
)

// issuersParams is the input of configuredIssuers.
type issuersParams struct {
	fx.In

	Config Config
}

// configuredIssuers returns the issuer names [Config.Issuers] gives, for [fxwiring.Wiring.CheckNames].
func configuredIssuers(p issuersParams) []string {
	return slices.Collect(maps.Keys(p.Config.Issuers))
}

// configuredParams is the input of checkConfigured.
type configuredParams struct {
	fx.In

	Config Config

	// Declared is the declared issuers' settings, by name.
	Declared map[string]IssuerSettings `name:"httpauth/jwt:issuers::declared"`
}

// checkConfigured returns an [ErrUnconfiguredIssuer] error for each declared issuer p.Config has no entry for, joined,
// in sorted order.
func checkConfigured(p configuredParams) error {
	var errs []error

	for _, name := range slices.Sorted(maps.Keys(p.Declared)) {
		if _, ok := p.Config.Issuers[name]; !ok {
			errs = append(errs, unconfigured(name))
		}
	}

	return errors.Join(errs...)
}

// unconfigured returns the [ErrUnconfiguredIssuer] error of the declared issuer name.
func unconfigured(name string) error {
	return fmt.Errorf("%w: %q has no entry under issuers", ErrUnconfiguredIssuer, name)
}

// AsHTTPClient annotates v, an *http.Client or a constructor returning one, as the client the verifiers fetch each JWKS
// through, such as httpclient's instrumented client or one trusting a private CA. Wrap it in fx.Supply or fx.Provide.
// Without one, a client with a 10-second timeout fetches, and one without a timeout is given the same.
func AsHTTPClient(v any) any {
	return fx.Annotate(v, fx.ResultTags(httpClientTag))
}

// WithHTTPClient supplies the client the verifiers fetch each JWKS through.
func WithHTTPClient(c *http.Client) fx.Option {
	return fx.Supply(AsHTTPClient(c))
}
