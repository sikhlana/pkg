package httprouter

import (
	"fmt"
	"log/slog"
	"reflect"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
	"go.uber.org/fx"

	"github.com/sikhlana/pkg/config/configvalidator"
	"github.com/sikhlana/pkg/http/httpnegotiation"
	"github.com/sikhlana/pkg/http/httpproblem"
	"github.com/sikhlana/pkg/http/httpserver/clientip"
	"github.com/sikhlana/pkg/http/httpvalidation"
)

// Handler mounts its routes on a router. Register gets a group of its own, with no prefix, so middleware it adds with
// g.Use runs only on the routes it registers on g afterwards, and it can't change server-wide settings. Register
// panics as Echo does on a route it rejects, such as a second one with the same method and path; the Provider
// recovers that into ErrRouteRegistration.
type Handler interface {
	Register(g *echo.Group)
}

// Provider builds a router from a Config and the handlers that mount its routes. The Config is validated, and an
// invalid one fails the build. A nil handler, or a nil pointer or func behind the interface, is left out, and a router
// with no handlers answers every request with a 404. A handler that panics while registering fails the build with an
// error matching ErrRouteRegistration. opts set per-build settings, such as WithName, and a nil Option is skipped.
//
// The router it returns removes a trailing slash before routing, then runs report, Recover, CORS and CSRF when enabled,
// the body limit and the context timeout, in that order, before the route's own middleware and handler. Middleware a
// caller adds with e.Use runs after all of them, just before the route's. Bodies bind through ProviderParams.Codecs and
// httpnegotiation's built-in ones, and httpnegotiation.Respond negotiates among them; two codecs claiming one media
// type fail the build with an error matching httpnegotiation.ErrDuplicateMediaType. Errors render as RFC 9457 problem
// details through httpproblem, with ProviderParams.Extractors' members. c.Validate and c.ValidateCtx validate through
// httpvalidation with ProviderParams.Rules and ProviderParams.Validators, c.ValidateCtx handing rules the request's
// context; a duplicate or invalid rule fails the build with an error matching httpvalidation.ErrDuplicateRule or
// httpvalidation.ErrInvalidRule, and a validation failure renders as a 422 problem. c.RealIP() is clientip.FromRequest's
// answer: resolved through the trusted proxies of the httpserver server serving the request, or the remote address's
// host for a router served any other way.
type Provider func(cfg Config, handlers []Handler, opts ...Option) (*echo.Echo, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Logger receives the routers' records, and Echo's own. Nil, or none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`

	// Codecs are the codecs every router binds and answers through, beside httpnegotiation's built-in ones: the
	// app's httpnegotiation.CodecGroup under fx. A nil codec is left out.
	Codecs []httpnegotiation.Codec `group:"httpnegotiation:codec"`

	// Extractors add their members to every problem every router renders: the app's httpproblem.ExtractorGroup
	// under fx. A nil extractor is left out.
	Extractors []httpproblem.Extractor `group:"httpproblem:extractor"`

	// Validators run after the built-in struct validator on every router's c.Validate and c.ValidateCtx: the app's
	// httpvalidation.ValidatorGroup under fx. A nil validator is left out.
	Validators []httpvalidation.Validator `group:"httpvalidation:validator"`

	// Rules are the custom rules every router's struct validator runs: the app's httpvalidation.RuleGroup under fx.
	// A nil rule is left out.
	Rules []httpvalidation.Rule `group:"httpvalidation:rule"`
}

// Option sets a per-build setting of a Provider.
type Option func(*options)

// options holds the settings a Provider's Options set for one build.
type options struct {
	name string
}

// middlewareConfig is an Echo middleware config, which builds its middleware or reports why it can't.
type middlewareConfig interface {
	ToMiddleware() (echo.MiddlewareFunc, error)
}

// NewProvider returns a Provider whose routers log through p.Logger, negotiate through p.Codecs, render problems
// with p.Extractors' members and validate with p.Rules and p.Validators.
func NewProvider(p ProviderParams) Provider {
	base := p.Logger
	problems := httpproblem.NewWriter(p.Extractors...)

	if base == nil {
		base = slog.New(slog.DiscardHandler)
	}

	return func(cfg Config, handlers []Handler, opts ...Option) (*echo.Echo, error) {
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

		if err := configvalidator.Validate(&cfg); err != nil {
			return nil, fmt.Errorf("validating config: %w", err)
		}

		negotiator, err := httpnegotiation.NewNegotiator(p.Codecs...)
		if err != nil {
			return nil, fmt.Errorf("building negotiator: %w", err)
		}

		set, err := httpvalidation.NewSet(p.Rules, p.Validators...)
		if err != nil {
			return nil, fmt.Errorf("building validator: %w", err)
		}

		return newRouter(cfg, logger, negotiator, problems, set, handlers)
	}
}

// newRouter builds a router for a validated cfg, as Provider describes it.
func newRouter(
	cfg Config,
	logger *slog.Logger,
	negotiator *httpnegotiation.Negotiator,
	problems *httpproblem.Writer,
	set *httpvalidation.Set,
	handlers []Handler,
) (*echo.Echo, error) {
	e := echo.NewWithConfig(echo.Config{
		Logger:           logger,
		HTTPErrorHandler: errorHandler(problems),
		IPExtractor:      clientip.FromRequest,
		// echo.New allows a later route to replace an earlier one; this router rejects it instead, so which handler
		// serves a route never depends on the order handlers register in.
		Router:                       echo.NewRouter(echo.RouterConfig{}),
		NoGroupAutoRegister404Routes: true,
		Binder:                       binder{negotiator: negotiator},
		Validator:                    validator{set: set},
	})

	if err := install(e, cfg, logger); err != nil {
		return nil, err
	}

	// Without a plugged-in codec, Respond's fallback to the built-in codecs gives the same answers, so the request
	// copy is only paid when it changes something.
	if len(negotiator.Codecs()) > 0 {
		e.Use(carry(negotiator))
	}

	for _, h := range handlers {
		if isNil(h) {
			continue
		}

		if err := register(e.Group(""), h); err != nil {
			return nil, err
		}
	}

	return e, nil
}

// WithName names the router: every record it logs carries the name as the server attribute. An empty name adds
// nothing.
func WithName(name string) Option {
	return func(o *options) {
		o.name = name
	}
}

// install adds the standard middleware stack to e, as Provider describes it.
func install(e *echo.Echo, cfg Config, logger *slog.Logger) error {
	pre, err := build(middleware.RemoveTrailingSlashConfig{})
	if err != nil {
		return err
	}

	configs := []middlewareConfig{middleware.RecoverConfig{DisableStackAll: true}}

	if cfg.CORS.Enabled {
		configs = append(configs, cfg.CORS.echoConfig())
	}

	if cfg.CSRF.Enabled {
		configs = append(configs, cfg.CSRF.echoConfig())
	}

	configs = append(configs,
		middleware.BodyLimitConfig{LimitBytes: cfg.bodyLimit()},
		middleware.ContextTimeoutConfig{Timeout: cfg.contextTimeout()},
	)

	use, err := build(configs...)
	if err != nil {
		return err
	}

	e.Pre(pre...)
	e.Use(report(logger))
	e.Use(use...)

	return nil
}

// build returns the middleware each of configs builds, in order, or the first one's error.
func build(configs ...middlewareConfig) ([]echo.MiddlewareFunc, error) {
	built := make([]echo.MiddlewareFunc, 0, len(configs))

	for _, c := range configs {
		m, err := c.ToMiddleware()
		if err != nil {
			return nil, fmt.Errorf("building %T middleware: %w", c, err)
		}

		built = append(built, m)
	}

	return built, nil
}

// register calls h.Register on g, returning ErrRouteRegistration, naming h's type and wrapping the panic, when it
// panics.
func register(g *echo.Group, h Handler) error {
	var err error

	func() {
		defer func() {
			if r := recover(); r != nil {
				cause, ok := r.(error)

				if !ok {
					cause = fmt.Errorf("%v", r)
				}

				err = fmt.Errorf("%w: %T: %w", ErrRouteRegistration, h, cause)
			}
		}()

		h.Register(g)
	}()

	return err
}

// isNil reports whether v is nil, or a nil pointer, func, map, slice or channel behind an interface.
func isNil(v any) bool {
	if v == nil {
		return true
	}

	rv := reflect.ValueOf(v)

	switch rv.Kind() { //nolint:exhaustive // Only kinds that can be nil are checked; the rest never are.
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan, reflect.Interface:
		return rv.IsNil()
	default:
		return false
	}
}
