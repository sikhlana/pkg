package grpcserver

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/grpcreflect/v2"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
)

// Provider builds the handler of a gRPC server from a [Spec] and the services it serves, for an httpserver server to
// serve. The Spec's Config is validated, then its Settings are checked, each problem reported under its config key or
// field path, such as Settings.MaxMessageSize; an invalid Spec fails the build. The embedded httpserver Settings are
// left to httpserver's Provider, which checks them when it builds the server. A nil service, or a nil pointer or func
// behind the interface, is left out. A service that panics while registering fails the build with an error matching
// [ErrServiceRegistration]. opts set per-build settings, [WithName] and [WithInterceptors], and a nil [Option] is
// skipped.
//
// The handler answers the gRPC, gRPC-Web and Connect protocols for every procedure the services register, refuses an
// incoming message over the maximum message size with ResourceExhausted, and fails a call to an unknown method of a
// served service with Unimplemented, through the interceptors; an unknown service gets net/http's 404, which clients
// read as Unimplemented. With reflection on it also serves the gRPC server reflection service. Each call runs under the
// earlier of the client's deadline and the maximum call duration, and the request's read and write deadlines fall a
// second past it, replacing the server's ReadTimeout and WriteTimeout.
//
// Built-in interceptors run outside every interceptor given, outermost first: telemetry, which names the request's
// span after the procedure and records the code the client receives; drain, which ends a streaming call with
// Unavailable once [httpserver.ShuttingDown] fires; error logging, which logs at Error every failure the client
// receives without a message of the handler's; and recovery, which turns a panic into Internal and logs it.
type Provider func(spec Spec, services []Service, opts ...Option) (http.Handler, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Logger receives the servers' records: failures the client can't see, panics with their stacks, and a warning
	// when a call's deadlines can't be set. Nil, or none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`
}

// Option sets a per-build setting of a [Provider].
type Option func(*options)

// options holds the settings a Provider's Options set for one build.
type options struct {
	name         string
	interceptors []Interceptor
}

// WithName names the server: every record it logs carries the name as the server attribute. An empty name adds
// nothing. [ProvideServer] passes it for every server.
func WithName(name string) Option {
	return func(o *options) {
		o.name = name
	}
}

// WithInterceptors adds interceptors to the server's, run inside the built-in ones, lowest order outermost as
// [OrderedInterceptor] describes, keeping their given order for ties. A nil interceptor, or a nil pointer, func, map,
// slice or channel behind one, or either wrapped by [Ordered], is left out. Given more than once, the interceptors add
// up. [ProvideServer] passes the server's [InterceptorGroup].
func WithInterceptors(interceptors ...Interceptor) Option {
	return func(o *options) {
		o.interceptors = append(o.interceptors, interceptors...)
	}
}

// NewProvider returns a Provider whose servers log through p.Logger.
func NewProvider(p ProviderParams) Provider {
	base := p.Logger

	if base == nil {
		base = slog.New(slog.DiscardHandler)
	}

	return func(spec Spec, services []Service, opts ...Option) (http.Handler, error) {
		var o options

		for _, opt := range opts {
			if opt != nil {
				opt(&o)
			}
		}

		logger := base

		if o.name != "" {
			logger = logger.With(slog.String("server", o.name))
		}

		if err := configvalidator.Validate(&spec.Config); err != nil {
			return nil, fmt.Errorf("validating config: %w", err)
		}

		if err := spec.check(); err != nil {
			return nil, fmt.Errorf("validating settings: %w", err)
		}

		return newHandler(spec, logger, services, o.interceptors)
	}
}

// newHandler builds the handler for a checked spec, as Provider describes it.
func newHandler(spec Spec, logger *slog.Logger, services []Service, interceptors []Interceptor) (http.Handler, error) {
	// Filled once every procedure is registered, before the handler serves, for the telemetry interceptor.
	known := make(procedures)
	server := connect.NewServer(slices.Concat(builtins(logger, known), chain(interceptors))...)

	for _, s := range services {
		if isNil(s) {
			continue
		}

		if err := register(server, s); err != nil {
			return nil, err
		}
	}

	if spec.Config.Reflection {
		// Through register, so a service that registered reflection itself fails the build rather than panicking.
		if err := register(server, RegisterFunc(func(s *connect.Server) { grpcreflect.Register(s) })); err != nil {
			return nil, err
		}
	}

	for s := range server.Specs() {
		known[s.Procedure] = struct{}{}
	}

	server.SetUnknownHandler(unknownMethod)

	mux := http.NewServeMux()
	// Clamped before the conversion, so a size past a 32-bit int can't wrap.
	connecthttp.Mount(mux, server, connecthttp.WithReadMaxBytes(int(min(spec.maxMessageSize(), math.MaxInt))))

	return &bound{next: mux, maxCallDuration: spec.maxCallDuration(), logger: logger}, nil
}

// register calls s.Register on server, returning ErrServiceRegistration, naming s's type and wrapping the panic, when
// it panics.
func register(server *connect.Server, s Service) error {
	var err error

	func() {
		defer func() {
			if r := recover(); r != nil {
				cause, ok := r.(error)

				if !ok {
					cause = fmt.Errorf("%v", r)
				}

				err = fmt.Errorf("%w: %T: %w", ErrServiceRegistration, s, cause)
			}
		}()

		s.Register(server)
	}()

	return err
}

// unknownMethod fails a call to a method no service registered with Unimplemented. Set as the server's unknown
// handler, it runs through the interceptors, unlike connect's default.
func unknownMethod(_ context.Context, spec connect.Spec, _ connect.ServerStream) error {
	return connect.Errorf(connect.CodeUnimplemented, "procedure %q not registered", spec.Procedure)
}
