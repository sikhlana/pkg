package redisclient

import (
	"context"
	"log/slog"
	"net"

	"github.com/redis/go-redis/v9"

	"go.saifmahmud.name/pkg/dialer"
)

// Checked exposes what go-redis is given for conn, a connection a dialer made without TLS.
func Checked(conn net.Conn) net.Conn {
	return checked(conn)
}

// PingContext exposes the context a named client pings with as the app starts within ctx.
func PingContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return pingContext(ctx)
}

// UniversalOptions exposes the go-redis options spec maps to, which the built client hides behind its topology.
func UniversalOptions(spec Spec) (*redis.UniversalOptions, error) {
	return UniversalOptionsThrough(spec, nil)
}

// UniversalOptionsThrough exposes the go-redis options spec maps to for a client that connects through d.
func UniversalOptionsThrough(spec Spec, d *dialer.Dialer) (*redis.UniversalOptions, error) {
	return universalOptions(spec, d, slog.New(slog.DiscardHandler))
}

// Logf logs through the logger InstallLogger sets for go-redis, as go-redis does.
func Logf(ctx context.Context, format string, v ...any) {
	forwarder{}.Printf(ctx, format, v...)
}
