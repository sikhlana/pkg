package telemetry

import (
	"context"
	"time"
)

// FlushContext returns a context that ends after three quarters of the time left until ctx's deadline, or with ctx when
// it has none. The trace and metric packages flush under it on stop, since fx's stop hooks share one deadline, stopping
// fails once it passes, and a collector that's down holds a flush for as long as it's given. Use it in the stop hook of
// a provider of your own.
func FlushContext(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()

	if !ok {
		return context.WithCancel(ctx)
	}

	return context.WithTimeout(ctx, time.Until(deadline)*3/4)
}
