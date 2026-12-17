package grpcserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// grace is how long past a call's deadline its request's read and write deadlines fall, so a call ended by its
// context still writes its DeadlineExceeded status before the HTTP deadline resets the stream.
const grace = time.Second

// bound runs each call under its server's maximum call duration: next sees a request whose context ends at the cap, or
// earlier at the client's deadline once connect applies it, and whose read and write deadlines fall grace after the
// cap, replacing the server's ReadTimeout and WriteTimeout. The request's context carries a stopper for the drain
// interceptor.
type bound struct {
	next            http.Handler
	maxCallDuration time.Duration
	logger          *slog.Logger
	warned          atomic.Bool
}

// ServeHTTP serves r through next under the call's deadlines. A response writer whose deadlines can't be set, such as
// a middleware's writer without Unwrap, is logged at Warn once per server, and the call carries on under the server's
// timeouts. next gets a copy of r, so the Pattern http.ServeMux sets on it stays off the request otelhttp holds.
func (b *bound) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), b.maxCallDuration)
	defer cancel()

	rc := http.NewResponseController(w)
	deadline := time.Now().Add(b.maxCallDuration + grace)

	if err := errors.Join(rc.SetReadDeadline(deadline), rc.SetWriteDeadline(deadline)); err != nil &&
		b.warned.CompareAndSwap(false, true) {
		b.logger.LogAttrs(ctx, slog.LevelWarn, "grpc call deadlines not set; calls run under the server's timeouts",
			slog.String("error", err.Error()),
		)
	}

	s := &stopper{rc: rc}
	defer s.finish()

	b.next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, stopperKey{}, s)))
}

// stopperKey keys a request's stopper in its context.
type stopperKey struct{}

// stopper ends a call's request from outside its handler: stop sets the read deadline to now, which unblocks a handler
// waiting to receive, and the write deadline to grace from now, which resets a stream whose client stopped reading.
// http.ResponseController mustn't be used once the handler has returned, so finish marks the request done and a later
// stop does nothing; a stop already running finishes first.
type stopper struct {
	rc *http.ResponseController

	mu   sync.Mutex
	done bool
}

// stop sets the request's read deadline to now and its write deadline to grace from now, unless finish has run.
func (s *stopper) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.done {
		return
	}

	now := time.Now()

	_ = s.rc.SetReadDeadline(now)
	_ = s.rc.SetWriteDeadline(now.Add(grace))
}

// finish marks the request done, so a later stop does nothing.
func (s *stopper) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.done = true
}

// stopperFrom returns the stopper bound put in ctx. Every call a Provider's handler serves passes through bound.
func stopperFrom(ctx context.Context) *stopper {
	s, _ := ctx.Value(stopperKey{}).(*stopper)

	return s
}
