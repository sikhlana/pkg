package postgresclient

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// pinned is the connection string every pool's config is parsed from. pgxpool only accepts a config ParseConfig made,
// and ParseConfig merges the PG* environment variables, .pgpass and pg_service.conf beneath the connection string.
// Pinning every key the environment can set keeps it from changing a client or failing the parse; the Provider then
// overwrites every field the Spec owns. PGSERVICE can't be pinned, so the build refuses while it, or PGSERVICEFILE,
// is set.
const pinned = "host=localhost port=5432 user=postgres dbname='' password='' passfile='' " +
	"sslmode=disable sslrootcert='' sslcert='' sslkey='' sslcertmode=allow sslnegotiation=postgres " +
	"connect_timeout=0 target_session_attrs=any min_protocol_version=3.0 max_protocol_version=3.0 " +
	"channel_binding=prefer require_auth=''"

// Provider builds a pool from a [Spec]. The Spec's Config is validated, then its Settings are checked, each problem
// under its field path, such as Settings.ConnectTimeout; with TLS enabled the CA and key pair are read once, then
// re-read as they rotate, and material that can't be loaded fails the build. A set password is read too, and re-read
// for every new connection. The build fails with ErrServiceEnvironment while PGSERVICE or PGSERVICEFILE is set. A
// Config that names a dialer makes every connection go through it, those that ask the server to stop a cancelled query
// included; one the app doesn't have is among the Config's problems. The pool connects lazily: building it pings
// nothing, though pgxpool's health check starts at once, and a non-zero min_idle_conns dials in the background. The
// caller closes it. opts set per-build options, such as [WithName], and a nil Option is skipped.
type Provider func(spec Spec, opts ...Option) (*pgxpool.Pool, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Logger receives the pools' records: the password's and tlsconfig's, when they're loaded and rotate. Nil, or none
	// in the graph, discards them.
	Logger *slog.Logger `optional:"true"`

	// Dialers are the app's dialers, one of which a Spec's Config may name. Nil, or none in the graph, is an app with
	// none, where a Config that names one fails the build.
	Dialers *dialer.Dialers `optional:"true"`

	// TracerProvider and MeterProvider instrument every pool the Provider builds when either is set: each query, batch,
	// copy, prepare and connection gets a client span carrying the SQL text but never the query's parameters, and the
	// database client operation duration metric. The absent one is a no-op, never OpenTelemetry's global. With
	// neither set, pools aren't instrumented.
	TracerProvider trace.TracerProvider `optional:"true"`
	MeterProvider  metric.MeterProvider `optional:"true"`
}

// NewProvider returns a Provider whose pools log through p.Logger and are instrumented through p's providers.
func NewProvider(p ProviderParams) Provider {
	instr := newInstrumentation(p.TracerProvider, p.MeterProvider)
	base := p.Logger

	if base == nil {
		base = slog.New(slog.DiscardHandler)
	}

	return func(spec Spec, opts ...Option) (*pgxpool.Pool, error) {
		o := buildOptions(opts)
		logger := base

		if o.name != "" {
			logger = logger.With(slog.String("client", o.name))
		}

		d, err := checkConfig(&spec.Config, p.Dialers)
		if err != nil {
			return nil, fmt.Errorf("validating config: %w", err)
		}

		err = configvalidator.ValidateField(&spec, &spec.Settings)
		if err != nil {
			return nil, fmt.Errorf("validating settings: %w", err)
		}

		poolCfg, err := poolConfig(spec, d, logger)
		if err != nil {
			return nil, err
		}

		if instr != nil {
			poolCfg.ConnConfig.Tracer = instr.tracer()
		}

		pool, err := pgxpool.NewWithConfig(context.Background(), poolCfg)
		if err != nil {
			return nil, fmt.Errorf("building pool: %w", err)
		}

		return pool, nil
	}
}

