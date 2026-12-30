package httpaccesslog

import (
	"fmt"
	"log/slog"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/url/urlmask"
)

// Provider builds an access log from a [Spec]: the operator's [Config], which it validates, and the developer's
// [Settings], which it checks. opts set per-build settings, such as [WithName], and a nil [Option] is skipped.
type Provider func(spec Spec, opts ...Option) (*Middleware, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Logger receives the lines. Nil, or none in the graph, logs nothing.
	Logger *slog.Logger `optional:"true"`
}

// Option sets a per-build setting of a Provider.
type Option func(*options)

// options holds the settings a Provider's Options set for one build.
type options struct {
	name string
}

// WithName names the server whose requests are logged: every line carries the name as the server attribute. An empty
// name adds nothing. [ProvideMiddleware] passes it for every server.
func WithName(name string) Option {
	return func(o *options) {
		o.name = name
	}
}

// NewProvider returns a Provider whose access logs write to p.Logger.
func NewProvider(p ProviderParams) Provider {
	base := p.Logger

	if base == nil {
		base = slog.New(slog.DiscardHandler)
	}

	return func(spec Spec, opts ...Option) (*Middleware, error) {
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

		return &Middleware{
			logger:    logger,
			level:     spec.Config.Level,
			minStatus: spec.Config.MinStatus,
			show:      slices.Clone(spec.Show),
			masker:    urlmask.New(spec.Show...),
		}, nil
	}
}
