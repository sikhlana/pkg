package dialer

import (
	"context"
	"net"

	"go.uber.org/fx"
)

// nativeName is the name [ProvideNative] registers the native backend under.
const nativeName = "native"

// Native is the native backend: it connects directly, as a [net.Dialer] does, resolving host names in the process. Build
// one with [NewNative].
type Native struct {
	dialer net.Dialer

	// closing ends when the backend closes, and with it every dial under way.
	closing context.Context
	close   context.CancelFunc
}

// ProvideNative registers [Native] as the backend native, for an app whose dialers may connect directly. No backend is
// registered unless the app lists one. It takes no settings: its section, which an app needn't name, is an empty struct.
func ProvideNative() fx.Option {
	return ProvideBackend(nativeName, func() func(string, struct{}) *Native {
		return func(string, struct{}) *Native { return NewNative() }
	})
}

// NewNative returns a [Native], for [New].
func NewNative() *Native {
	closing, cancel := context.WithCancel(context.Background())

	return &Native{closing: closing, close: cancel}
}

// Open does nothing: with nothing between the process and its servers, there's nothing to prove.
func (*Native) Open(context.Context) error {
	return nil
}

// DialContext connects to addr, as [net.Dialer.DialContext] does. It fails with [ErrClosed] once the backend has closed.
func (n *Native) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if n.closing.Err() != nil {
		return nil, ErrClosed
	}

	dialing, cancel := context.WithCancel(ctx)
	defer cancel()

	stop := context.AfterFunc(n.closing, cancel)
	defer stop()

	conn, err := n.dialer.DialContext(dialing, network, addr)

	if err != nil && ctx.Err() == nil && n.closing.Err() != nil {
		return nil, ErrClosed
	}

	return conn, err //nolint:wrapcheck // net's error names the address.
}

// Close ends every dial under way, and leaves the connections already made to their users.
func (n *Native) Close(context.Context) error {
	n.close()

	return nil
}
