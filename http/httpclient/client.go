package httpclient

import (
	"fmt"
	"net/http"

	"go.uber.org/fx"
)

// NameTag returns the fx name tag ProvideClient provides the client name under, for injecting it with fx.ParamTags or
// a name struct tag.
func NameTag(name string) string {
	return fmt.Sprintf(`name:"httpclient:client:%s"`, name)
}

// builtConfig names a ProvideClient constructor's result inside the private module that builds the client from it.
const builtConfig = `name:"httpclient:config::built"`

// ProvideClient provides the client name under NameTag(name), built through the Provider with WithName(name) from the
// Config constructor returns, its transport wrapped in MiddlewareGroup(name) as Chain orders them. constructor can take
// any parameters fx can supply, and returns a Config, optionally followed by an error. Nothing is built, and no file is
// read, until something injects the client. Every failure to build names the client. A name provided twice fails
// startup, and an invalid one with ErrInvalidName. anns are applied after its own; one that tags or converts the
// result fails startup.
func ProvideClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	return fx.Module(
		"httpclient",
		fx.Provide(
			fx.Private,
			fx.Annotate(constructor, append([]fx.Annotation{fx.ResultTags(builtConfig)}, anns...)...),
		),
		fx.Provide(fx.Annotate(
			func(cfg Config, p Provider, mws []Middleware) (*http.Client, error) {
				c, err := p(cfg, WithName(name))
				if err != nil {
					return nil, fmt.Errorf("building client %q: %w", name, err)
				}

				c.Transport = Chain(c.Transport, mws...)

				return c, nil
			},
			fx.ParamTags(builtConfig, "", MiddlewareGroup(name)),
			fx.ResultTags(NameTag(name)),
		)),
		fx.Supply(fx.Annotate(name, fx.ResultTags(clientNames))),
	)
}