// poolConfig returns the pgxpool config for spec, connecting through d unless it's nil: the pinned connection string's,
// with every field spec owns overwritten.
func poolConfig(spec Spec, d *dialer.Dialer, logger *slog.Logger) (*pgxpool.Config, error) {
	cfg, interval := spec.Config, spec.ReloadInterval

	if err := checkServiceEnvironment(); err != nil {
		return nil, err
	}

	poolCfg, err := pgxpool.ParseConfig(pinned)
	if err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}

	// pgx hands the TLS config to crypto/tls as it is, so with no server_name the handshake would have no name to
	// verify against. tlsconfig's verifier takes the name when the config is built, and crypto/tls sends none for an
	// IP address, so the host goes in before the build.
	if cfg.TLS.ServerName == "" {
		cfg.TLS.ServerName = cfg.Host
	}

	tlsConfig, err := cfg.TLS.TLSConfig(logger, tlsconfig.WithReloadInterval(interval))
	if err != nil {
		return nil, fmt.Errorf("building tls config: %w", err)
	}

	cc := poolCfg.ConnConfig
	cc.Host = cfg.Host
	cc.Port = uint16(cfg.port()) //nolint:gosec // validated to 0-65535
	cc.User = cfg.User
	cc.Database = cfg.Database
	cc.Password = ""
	cc.ConnectTimeout = spec.connectTimeout()
	cc.RuntimeParams = maps.Clone(spec.Params)
	cc.TLSConfig = tlsConfig
	cc.Fallbacks = nil
	cc.ValidateConnect = nil
	cc.SSLNegotiation = ""
	cc.KerberosSrvName = ""
	cc.KerberosSpn = ""

	if cc.RuntimeParams == nil {
		cc.RuntimeParams = map[string]string{}
	}

	if d != nil {
		cc.DialFunc = d.DialContext
		cc.LookupFunc = unresolved
	}

	poolCfg.MaxConns = cfg.Pool.maxConns()
	poolCfg.MinConns = 0
	poolCfg.MinIdleConns = cfg.Pool.MinIdleConns
	poolCfg.MaxConnLifetime = spec.Pool.connMaxLifetime()
	poolCfg.MaxConnLifetimeJitter = 0
	poolCfg.MaxConnIdleTime = spec.Pool.connMaxIdleTime()
	poolCfg.HealthCheckPeriod = spec.Pool.healthCheckPeriod()

	poolCfg.BeforeConnect, err = beforeConnect(cfg.Password, logger, interval)
	if err != nil {
		return nil, err
	}

	return poolCfg, nil
}

// checkServiceEnvironment returns ErrServiceEnvironment, naming the variable, when PGSERVICE or PGSERVICEFILE is set,
// even to an empty string: pgx would read the service file they name, which the connection string can't stop.
func checkServiceEnvironment() error {
	for _, name := range []string{"PGSERVICE", "PGSERVICEFILE"} {
		if _, set := os.LookupEnv(name); set {
			return fmt.Errorf("%w: %s", ErrServiceEnvironment, name)
		}
	}

	return nil
}

// beforeConnect returns the BeforeConnect hook that sets each new connection's password from a reloader over password,
// or nil when password is unset, so none is sent.
func beforeConnect(
	password configvalue.String,
	logger *slog.Logger,
	interval time.Duration,
) (func(context.Context, *pgx.ConnConfig) error, error) {
	if !password.IsSet() {
		return nil, nil //nolint:nilnil // a nil BeforeConnect sends no password
	}

	r, err := password.Open(configvalue.Options[string]{Name: "postgres password", Logger: logger, Interval: interval})
	if err != nil {
		return nil, fmt.Errorf("opening password: %w", err)
	}

	return func(ctx context.Context, cc *pgx.ConnConfig) error {
		cc.Password = r.Get(ctx)

		return nil
	}, nil
}

// Option sets a per-build option of a Provider.
type Option func(*options)

// options holds what a Provider's Options set for one build.
type options struct {
	name string
}

// buildOptions applies opts in order, skipping a nil Option.
func buildOptions(opts []Option) options {
	var o options

	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}

	return o
}

// WithName names the pool: every record it logs carries the name as the client attribute, the password's and
// tlsconfig's included. An empty name adds nothing.
func WithName(name string) Option {
	return func(o *options) {
		o.name = name
	}
}

// instrumentation is what instruments every pool a Provider builds. A nil instrumentation instruments nothing.
type instrumentation struct {
	tp trace.TracerProvider
	mp metric.MeterProvider
}

// newInstrumentation returns the instrumentation for the providers given, the absent one replaced by a no-op so
// otelpgx never falls back to OpenTelemetry's globals, or nil when neither is given.
func newInstrumentation(tp trace.TracerProvider, mp metric.MeterProvider) *instrumentation {
	if tp == nil && mp == nil {
		return nil
	}

	if tp == nil {
		tp = tracenoop.NewTracerProvider()
	}

	if mp == nil {
		mp = metricnoop.NewMeterProvider()
	}

	return &instrumentation{tp: codeOnlyTracerProvider{tp}, mp: mp}
}

// tracer returns an otelpgx tracer for one pool. otelpgx keeps parameters off by default, and its only knob turns
// them on, so it's given a filter that refuses every statement: parameters stay off whatever the default becomes.
func (i *instrumentation) tracer() *otelpgx.Tracer {
	return otelpgx.NewTracer(
		otelpgx.WithTracerProvider(i.tp),
		otelpgx.WithMeterProvider(i.mp),
		otelpgx.WithIncludeQueryParameters(func(string) bool { return false }),
	)
}
