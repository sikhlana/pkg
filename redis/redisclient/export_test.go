package redisclient

import (
	"context"
	"log/slog"

	"github.com/redis/go-redis/v9"
)

// UniversalOptions exposes the go-redis options cfg maps to, which the built client hides behind its topology.
func UniversalOptions(cfg Config) (*redis.UniversalOptions, error) {
	return universalOptions(cfg, slog.New(slog.DiscardHandler), 0)
}

// Logf logs through the logger InstallLogger sets for go-redis, as go-redis does.
func Logf(ctx context.Context, format string, v ...any) {
	forwarder{}.Printf(ctx, format, v...)
}
