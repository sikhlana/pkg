package httprouter

import (
	"fmt"

	"go.uber.org/fx"

	"github.com/sikhlana/pkg/http/httpserver"
)

// ProvideServer provides the httpserver server name, serving a router built from the Config config returns and the
// Handlers handlers return. config and each of handlers can take any parameters fx can supply; config returns a
// Config and each handler constructor returns any type that implements Handler, each optionally followed by an error.
// The router is built through the Provider with WithName(name), so a decoration of the Provider at the app's root
// applies to it.
//
// The server is httpserver's in every other respect: list httpserver.ProvideRunner(name) in the commands that serve
// it, add middleware with httpserver.ProvideMiddleware(name, ...), and inject it under httpserver.NameTag(name).
// Nothing is built until something injects the server, and the config and handler constructors are called for it
// alone: the Config and Handlers can't be injected elsewhere, and a handler constructor listed for two servers builds
// one instance for each. A constructor returning a nil Handler leaves it out, for a condition known only when the
// server is built.
//
// A name an httpserver.ProvideServer also provides fails startup, and an invalid one with ErrInvalidName. A
// constructor whose result doesn't implement Handler fails startup, and so does any failure to build the router,
// such as ErrRouteRegistration, naming the server. ProvideServer takes no annotations: a constructor that needs a
// tagged dependency takes an fx.In struct with static tags.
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
