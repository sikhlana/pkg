package httpserver

import (
	"fmt"
	"log/slog"
	"net/http"

	"go.uber.org/fx"

	"github.com/sikhlana/pkg/config/configvalidator"
	"github.com/sikhlana/pkg/http/httpserver/clientip"
	"github.com/sikhlana/pkg/tls/tlsconfig"
)

// Provider builds a Server from a Config and the handler it serves. The Config is validated, and with TLS enabled its
// key pair, and any client CAs, are read once to build the TLS configuration, which then re-reads them as they rotate;
// a pair that can't be loaded fails the build. It returns ErrNilHandler for a nil handler, or a nil pointer or func
// behind the interface. The Server it returns is inert until Listen is called. opts set per-build settings, such as
// WithName, WithTLSReloadInterval and WithDrainDelay, and a nil Option is skipped.
type Provider func(cfg Config, handler http.Handler, opts ...Option) (*Server, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Logger receives the servers' records, and net/http's own error reports at Debug. Nil, or none in the graph,
	// discards them.
	Logger *slog.Logger `optional:"true"`
}

// NewProvider returns a Provider whose servers log through p.Logger.
func NewProvider(p ProviderParams) Provider {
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
			cfg:        cfg,
			handler:    handler,
			tlsConfig:  tlsConfig,
			resolver:   resolver,
			logger:     logger,
			drainDelay: o.drainDelay,
			done:       make(chan struct{}),
		}, nil
	}
}
