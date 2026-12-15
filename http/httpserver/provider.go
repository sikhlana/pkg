package httpserver

import (
	"fmt"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// Provider builds a [Server] from a [Config] and the handler it serves. The Config is validated, and with TLS enabled
// its key pair, and any client CAs, are read once to build the TLS configuration, which then re-reads them as they
// rotate; a pair that can't be loaded fails the build. It returns [ErrNilHandler] for a nil handler, or a nil pointer
// or func behind the interface. The Server it returns is inert until [Server.Listen] is called. opts set per-build
// settings, such as [WithName], [WithTLSReloadInterval], [WithDrainDelay] and [WithUnencryptedHTTP2], and a nil
// [Option] is skipped.
type Provider func(cfg Config, handler http.Handler, opts ...Option) (*Server, error)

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

	return func(cfg Config, handler http.Handler, opts ...Option) (*Server, error) {
		if isNil(handler) {
			return nil, ErrNilHandler
		}

		var o options

		for _, opt := range opts {
			if opt != nil {
				opt(&o)
			}
		}

		if o.drainDelay < 0 {
			return nil, fmt.Errorf("%w: %s", ErrNegativeDrainDelay, o.drainDelay)
		}

		logger := base

		if o.name != "" {
			logger = logger.With(slog.String("server", o.name))
		}

		if err := configvalidator.Validate(&cfg); err != nil {
			return nil, fmt.Errorf("validating config: %w", err)
		}

		tlsConfig, err := cfg.TLS.TLSConfig(logger, tlsconfig.WithReloadInterval(o.tlsReloadInterval))
		if err != nil {
			return nil, fmt.Errorf("building tls config: %w", err)
		}

		resolver, err := clientip.New(cfg.TrustedProxies)
		if err != nil {
			return nil, fmt.Errorf("building client ip resolver: %w", err)
		}

		return &Server{
			cfg:              cfg,
			handler:          instr.wrap(handler, o.name, cfg),
			tlsConfig:        tlsConfig,
			resolver:         resolver,
			logger:           logger,
			drainDelay:       o.drainDelay,
			unencryptedHTTP2: o.unencryptedHTTP2,
			done:             make(chan struct{}),
			shuttingDown:     make(chan struct{}),
		}, nil
	}
}
