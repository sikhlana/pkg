package httpclienttest

import (
	"fmt"
	"net/http"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpclient"
	"go.saifmahmud.name/pkg/http/httpnegotiation"
)

// Option returns an fx option decorating [httpclient.Provider] so every client it builds sends through the fake: the
// real Provider builds the client from its [httpclient.Spec], so an invalid Config or invalid Settings fail as in
// production, then the fake wraps its transport, and [httpclient.ProvideClient] chains the client's middleware around
// the fake. Allowed strays go out through the real transport. The fake answers through the app's codec group,
// decorations included, replacing any [WithCodecs] gave it.
//
// fx allows one decoration of a type per scope: an app decorating [httpclient.Provider] itself puts either decoration
// in an [fx.Module]. A decoration applies to the clients provided in its scope and beneath, so list Option at or above the
// modules providing them.
func (f *Fake) Option() fx.Option {
	return fx.Decorate(f.decorate)
}

// decorateParams is the input of the fake's decoration of [httpclient.Provider].
type decorateParams struct {
	fx.In

	Provider httpclient.Provider
	Codecs   []httpnegotiation.Codec `group:"httpnegotiation:codec"`
}

// decorate takes the app's codecs and returns a Provider wrapping every client's transport in the fake.
func (f *Fake) decorate(p decorateParams) (httpclient.Provider, error) {
	n, err := httpnegotiation.NewNegotiator(p.Codecs...)
	if err != nil {
		return nil, fmt.Errorf("building negotiator: %w", err)
	}

	f.setCodecs(n)

	return func(spec httpclient.Spec, opts ...httpclient.Option) (*http.Client, error) {
		c, buildErr := p.Provider(spec, opts...)
		if buildErr != nil {
			return nil, buildErr
		}

		c.Transport = f.Transport(c.Transport)

		return c, nil
	}, nil
}
