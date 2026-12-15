package grpcserver

import (
	"fmt"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpserver"
)

// ProvideServer provides the httpserver server name, serving the services services return through a handler built by
// the [Provider] with [WithName](name) and [WithInterceptors] of [InterceptorGroup](name), from the [Config] config
// returns. The server is built with unencrypted HTTP/2, so without TLS plain gRPC clients connect with prior
// knowledge. It is otherwise an httpserver server: list [httpserver.ProvideRunner](name) to run it, and
// [httpserver.ProvideMiddleware](name, ...) wraps it. The Config and services are private to it, so a service
// constructor listed for two servers builds one instance for each, and a nil [Service] is left out.
//
// A duplicate or invalid name ([ErrInvalidName]), a result that doesn't implement Service, or a build failure such as
// [ErrServiceRegistration] fails startup, naming the server. ProvideServer takes no annotations; use an fx.In struct
// for tagged dependencies.
func ProvideServer(name string, config any, services ...any) fx.Option {
	if err := checkName(name); err != nil {
		return fx.Error(err)
	}

	configTag := fmt.Sprintf(`name:"grpcserver:config::provided:%s"`, name)
	serviceGroup := fmt.Sprintf(`group:"grpcserver:service::provided:%s"`, name)

	opts := []fx.Option{
		fx.Provide(fx.Private, fx.Annotate(config, fx.ResultTags(configTag))),
	}

	for _, s := range services {
		opts = append(opts, fx.Provide(fx.Private, fx.Annotate(s, fx.As(new(Service)), fx.ResultTags(serviceGroup))))
	}

	opts = append(opts,
		httpserver.ProvideServer(
			name,
			func(cfg Config, ss []Service, is []Interceptor, p Provider) (httpserver.Spec, error) {
				h, err := p(cfg, ss, WithName(name), WithInterceptors(is...))
				if err != nil {
					return httpserver.Spec{}, fmt.Errorf("building grpc server %q: %w", name, err)
				}

				return httpserver.Spec{Config: cfg.Config, Handler: h, UnencryptedHTTP2: true}, nil
			},
			fx.ParamTags(configTag, serviceGroup, InterceptorGroup(name), ""),
		),
		fx.Supply(fx.Annotate(name, fx.ResultTags(serverNames))),
	)

	return fx.Module("grpcserver", opts...)
}
