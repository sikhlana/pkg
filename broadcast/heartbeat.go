package broadcast

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// heartbeatTopic is the reserved topic every serving receiver broadcasts its heartbeat on.
const heartbeatTopic = reservedPrefix + "heartbeat"

// HeartbeatCheck returns a check that fails with ErrNotServing while the receiver doesn't serve, and with
// ErrNoHeartbeat when no heartbeat has arrived through the backend within the heartbeat timeout, counted from when
// the receiver started serving. Every serving receiver broadcasts one each heartbeat interval, and its own echo
// counts, so the check tells whether the backend carries messages at all. With the local backend there's no
// transport to check, and it passes while the receiver serves. It isn't in readiness unless the app adds it: one
// transport outage would take every replica out of rotation at once.
func (r *Receiver) HeartbeatCheck() func(ctx context.Context) error {
	return func(context.Context) error {
		if !r.serving.Load() {
			return ErrNotServing
		}

		if r.isLocal {
			return nil
		}

		if age := r.heartbeatAge(); age > r.timeout {
			return fmt.Errorf("%w: last %s ago", ErrNoHeartbeat, age.Round(time.Millisecond))
		}

		return nil
	}
}

// beat broadcasts the heartbeat through b each interval until ctx ends, and counts each interval that passes with the
// last heartbeat older than the timeout, logging the first of each outage. A send that hasn't finished within an
// interval is abandoned, so one that hangs delays neither the next heartbeat nor the count.
func (r *Receiver) beat(ctx context.Context, b *Broadcaster) {
	ticks, stop := r.tick(r.interval)
	defer stop()

	outage := false

	for {
		sendCtx, cancel := context.WithTimeout(ctx, r.interval)

		if err := b.heartbeat(sendCtx); err != nil {
			r.logger.DebugContext(ctx, "sending broadcast heartbeat", slog.String("error", err.Error()))
		}

		cancel()

		select {
		case <-ctx.Done():
			return
		case <-ticks:
		}

		age := r.heartbeatAge()

		switch {
		case age <= r.timeout:
			if outage {
				r.logger.InfoContext(ctx, "broadcast heartbeats resumed")
			}

			outage = false
		case !outage:
			outage = true

			r.logger.WarnContext(ctx, "broadcast heartbeats missed", slog.Duration("since", age))

			fallthrough
		default:
			r.instr.missedHeartbeat(ctx)
		}
	}
}

// heartbeatAge returns how long ago the last heartbeat arrived, or the receiver started serving, on the monotonic
// clock, so a wall-clock step can neither fail a healthy check nor hide an outage.
func (r *Receiver) heartbeatAge() time.Duration {
	return r.elapsed() - time.Duration(r.lastHeartbeat.Load())
}
