package httpserver

import (
	"fmt"
	"log/slog"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// Provider builds a [Server] from a [Spec]: the operator's [Config], the developer's [Settings] and the handler it
// serves. The Config and the Settings are validated, and with TLS enabled the Config's key pair, and any client CAs,
// are read once to build the TLS configuration, which then re-reads them as they rotate; a pair that can't be loaded
// fails the build. It returns [ErrNilHandler] for a nil handler, or a nil pointer or func behind the interface. The
// Server it returns is inert until [Server.Listen] is called. opts set per-build settings, such as [WithName], and a
// nil [Option] is skipped.
type Provider func(spec Spec, opts ...Option) (*Server, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Logger receives the servers' records, and net/http's own error reports at Debug. Nil, or none in the graph,
	// discards them.
	Logger *slog.Logger `optional:"true"`

	// TracerProvider, MeterProvider and Propagator instrument every server the Provider builds when any is set: each
	// request gets a server span and the HTTP server metrics, outside every middleware, and an incoming trace context
	// is continued, or on a server whose Config sets PublicEndpoint, linked to. Each one absent is a no-op, never
	// OpenTelemetry's global. With none set, servers aren't instrumented.
	TracerProvider trace.TracerProvider          `optional:"true"`
	MeterProvider  metric.MeterProvider          `optional:"true"`
	Propagator     propagation.TextMapPropagator `optional:"true"`
}

// NewProvider returns a Provider whose servers log through p.Logger and are instrumented through p's providers.
func NewProvider(p ProviderParams) Provider {
	instr := newInstrumentation(p.TracerProvider, p.MeterProvider, p.Propagator)
	base := p.Logger

	if base == nil {
		base = slog.New(slog.DiscardHandler)
	}

	return func(spec Spec, opts ...Option) (*Server, error) {
		if isNil(spec.Handler) {
			return nil, ErrNilHandler
		}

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

		tlsConfig, err := spec.Config.TLS.TLSConfig(logger, tlsconfig.WithReloadInterval(spec.TLSReloadInterval))
		if err != nil {
			return nil, fmt.Errorf("building tls config: %w", err)
		}

		resolver, err := clientip.New(spec.Config.TrustedProxies)
		if err != nil {
			return nil, fmt.Errorf("building client ip resolver: %w", err)
		}

		return &Server{
			cfg:          spec.Config,
			settings:     spec.Settings,
			handler:      instr.wrap(spec.Handler, o.name, spec.Config),
			tlsConfig:    tlsConfig,
			resolver:     resolver,
			logger:       logger,
			done:         make(chan struct{}),
			shuttingDown: make(chan struct{}),
		}, nil
	}
}
