package kernelrun

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun/runerr"
)

// startup runs an app's start on two contexts, where fx has one. fx rolls a failed start back on the context the
// OnStart hooks ran on, and runs no OnStop hook once that has ended, so a start ended by a signal or its timeout would
// stop nothing. Here the OnStart hooks run on a context that ends with the caller's or at the start timeout, and fx on
// one that goes on for the stop timeout after that, which the OnStop hooks get. Hooks reach their context through the
// [fx.Lifecycle] decorate wraps, since fx hands every hook its own. See docs/kernel.md.
type startup struct {
	// hookCtx is the OnStart hooks' context, set before the app starts.
	hookCtx context.Context

	// end marks the start as ended, which starts the stop timeout. Only the first call counts.
	end func()

	mu sync.Mutex

	// failure is the error of the OnStart hook that ended the start, and rollback the context OnStop hooks run on once
	// it has ended.
	failure  error
	rollback context.Context
}

// decorate wraps the app's lifecycle in one whose hooks run on s's contexts.
func (s *startup) decorate() fx.Option {
	return fx.Decorate(func(lc fx.Lifecycle) fx.Lifecycle { return &startupLifecycle{next: lc, startup: s} })
}

// run runs the app's OnStart hooks under startTimeout, or until ctx ends. A start that ends early, by either or by a
// failing hook, gets stopTimeout for the hook in flight to return and for the OnStop hooks of what had started, on a
// context with ctx's values, but not its cancellation, that carries runerr.ErrNotStarted. run then returns what ended
// the start: the failing hook's error, or the hooks' context's.
func (s *startup) run(ctx context.Context, app *fx.App, startTimeout, stopTimeout time.Duration) error {
	ctx = runerr.With(ctx, runerr.ErrNotStarted)

	hookCtx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()

	fxCtx, giveUp := context.WithCancel(context.WithoutCancel(ctx))
	defer giveUp()

	s.hookCtx = hookCtx
	s.end = sync.OnceFunc(func() {
		rollback, expire := context.WithTimeout(fxCtx, stopTimeout)

		context.AfterFunc(rollback, func() {
			expire()
			giveUp()
		})

		s.mu.Lock()
		defer s.mu.Unlock()

		s.rollback = rollback
	})

	hold := context.AfterFunc(hookCtx, s.end)
	err := app.Start(fxCtx)

	switch {
	case err != nil && s.stopContext(fxCtx).Err() != nil:
		// The stop timeout ran out, so err may be no more than that.
		return cmp.Or(s.failed(), hookCtx.Err())
	case err != nil:
		return err
	case hold():
		// The hooks' context can't end the start any more.
		return nil
	default:
		// It ended as the last hook succeeded. fx has nothing to roll back, so the app is stopped as it would have been.
		s.end()

		return errors.Join(hookCtx.Err(), app.Stop(s.stopContext(fxCtx)))
	}
}

// start runs onStart, an OnStart hook, unless the start has ended. A hook that fails once its context has ended
// failed because of it, whatever it returns, so its error then matches the context's too.
func (s *startup) start(onStart func(context.Context) error) error {
	err := s.hookCtx.Err()
	if err == nil {
		err = onStart(s.hookCtx)

		if ended := s.hookCtx.Err(); err != nil && ended != nil && !errors.Is(err, ended) {
			err = fmt.Errorf("%w: %w", ended, err)
		}
	}

	if err != nil {
		s.mu.Lock()
		s.failure = err
		s.mu.Unlock()

		s.end()
	}

	return err
}

// failed returns the error of the OnStart hook that ended the start, if one did.
func (s *startup) failed() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.failure
}

// stop runs onStop, an OnStop hook that fx hands ctx, unless its context has ended. fx skips a hook then too, but it
// can learn of a rollback's end a moment after the hooks do.
func (s *startup) stop(ctx context.Context, onStop func(context.Context) error) error {
	ctx = s.stopContext(ctx)

	if err := ctx.Err(); err != nil {
		return err
	}

	return onStop(ctx)
}

// stopContext returns the context for an OnStop hook that fx hands ctx: the rollback's once the start has ended early.
func (s *startup) stopContext(ctx context.Context) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.rollback != nil {
		return s.rollback
	}

	return ctx
}

// startupLifecycle is an app's lifecycle whose hooks run on its startup's contexts.
type startupLifecycle struct {
	next    fx.Lifecycle
	startup *startup
}

// Append adds h.
func (l *startupLifecycle) Append(h fx.Hook) { //nolint:forbidigo // fx.Lifecycle's method takes the struct.
	if onStart := h.OnStart; onStart != nil {
		h.OnStart = func(context.Context) error { return l.startup.start(onStart) }
	}

	if onStop := h.OnStop; onStop != nil {
		h.OnStop = func(ctx context.Context) error { return l.startup.stop(ctx, onStop) }
	}

	l.next.Append(h)
}
