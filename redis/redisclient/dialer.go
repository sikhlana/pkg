package redisclient

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"time"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/dialer"
)

// checkConfig returns the one of dialers cfg names, or nil when it names none, or every problem with cfg together, each
// under its key, a dialer that can't be had among them.
func checkConfig(cfg *Config, dialers *dialer.Dialers) (*dialer.Dialer, error) {
	err := configvalidator.Validate(cfg)

	if cfg.Dialer == "" {
		return nil, err
	}

	d, dialerErr := dialers.Dialer(cfg.Dialer)
	if dialerErr == nil {
		return d, err
	}

	problems, _ := errors.AsType[configvalidator.Errors](err) // Validate returns nothing else for a Config.

	return nil, append(problems, &configvalidator.Error{Key: "dialer", Err: dialerErr})
}

// nodeDialer opens a client's connections through one of the app's dialers, as go-redis's own dialling opens them
// directly: TCP, then TLS when it's on, the two together within the connect timeout. go-redis does no TLS of its own over a dial
// function it's given, and bounds the dial for a command but not the one for a subscription.
type nodeDialer struct {
	dialer  *dialer.Dialer
	tls     *tls.Config
	timeout time.Duration
}

// DialContext connects to addr, a node's or a Sentinel's. With TLS, the server is verified under addr's host unless
// server_name, or a single node's own host, is set already. Without, go-redis can check the connection before it reuses
// it. It checks none over TLS, whoever dialled it.
func (d *nodeDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()

	conn, err := d.dialer.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err //nolint:wrapcheck // go-redis goes by the error's type, and it names the dialer and addr.
	}

	if d.tls == nil {
		return checked(conn), nil
	}

	cfg := d.tls

	if cfg.ServerName == "" {
		cfg = cfg.Clone()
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
