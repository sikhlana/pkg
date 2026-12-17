package redisclient

import (
	"context"
	"log/slog"

	"github.com/redis/go-redis/v9"
)

// UniversalOptions exposes the go-redis options spec maps to, which the built client hides behind its topology.
func UniversalOptions(spec Spec) (*redis.UniversalOptions, error) {
	return universalOptions(spec, slog.New(slog.DiscardHandler))
}

// Logf logs through the logger InstallLogger sets for go-redis, as go-redis does.
func Logf(ctx context.Context, format string, v ...any) {
	forwarder{}.Printf(ctx, format, v...)
}
