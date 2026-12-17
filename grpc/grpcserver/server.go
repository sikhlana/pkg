package grpcserver

import (
	"fmt"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// ProvideServer provides the httpserver server name, serving the services services return through a handler built by
// the [Provider] with [WithName](name) and [WithInterceptors] of [InterceptorGroup](name), from the [Spec] spec
// returns. The server is built from the Spec's embedded httpserver Config and Settings, always with unencrypted HTTP/2,
// whatever the Settings' UnencryptedHTTP2 says, so without TLS plain gRPC clients connect with prior knowledge. It is
// otherwise an httpserver server: list [httpserver.ProvideRunner](name) to run it, and
// [httpserver.ProvideMiddleware](name, ...) wraps it. The services are private to it, so a service constructor listed
// for two servers builds one instance for each, and a nil [Service] is left out.
//
// spec can take any parameters fx can supply, and returns a Spec, optionally followed by an error; one returning
// anything else, such as the [Config], fails startup in every command with [ErrInvalidBuild]. A duplicate or invalid
// name ([ErrInvalidName]), a result that doesn't implement Service, or a build failure such as an invalid Spec or
// [ErrServiceRegistration] fails startup, naming the server. ProvideServer takes no annotations; use an fx.In struct
// for tagged dependencies.
func ProvideServer(name string, spec any, services ...any) fx.Option {
	// Checked here as well as by Instance, so an invalid name fails once, before httpserver checks it too.
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	built := wiring.NameTag("spec::built", name)
	serviceGroup := wiring.InstanceGroupTag("service::provided", name)

	opts := []fx.Option{
		wiring.Instance(name, spec, builtSpec, fxwiring.ResultTags(built)),
	}

	for _, s := range services {
		opts = append(opts, fx.Provide(fx.Private, fx.Annotate(s, fx.As(new(Service)), fx.ResultTags(serviceGroup))))
	}

	opts = append(opts,
		httpserver.ProvideServer(
			name,
			func(spec Spec, ss []Service, is []Interceptor, p Provider) (httpserver.Spec, error) {
				h, err := p(spec, ss, WithName(name), WithInterceptors(is...))
				if err != nil {
					return httpserver.Spec{}, fmt.Errorf("building grpc server %q: %w", name, err)
				}

				settings := spec.Settings.Settings
				settings.UnencryptedHTTP2 = true

				return httpserver.Spec{Config: spec.Config.Config, Settings: settings, Handler: h}, nil
			},
			fx.ParamTags(built, serviceGroup, InterceptorGroup(name), ""),
		),
		fx.Supply(fx.Annotate(name, fx.ResultTags(serverNames))),
	)

	return wiring.Module(opts...)
}

// builtSpec returns spec as it is: the Provider checks it whole when it builds the server's handler, which every
// server built from it goes through.
func builtSpec(_ string, spec Spec) Spec {
	return spec
}
