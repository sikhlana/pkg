package httprouter

import (
	"fmt"

	"go.uber.org/fx"

	"github.com/sikhlana/pkg/http/httpserver"
)

// ProvideServer provides the httpserver server name, serving a router built through the Provider with WithName(name)
// from the Config config returns and the Handlers handlers return. It is otherwise an httpserver server. The Config and
// Handlers are private to it, so a handler constructor listed for two servers builds one instance for each, and a nil
// Handler is left out.
//
// A duplicate or invalid name (ErrInvalidName), a result that doesn't implement Handler, or a router build failure
// such as ErrRouteRegistration fails startup, naming the server. ProvideServer takes no annotations; use an fx.In
// struct for tagged dependencies.
func ProvideServer(name string, config any, handlers ...any) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	configTag := fmt.Sprintf(`name:"httprouter:config::provided:%s"`, name)
	handlerGroup := fmt.Sprintf(`group:"httprouter:handler::provided:%s"`, name)

	opts := []fx.Option{
		fx.Provide(fx.Private, fx.Annotate(config, fx.ResultTags(configTag))),
	}

	for _, h := range handlers {
		opts = append(opts, fx.Provide(fx.Private, fx.Annotate(h, fx.As(new(Handler)), fx.ResultTags(handlerGroup))))
	}

	opts = append(opts, httpserver.ProvideServer(
		name,
		func(cfg Config, hs []Handler, p Provider) (httpserver.Spec, error) {
			e, err := p(cfg, hs, WithName(name))
			if err != nil {
				return httpserver.Spec{}, fmt.Errorf("building router %q: %w", name, err)
			}

			return httpserver.Spec{Config: cfg.Config, Handler: e}, nil
		},
		fx.ParamTags(configTag, handlerGroup, ""),
	))

	return fx.Module("httprouter", opts...)
}
