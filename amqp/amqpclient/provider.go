package amqpclient

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/wagslane/go-rabbitmq"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// Provider builds a connection from a Config, connecting before it returns: it tries the addresses in turn, each
// attempt bounded by connect_timeout, and fails when none accepts. Building can therefore block for up to the number
// of addresses times connect_timeout. The Config is validated; with TLS enabled its CA and key pair are read once,
// then re-read as they rotate, and material that can't be loaded fails the build. A set password is read too, and
// re-read on every connect. Once built, the connection reconnects on its own when it drops, waiting reconnect_interval
// and backing off on repeated failures. Errors name addresses, never a URL or the password. The caller closes the
// connection, once: a second Close blocks forever. opts set per-build settings, such as WithName and
// WithReloadInterval, and a nil Option is skipped.
type Provider func(cfg Config, opts ...Option) (*rabbitmq.Conn, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Logger receives the connections' records: go-rabbitmq's own, such as failed connects and reconnects, and the
	// password's and tlsconfig's, when they're loaded and rotate. Nil, or none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`
}

// NewProvider returns a Provider whose connections log through p.Logger.
func NewProvider(p ProviderParams) Provider {
	base := p.Logger

	if base == nil {
		base = slog.New(slog.DiscardHandler)
	}

	return func(cfg Config, opts ...Option) (*rabbitmq.Conn, error) {
		o := buildOptions(opts)
		logger := base

		if o.name != "" {
			logger = logger.With(slog.String("client", o.name))
		}

		if err := configvalidator.Validate(&cfg); err != nil {
			return nil, fmt.Errorf("validating config: %w", err)
		}

		r, amqpCfg, err := connectionSettings(cfg, o, logger)
		if err != nil {
			return nil, err
		}

		conn, err := rabbitmq.NewClusterConn(r,
			rabbitmq.WithConnectionOptionsConfig(rabbitmq.Config(amqpCfg)),
			rabbitmq.WithConnectionOptionsLogger(libraryLogger{logger: logger}),
			rabbitmq.WithConnectionOptionsBaseReconnectInterval(cfg.reconnectInterval()),
		)
		if err != nil {
			return nil, fmt.Errorf("connecting: %w", err)
		}

		return conn, nil
	}
}

// connectionSettings returns the resolver and the amqp091 config a connection for cfg dials with.
func connectionSettings(cfg Config, o options, logger *slog.Logger) (*resolver, amqp.Config, error) {
	// tlsconfig's verifier takes server_name when the config is built, and crypto/tls sends no name for an IP address,
	// so a single address's host goes in before the build.
	if cfg.TLS.ServerName == "" && len(cfg.Addrs) == 1 {
		cfg.TLS.ServerName, _, _ = net.SplitHostPort(cfg.Addrs[0])
	}

	tlsConfig, err := cfg.TLS.TLSConfig(logger, tlsconfig.WithReloadInterval(o.reloadInterval))
	if err != nil {
		return nil, amqp.Config{}, fmt.Errorf("building tls config: %w", err)
	}

	r := &resolver{addrs: slices.Clone(cfg.Addrs), user: cfg.User}

	if cfg.Password.IsSet() {
		r.password, err = cfg.Password.Open(configvalue.Options[string]{
			Name:     "amqp password",
			Logger:   logger,
			Interval: o.reloadInterval,
		})
		if err != nil {
			return nil, amqp.Config{}, fmt.Errorf("opening password: %w", err)
		}
	}

	props := amqp.NewConnectionProperties()

	if o.name != "" {
		props["connection_name"] = o.name
	}

	d := &dialer{
		timeout:    cfg.connectTimeout(),
		tls:        tlsConfig,
		serverName: cfg.TLS.ServerName,
		dial:       (&net.Dialer{}).DialContext,
	}

	return r, amqp.Config{
		Vhost:      cfg.vhost(),
		Heartbeat:  cfg.heartbeat(),
		Properties: props,
		Dial:       d.Dial,
	}, nil
}

// resolver gives go-rabbitmq one amqp:// URL per address, in order, on every connect and reconnect, carrying the
// password as it reads at that moment.
type resolver struct {
	addrs    []string
	user     string
	password *configvalue.Reloader[string]
}

// Resolve returns the URLs. It never fails.
func (r *resolver) Resolve() ([]string, error) {
	user := url.User(r.user)

	if r.password != nil {
		user = url.UserPassword(r.user, r.password.Get(context.Background()))
	}

	urls := make([]string, 0, len(r.addrs))

	for _, addr := range r.addrs {
		urls = append(urls, amqpURL(user, addr))
	}

	return urls, nil
}

// amqpURL returns the URL go-rabbitmq dials addr with. The scheme stays amqp:// even with TLS: the dialer does the
// handshake, since amqp091 would verify every address under the first one's name.
func amqpURL(user *url.Userinfo, addr string) string {
	u := url.URL{Scheme: "amqp", User: user, Host: addr}

	return u.String()
}

// dialer opens the transport for one connection attempt: TCP, then TLS when it's enabled, verified under the host
// dialled unless server_name is set.
type dialer struct {
	timeout    time.Duration
	tls        *tls.Config
	serverName string
	dial       func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Dial connects to addr within the timeout and leaves the deadline on the connection, so the AMQP handshake runs under
// it too; amqp091 clears it once the connection is open.
func (d *dialer) Dial(network, addr string) (net.Conn, error) {
	deadline := time.Now().Add(d.timeout)

	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()

	conn, err := d.dial(ctx, network, addr)
	if err != nil {
		return nil, err
	}

	err = conn.SetDeadline(deadline)
	if err != nil {
		_ = conn.Close()

		return nil, fmt.Errorf("setting deadline on %s: %w", addr, err)
	}

	if d.tls == nil {
		return conn, nil
	}

	cfg := d.tls.Clone()

	if d.serverName == "" {
		cfg.ServerName, _, _ = net.SplitHostPort(addr)
	}

	tlsConn := tls.Client(conn, cfg)

	err = tlsConn.HandshakeContext(ctx)
	if err != nil {
		_ = conn.Close()

		return nil, fmt.Errorf("handshaking with %s: %w", addr, err)
	}

	return tlsConn, nil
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

// WithName names the connection: the broker lists it under the name as its connection name, and every record it logs
// carries the name as the client attribute, the password's and tlsconfig's included. An empty name adds nothing.
func WithName(name string) Option {
	return func(o *options) {
		o.name = name
	}
}

// WithReloadInterval sets the least time between checks of the connection's rotating files, its password and TLS
// material alike. Zero means configvalue's default of 30s; a negative interval fails the build of a connection with a
// password or TLS enabled.
func WithReloadInterval(d time.Duration) Option {
	return func(o *options) {
		o.reloadInterval = d
	}
}
