package socks5dialer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"go.uber.org/fx"
	"golang.org/x/net/proxy"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/dialer"
)

// Params is [New]'s input beside the dialer's own.
type Params struct {
	fx.In

	// Logger receives the password's records, when it's loaded and rotates. Nil, or none in the graph, discards them.
	Logger *slog.Logger `optional:"true"`
}

// Backend is a dialer's way out through a SOCKS5 proxy: a [dialer.Backend] that opens a connection to the proxy for each
// of the dialer's own. Build one with [New]. It's safe for concurrent use.
type Backend struct {
	addr string
	user string

	// password is nil when the config has none.
	password *configvalue.Reloader[string]

	// closing ends as the backend closes, and with it every dial under way.
	closing context.Context
	end     context.CancelFunc
}

// New returns the backend of the dialer name, through the proxy cfg names, for [dialer.New]; [Module] builds its own. It
// connects nothing. It fails with every problem with cfg, each under its key, and then, under password, for a password
// file that can't be read, or with [ErrInvalidPassword].
func New(name string, cfg Config, p Params) (*Backend, error) {
	return newBackend(name, cfg, p, configvalue.DefaultInterval)
}

// newBackend is New with a password that's read again once reread has passed since it was last.
func newBackend(name string, cfg Config, p Params, reread time.Duration) (*Backend, error) {
	if err := configvalidator.Validate(&cfg); err != nil {
		return nil, err //nolint:wrapcheck // dialer puts them under the operator's key, and only as they are
	}

	closing, end := context.WithCancel(context.Background())
	b := &Backend{addr: cfg.Addr, user: cfg.User, closing: closing, end: end}

	if !cfg.Password.IsSet() {
		return b, nil
	}

	password, err := cfg.Password.Open(configvalue.Options[string]{
		Name:     "socks5 password",
		Attrs:    []slog.Attr{slog.String("dialer", name)},
		Logger:   p.Logger,
		Interval: reread,
		Check:    checkPassword,
	})
	if err == nil {
		// configvalue checks what it reads again, and not what it read first.
		err = checkPassword(password.Get(context.Background()))
	}

	if err != nil {
		end()

		return nil, &configvalidator.Error{Key: "password", Err: err}
	}

	b.password = password

	return b, nil
}

// Open opens a connection to the proxy and closes it, which proves that something listens there. It doesn't prove that
// it's a proxy, or that it takes the credentials: a proxy checks those only for a connection to somewhere.
func (b *Backend) Open(ctx context.Context) error {
	if b.closing.Err() != nil {
		return dialer.ErrClosed
	}

	opening, stop := b.during(ctx)
	defer stop()

	conn, err := (&net.Dialer{}).DialContext(opening, "tcp", b.addr)
	if err != nil {
		return b.explain(ctx, err)
	}

	_ = conn.Close() // it has served its purpose

	return nil
}

// DialContext opens a connection to addr through the proxy, which resolves its host name. It reads the password anew once
// 30 seconds have passed since it last did.
//
// What it returns is the TCP connection to the proxy itself, socket included, but for its remote address, which is addr.
func (b *Backend) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if b.closing.Err() != nil {
		return nil, dialer.ErrClosed
	}

	dialing, stop := b.during(ctx)
	defer stop()

	way := &proxyDialer{}

	d, err := proxy.SOCKS5("tcp", b.addr, b.credentials(ctx), way)
	if err != nil {
		return nil, fmt.Errorf("building the proxy's dialer: %w", err)
	}

	// It returns the connection behind an interface, where clients can't find its socket.
	_, err = d.(proxy.ContextDialer).DialContext(dialing, network, addr) //nolint:errcheck // x/net's is one
	if err != nil {
		return nil, b.explain(ctx, err)
	}

	return &conn{TCPConn: way.conn, remote: address{network: network, addr: addr}}, nil
}

// Close ends every dial under way, and leaves the connections already made to their users.
func (b *Backend) Close(context.Context) error {
	b.end()

	return nil
}

// credentials returns what the proxy is offered, or nil without a user.
func (b *Backend) credentials(ctx context.Context) *proxy.Auth {
	if b.user == "" {
		return nil
	}

	auth := &proxy.Auth{User: b.user}

	if b.password != nil {
		auth.Password = b.password.Get(ctx)
	}

	return auth
}

// during returns a context that ends with ctx or the backend, whichever is first, and a function that ends it.
func (b *Backend) during(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	forget := context.AfterFunc(b.closing, cancel)

	return ctx, func() {
		forget()
		cancel()
	}
}

// explain returns why something for ctx failed with err: ctx or the backend when either has ended, since x/net then says
// only that it ran out of time.
func (b *Backend) explain(ctx context.Context, err error) error {
	// x/net gives the connection ctx's deadline, which can end a read just before ctx itself does.
	if deadline, bounded := ctx.Deadline(); bounded && !time.Now().Before(deadline) {
		<-ctx.Done()
	}

	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("connecting through %s: %w", b.addr, contextError(ctx))
	case b.closing.Err() != nil:
		return dialer.ErrClosed
	default:
		return err
	}
}

// contextError returns an error for a context that has ended, matching both its error and its cause.
func contextError(ctx context.Context) error {
	err, cause := ctx.Err(), context.Cause(ctx)

	if errors.Is(cause, err) {
		return cause
	}

	return fmt.Errorf("%w: %w", err, cause)
}

// proxyDialer connects to the proxy for x/net, and keeps the connection, which x/net hides.
type proxyDialer struct {
	net.Dialer

	conn *net.TCPConn
}

// DialContext connects to the proxy.
func (d *proxyDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	c, err := d.Dialer.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err //nolint:wrapcheck // net's error names the address
	}

	d.conn = c.(*net.TCPConn) //nolint:errcheck // a tcp dial gives one

	return c, nil
}

// conn is a connection through the proxy.
type conn struct {
	*net.TCPConn

	remote address
}

// RemoteAddr returns the address dialled, as the client gave it, where the TCP connection's own is the proxy's.
func (c *conn) RemoteAddr() net.Addr { return c.remote }

// address is the address a connection was dialled at, as the client gave it. The proxy resolves it, and another dial of it
// through the proxy goes to the same place.
type address struct{ network, addr string }

// Network returns the dial's network.
func (a address) Network() string { return a.network }

// String returns the dial's address.
func (a address) String() string { return a.addr }
