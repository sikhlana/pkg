package amqpclient

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/wagslane/go-rabbitmq"

	"go.saifmahmud.name/pkg/dialer"
)

// ConnectionSettings exposes the resolver and the amqp091 config a connection for spec dials with, which the built
// connection hides.
func ConnectionSettings(spec Spec, opts ...Option) (rabbitmq.Resolver, amqp.Config, error) {
	return connectionSettings(spec, dialWith(nil), buildOptions(opts), slog.New(slog.DiscardHandler))
}

// NewDialer returns the dial function a connection uses, with dial in place of the TCP dial, so a test can route
// host names to its own listeners.
func NewDialer(
	timeout time.Duration,
	tlsConfig *tls.Config,
	serverName string,
	dial func(ctx context.Context, network, addr string) (net.Conn, error),
) func(network, addr string) (net.Conn, error) {
	return (&connector{timeout: timeout, writeTimeout: timeout, tls: tlsConfig, serverName: serverName, dial: dial}).Dial
}

// DialWith exposes what a connection opens its TCP connections with.
func DialWith(d *dialer.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return dialWith(d)
}

// NewLibraryLogger returns the logger a connection hands go-rabbitmq.
func NewLibraryLogger(logger *slog.Logger) rabbitmq.Logger {
	return libraryLogger{logger: logger}
}

// ConnectTimeout, ReconnectInterval and Heartbeat expose the Settings' resolved durations.
var (
	ConnectTimeout    = Settings.connectTimeout
	ReconnectInterval = Settings.reconnectInterval
	Heartbeat         = Settings.heartbeat
)
