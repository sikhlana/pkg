package httprouter

import (
	"fmt"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// ProvideServer provides the httpserver server name, serving a router built through the [Provider] with
// [WithName](name) from the [Spec] spec returns and the Handlers handlers return. The server is built from the Spec's
// embedded httpserver Config and Settings, so it is otherwise an httpserver server: list httpserver.ProvideRunner(name)
// to run it, and httpserver.ProvideMiddleware(name, ...) wraps it. The Handlers are private to it, so a handler
// constructor listed for two servers builds one instance for each, and a nil Handler is left out.
//
// spec can take any parameters fx can supply, and returns a Spec, optionally followed by an error; one returning
// anything else, such as the [Config], fails startup in every command with [ErrInvalidBuild]. A duplicate or invalid
// name ([ErrInvalidName]), a result that doesn't implement Handler, or a router build failure such as an invalid Spec
// or [ErrRouteRegistration] fails startup, naming the server. ProvideServer takes no annotations; use an fx.In struct
// for tagged dependencies.
func ProvideServer(name string, spec any, handlers ...any) fx.Option {
	// Checked here as well as by Instance, so an invalid name fails once, before httpserver checks it too.
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	built := wiring.NameTag("spec::built", name)
	handlerGroup := wiring.InstanceGroupTag("handler::provided", name)

	opts := []fx.Option{
		wiring.Instance(name, spec, builtSpec, fxwiring.ResultTags(built)),
	}

	for _, h := range handlers {
		opts = append(opts, fx.Provide(fx.Private, fx.Annotate(h, fx.As(new(Handler)), fx.ResultTags(handlerGroup))))
	}

	opts = append(opts, httpserver.ProvideServer(
		name,
		func(spec Spec, hs []Handler, p Provider) (httpserver.Spec, error) {
			e, err := p(spec, hs, WithName(name))
			if err != nil {
				return httpserver.Spec{}, fmt.Errorf("building router %q: %w", name, err)
			}

			return httpserver.Spec{Config: spec.Config.Config, Settings: spec.Settings.Settings, Handler: e}, nil
		},
		fx.ParamTags(built, handlerGroup, ""),
	))

	return wiring.Module(opts...)
}

// builtSpec returns spec as it is: the Provider checks it whole when it builds the router, which every server built
// from it goes through.
func builtSpec(_ string, spec Spec) Spec {
	return spec
}
