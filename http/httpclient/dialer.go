package httpclient

import (
	"context"
	"net"
	"time"

	"go.saifmahmud.name/pkg/dialer"
)

// timedDialer dials through one of the app's dialers within a timeout of its own, as a [net.Dialer] with a Timeout
// does. net/http gives a dial no deadline.
type timedDialer struct {
	dialer  *dialer.Dialer
	timeout time.Duration
}

// DialContext connects to addr through the dialer, within the timeout.
func (d *timedDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()

	return d.dialer.DialContext(ctx, network, addr) //nolint:wrapcheck // dialer's error names itself and addr.
}
