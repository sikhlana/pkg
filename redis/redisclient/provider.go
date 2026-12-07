package redisclient

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"time"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// Provider builds a client from a Config: a *redis.Client for one address or a master name, a *redis.ClusterClient
// for several addresses or the cluster flag. The Config is validated; with TLS enabled its CA and key pair are read
// once, then re-read as they rotate, and material that can't be loaded fails the build. A set password is read too,
// and re-read for every new connection; a set Sentinel password is read once. The client connects lazily: building
// it pings nothing, though a non-zero min_idle_conns dials in the background. Every command is bounded by its
// context's deadline, and by a socket timeout only when the Config sets one or the topology is a cluster or Sentinel,
// which defaults to DefaultTopologyTimeout. go-redis reads only the deadline for its socket timeouts, so cancelling a
// context that has none doesn't interrupt a blocking read. A connection is dialled once, so connect_timeout bounds
// opening it. The caller closes the client. opts set per-build settings, such as WithName and WithReloadInterval, and a
// nil Option is skipped.
type Provider func(cfg Config, opts ...Option) (redis.UniversalClient, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Logger receives the clients' records: the passwords' and tlsconfig's, when they're loaded and rotate. Nil, or
	// none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`

	// TracerProvider traces every client the Provider builds when it's set: each command and pipeline gets a client
	// span naming the command, never carrying its arguments. Unset, clients aren't traced. There's no MeterProvider:
	// go-redis's per-command metrics come only with its pool metrics, so ProvideClient records them for named clients,
	// from the graph's own metric.MeterProvider.
	TracerProvider trace.TracerProvider `optional:"true"`
}

// NewProvider returns a Provider whose clients log through p.Logger and are instrumented through p's providers.
func NewProvider(p ProviderParams) Provider {
	tp := p.TracerProvider
	base := p.Logger

	if base == nil {
		base = slog.New(slog.DiscardHandler)
	}

	return func(cfg Config, opts ...Option) (redis.UniversalClient, error) {
		o := buildOptions(opts)
		logger := base

		if o.name != "" {
			logger = logger.With(slog.String("client", o.name))
		}

		if err := configvalidator.Validate(&cfg); err != nil {
			return nil, fmt.Errorf("validating config: %w", err)
		}

		uo, err := universalOptions(cfg, logger, o.reloadInterval)
		if err != nil {
			return nil, err
		}

		client := redis.NewUniversalClient(uo)

		if tp == nil {
			return client, nil
		}

		// The statement is the command with its arguments, keys and values among them, so it stays off.
		err = redisotel.InstrumentTracing(client,
			redisotel.WithTracerProvider(codeOnlyTracerProvider{tp}),
			redisotel.WithDBStatement(false),
		)
		if err != nil {
			return nil, errors.Join(fmt.Errorf("instrumenting client: %w", err), client.Close())
		}

		return client, nil
	}
}

// universalOptions returns go-redis's options for cfg. An unset timeout is go-redis's "none", context deadlines always
// apply, and the wait for a free connection is left to the context, so a command is bounded by its context's deadline.
func universalOptions(cfg Config, logger *slog.Logger, interval time.Duration) (*redis.UniversalOptions, error) {
	// tlsconfig's verifier takes the name when the config is built, and crypto/tls sends none for an IP address, so a
	// single node's host goes in before the build. A cluster's or Sentinel's nodes are dialled at addresses only known
	// later, so they're verified against the host they're dialled at, which needs server_name for an IP address.
	if cfg.TLS.ServerName == "" && cfg.Topology.MasterName == "" && !cfg.Topology.cluster() {
		cfg.TLS.ServerName, _, _ = net.SplitHostPort(cfg.Topology.Addrs[0])
	}

	tlsConfig, err := cfg.TLS.TLSConfig(logger, tlsconfig.WithReloadInterval(interval))
	if err != nil {
		return nil, fmt.Errorf("building tls config: %w", err)
	}

	uo := &redis.UniversalOptions{
		Addrs:            slices.Clone(cfg.Topology.Addrs),
		MasterName:       cfg.Topology.MasterName,
		IsClusterMode:    cfg.Topology.Cluster,
		Username:         cfg.User,
		SentinelUsername: cfg.Topology.SentinelUser,
		// go-redis skips AUTH for a user whose password is unset or empty unless told, which would connect as the default
		// user.
		AuthEmptyPassword:         cfg.User != "",
		SentinelAuthEmptyPassword: cfg.Topology.SentinelUser != "",
		DB:                        cfg.Topology.Database,
		TLSConfig:                 tlsConfig,
		DialerRetries:             1,
		DialTimeout:               cfg.connectTimeout(),
		ReadTimeout:               cfg.readTimeout(),
		WriteTimeout:              cfg.writeTimeout(),
		ContextTimeoutEnabled:     true,
		PoolTimeout:               noPoolTimeout,
		PoolSize:                  cfg.Pool.maxConns(),
		MinIdleConns:              cfg.Pool.MinIdleConns,
		MaxIdleConns:              cfg.Pool.maxIdleConns(),
		ConnMaxLifetime:           cfg.Pool.connMaxLifetime(),
		ConnMaxIdleTime:           cfg.Pool.connMaxIdleTime(),
	}

	uo.CredentialsProviderContext, err = credentials(cfg, logger, interval)
	if err != nil {
		return nil, err
	}

	if cfg.Topology.SentinelPassword.IsSet() {
		uo.SentinelPassword, err = readOnce(cfg.Topology.SentinelPassword, logger, interval)
		if err != nil {
			return nil, err
		}
	}

	return uo, nil
}

// credentials returns the hook that gives each new connection the user and the password, read from a reloader over
// the password, or nil when the password is unset, so none is sent.
func credentials(
	cfg Config,
	logger *slog.Logger,
	interval time.Duration,
) (func(context.Context) (string, string, error), error) {
	if !cfg.Password.IsSet() {
		return nil, nil //nolint:nilnil // no hook sends no password
	}

	r, err := cfg.Password.Open(configvalue.Options[string]{Name: "redis password", Logger: logger, Interval: interval})
	if err != nil {
		return nil, fmt.Errorf("opening password: %w", err)
	}

	user := cfg.User

	return func(ctx context.Context) (string, string, error) {
		return user, r.Get(ctx), nil
	}, nil
}

// readOnce reads the Sentinel password. go-redis takes it as a fixed string, so it isn't re-read.
func readOnce(v configvalue.String, logger *slog.Logger, interval time.Duration) (string, error) {
	r, err := v.Open(configvalue.Options[string]{Name: "redis sentinel password", Logger: logger, Interval: interval})
	if err != nil {
		return "", fmt.Errorf("opening sentinel password: %w", err)
	}

	return r.Get(context.Background()), nil
}

// Option sets a per-build setting of a Provider.
type Option func(*options)

// options holds the settings a Provider's Options set for one build.
type options struct {
	name           string
	reloadInterval time.Duration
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

// WithName names the client: every record it logs carries the name as the client attribute, the passwords' and
// tlsconfig's included. An empty name adds nothing.
func WithName(name string) Option {
	return func(o *options) {
		o.name = name
	}
}

// WithReloadInterval sets the least time between checks of the client's rotating files, its password and TLS
// material alike. Zero means configvalue's default of 30s; a negative interval fails the build of a client with a
// password or TLS enabled.
func WithReloadInterval(d time.Duration) Option {
	return func(o *options) {
		o.reloadInterval = d
	}
}
