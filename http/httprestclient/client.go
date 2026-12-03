package httprestclient

import (
	"fmt"
	"net/http"

	"go.uber.org/fx"
	"resty.dev/v3"

	"github.com/sikhlana/pkg/config/configvalidator"
	"github.com/sikhlana/pkg/http/httpclient"
)

// NameTag returns the fx name tag ProvideClient provides the REST client name under, for injecting it with
// fx.ParamTags or a name struct tag.
func NameTag(name string) string {
	return fmt.Sprintf(`name:"httprestclient:client:%s"`, name)
}

// ProvideClient provides the REST client name under NameTag(name), built through the Provider from the Config
// constructor returns and the httpclient client name, which ProvideClient declares through httpclient.ProvideClient
// from the Config's embedded httpclient.Config, after validating the whole Config, so every problem with it is reported
// at once whichever client is injected. That client takes middleware through httpclient.ProvideMiddleware(name,
// ...) and can be injected under httpclient.NameTag(name) too.
//
// constructor can take any parameters fx can supply, and returns a Config, optionally followed by an error. Nothing
// is built until something injects either client, and every failure to build names the client. A name provided twice
// fails startup, and an invalid one with ErrInvalidName. anns are applied to constructor after its own; one that tags
// or converts the result fails startup. List httpclient.Module and Module beside it.
func ProvideClient(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	configTag := fmt.Sprintf(`name:"httprestclient:config::provided:%s"`, name)

	return fx.Module(
		"httprestclient",
		fx.Provide(
			fx.Private,
			fx.Annotate(constructor, append([]fx.Annotation{fx.ResultTags(configTag)}, anns...)...),
		),
		// Validated whole here, since the httpclient client is built first and checks only its own keys.
		httpclient.ProvideClient(name, func(cfg Config) (httpclient.Config, error) {
			if err := configvalidator.Validate(&cfg); err != nil {
				return httpclient.Config{}, fmt.Errorf("validating rest client %q config: %w", name, err)
			}

			return cfg.Config, nil
		}, fx.ParamTags(configTag)),
		fx.Provide(fx.Annotate(
			func(cfg Config, hc *http.Client, p Provider) (*resty.Client, error) {
				c, err := p(cfg, hc)
				if err != nil {
					return nil, fmt.Errorf("building rest client %q: %w", name, err)
				}

				return c, nil
			},
			fx.ParamTags(configTag, httpclient.NameTag(name), ""),
			fx.ResultTags(NameTag(name)),
		)),
	)
}
