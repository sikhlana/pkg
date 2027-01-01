package httpclient

import (
	"fmt"
	"net/http"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// NameTag returns the fx name tag ProvideClient provides the client name under, for injecting it with fx.ParamTags or
// a name struct tag.
func NameTag(name string) string {
	return wiring.NameTag("client", name)
}

// ProvideClient provides the client name under NameTag(name), built through the [Provider] with WithName(name) from
// the [Spec] constructor returns, its transport wrapped in MiddlewareGroup(name) as [Chain] orders them. constructor
// can take any parameters fx can supply, and returns a Spec, optionally followed by an error; one returning anything
// else, a bare [Config] included, fails startup in every command with [ErrInvalidBuild]. Nothing is built, and no file
// is read, until something injects the client. Every failure to build names the client. A name provided twice fails
// startup, and an invalid one with [ErrInvalidName]. anns are applied after its own; one that tags or converts the
// result fails startup.
func ProvideClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return fx.Options(
		wiring.Instance(name, constructor, newClient,
			fxwiring.SpecAnnotations(anns...),
			fxwiring.ParamTags(MiddlewareGroup(name)),
			fxwiring.ResultTags(NameTag(name)),
		),
		fx.Supply(fx.Annotate(name, fx.ResultTags(clientNames))),
	)
}

// clientParams is newClient's input from the graph.
type clientParams struct {
	fx.In

	Provider Provider
}

// newClient builds the client name from spec through the Provider, its transport wrapped in mws. It wraps a copy, since
// a decorated Provider may return one client for every name.
func newClient(name string, spec Spec, mws []Middleware, p clientParams) (*http.Client, error) {
	built, err := p.Provider(spec, WithName(name))
	if err != nil {
		return nil, fmt.Errorf("building client %q: %w", name, err)
	}

	c := *built

	c.Transport = Chain(c.Transport, mws...)

	return &c, nil
}
