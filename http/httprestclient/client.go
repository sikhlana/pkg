package httprestclient

import (
	"fmt"
	"net/http"

	"go.uber.org/fx"
	"resty.dev/v3"

	"go.saifmahmud.name/pkg/fx/fxwiring"
	"go.saifmahmud.name/pkg/http/httpclient"
)

// NameTag returns the fx name tag ProvideClient provides the REST client name under, for injecting it with
// fx.ParamTags or a name struct tag.
func NameTag(name string) string {
	return wiring.NameTag("client", name)
}

// ProvideClient provides the REST client name under NameTag(name), built through the [Provider] from the [Spec]
// constructor returns and the httpclient client name, which ProvideClient declares through httpclient.ProvideClient
// from the Spec's embedded httpclient Config and Settings. The whole Spec is checked before either client is built, so
// every problem with it is reported at once whichever client is injected. That client takes middleware through
// httpclient.ProvideMiddleware(name, ...) and can be injected under httpclient.NameTag(name) too.
//
// constructor can take any parameters fx can supply, and returns a Spec, optionally followed by an error; one
// returning anything else, a bare [Config] included, fails startup in every command with [ErrInvalidBuild]. Nothing is
// built until something injects either client, and every failure to build names the client. A name provided twice
// fails startup, and an invalid one with [ErrInvalidName]. anns are applied to constructor after its own; one that
// tags or converts the result fails startup. List httpclient.Module and Module beside it.
func ProvideClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	// Checked here as well as by Instance, so an invalid name fails once, before httpclient checks it too.
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	built := wiring.NameTag("spec::built", name)

	return fx.Options(
		wiring.Instance(name, constructor, checkSpec,
			fxwiring.SpecAnnotations(anns...),
			fxwiring.ResultTags(built),
		),
		httpclient.ProvideClient(name, clientSpec, fx.ParamTags(built)),
		wiring.Module(fx.Provide(fx.Annotate(
			func(spec Spec, hc *http.Client, p Provider) (*resty.Client, error) {
				c, err := p(spec, hc)
				if err != nil {
					return nil, fmt.Errorf("building rest client %q: %w", name, err)
				}

				return c, nil
			},
			fx.ParamTags(built, httpclient.NameTag(name), ""),
			fx.ResultTags(NameTag(name)),
		))),
	)
}

// checkSpec returns spec once it's checked whole, since the httpclient client is built from it first and checks only
// its own part.
func checkSpec(name string, spec Spec) (Spec, error) {
	if err := spec.validate(); err != nil {
		return Spec{}, fmt.Errorf("validating rest client %q spec: %w", name, err)
	}

	return spec, nil
}
