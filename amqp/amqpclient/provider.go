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
	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// Provider builds a connection from a [Spec], connecting before it returns: it tries the addresses in turn, each
// attempt bounded by Settings.ConnectTimeout, and fails when none accepts. Building can therefore block for up to the
// number of addresses times the connect timeout. The Spec's Config is validated, then its Settings are checked, each
// problem under its field path, such as Settings.Heartbeat; with TLS enabled the CA and key pair are read once, then
// re-read as they rotate, and material that can't be loaded fails the build. A set password is read too, and re-read on
// every connect. A Config that names a dialer makes every connect go through it, within the same timeout; one the app
// doesn't have is among the Config's problems. Once built, the connection reconnects on its own when it drops, waiting
// Settings.ReconnectInterval and backing off on repeated failures. Errors name addresses, never a URL or the password.
// The caller closes the connection, once: a second Close blocks forever. opts set per-build options, such as
// [WithName], and a nil Option is skipped.
type Provider func(spec Spec, opts ...Option) (*rabbitmq.Conn, error)

// ProviderParams is NewProvider's input.
type ProviderParams struct {
	fx.In

	// Logger receives the connections' records: go-rabbitmq's own, such as failed connects and reconnects, and the
	// password's and tlsconfig's, when they're loaded and rotate. Nil, or none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`

	// Dialers are the app's dialers, one of which a Spec's Config may name. Nil, or none in the graph, is an app with
	// none, where a Config that names one fails the build.
	Dialers *dialer.Dialers `optional:"true"`
}

// NewProvider returns a Provider whose connections log through p.Logger.
func NewProvider(p ProviderParams) Provider {
	base := p.Logger

	if base == nil {
		base = slog.New(slog.DiscardHandler)
	}

	return func(spec Spec, opts ...Option) (*rabbitmq.Conn, error) {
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

		r, amqpCfg, err := connectionSettings(spec, dialWith(d), o, logger)
		if err != nil {
			return nil, err
		}

		conn, err := rabbitmq.NewClusterConn(r,
			rabbitmq.WithConnectionOptionsConfig(rabbitmq.Config(amqpCfg)),
			rabbitmq.WithConnectionOptionsLogger(libraryLogger{logger: logger}),
			rabbitmq.WithConnectionOptionsBaseReconnectInterval(spec.reconnectInterval()),
		)
		if err != nil {
			return nil, fmt.Errorf("connecting: %w", err)
		}

		return conn, nil
	}
}

// connectionSettings returns the resolver and the amqp091 config a connection for spec connects with, over dial.
func connectionSettings(
	spec Spec,
	dial dialFunc,
	o options,
	logger *slog.Logger,
) (*resolver, amqp.Config, error) {
	cfg := spec.Config

	// tlsconfig's verifier takes server_name when the config is built, and crypto/tls sends no name for an IP address,
	// so a single address's host goes in before the build.
	if cfg.TLS.ServerName == "" && len(cfg.Addrs) == 1 {
		cfg.TLS.ServerName, _, _ = net.SplitHostPort(cfg.Addrs[0])
	}

	tlsConfig, err := cfg.TLS.TLSConfig(logger, tlsconfig.WithReloadInterval(spec.ReloadInterval))
	if err != nil {
		return nil, amqp.Config{}, fmt.Errorf("building tls config: %w", err)
	}

	r := &resolver{addrs: slices.Clone(cfg.Addrs), user: cfg.User}

	if cfg.Password.IsSet() {
		r.password, err = cfg.Password.Open(configvalue.Options[string]{
			Name:     "amqp password",
			Logger:   logger,
			Interval: spec.ReloadInterval,
		})
		if err != nil {
			return nil, amqp.Config{}, fmt.Errorf("opening password: %w", err)
		}
	}

	props := amqp.NewConnectionProperties()

	if o.name != "" {
		props["connection_name"] = o.name
	}

	c := &connector{
		timeout: spec.connectTimeout(),
		// One and a half heartbeats, as long as amqp091 gives a read.
		writeTimeout: spec.heartbeat() * 3 / 2,
		tls:          tlsConfig,
		serverName:   cfg.TLS.ServerName,
		dial:         dial,
	}

	return r, amqp.Config{
		Vhost:      cfg.vhost(),
		Heartbeat:  spec.heartbeat(),
		Properties: props,
		Dial:       c.Dial,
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

// amqpURL returns the URL go-rabbitmq dials addr with. The scheme stays amqp:// even with TLS: the connector does the
// handshake, since amqp091 would verify every address under the first one's name.
func amqpURL(user *url.Userinfo, addr string) string {
	u := url.URL{Scheme: "amqp", User: user, Host: addr}

	return u.String()
}

// connector opens the transport for one connection attempt: TCP, then TLS when it's enabled, verified under the host
// dialled unless server_name is set.
type connector struct {
	timeout      time.Duration
	writeTimeout time.Duration
	tls          *tls.Config
	serverName   string
	dial         dialFunc
}

// boundedConn is a connection each of whose writes fails after timeout. amqp091 bounds only reads. A write to a broker
// that has stopped reading would block until TCP gives up, and hold the lock amqp091 needs to close the connection, so
// the publishers and consumers on it would never move to the one go-rabbitmq dials in its place.
type boundedConn struct {
	net.Conn

	timeout time.Duration
}

// Write writes b within the connection's timeout.
func (c *boundedConn) Write(b []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(c.timeout)); err != nil {
		return 0, err
	}

	return c.Conn.Write(b)
}

// Dial connects to addr within the timeout and leaves the deadline on the connection, so the AMQP handshake runs under
// it too; amqp091 clears it once the connection is open. Each write to the connection gets the write timeout.
func (c *connector) Dial(network, addr string) (net.Conn, error) {
	deadline := time.Now().Add(c.timeout)

	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()

	tcpConn, err := c.dial(ctx, network, addr)
	if err != nil {
		return nil, err
	}

	// Under TLS, so the connection amqp091 gets is still the *tls.Conn.
	conn := &boundedConn{Conn: tcpConn, timeout: c.writeTimeout}

	err = conn.SetDeadline(deadline)
	if err != nil {
		_ = conn.Close()

		return nil, fmt.Errorf("setting deadline on %s: %w", addr, err)
	}

	if c.tls == nil {
		return conn, nil
	}

	cfg := c.tls.Clone()

	if c.serverName == "" {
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

// WithName names the connection: the broker lists it under the name as its connection name, and every record it logs
// carries the name as the client attribute, the password's and tlsconfig's included. An empty name adds nothing.
func WithName(name string) Option {
	return func(o *options) {
		o.name = name
	}
}
