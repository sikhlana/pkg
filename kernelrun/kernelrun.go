// Package kernelrun runs an fx app's named runners between its start and stop: the first runner to return stops the
// rest, every ending stops the app through its OnStop hooks, and those hooks learn from runerr whether the run crashed.
package kernelrun

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"go.uber.org/dig"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun/runerr"
)

const (
	// DefaultStartTimeout bounds the app's OnStart hooks when Options.StartTimeout is zero.
	DefaultStartTimeout = 15 * time.Second

	// DefaultStopTimeout bounds the app's OnStop hooks when Options.StopTimeout is zero.
	DefaultStopTimeout = 15 * time.Second
)

// Options holds Run's developer settings. The zero value uses the defaults.
type Options struct {
	// StartTimeout bounds the OnStart hooks. Zero means DefaultStartTimeout.
	StartTimeout time.Duration

	// StopTimeout bounds the OnStop hooks, and all that's left of a start that ends early. Zero means
	// DefaultStopTimeout.
	StopTimeout time.Duration
}

// runParams is what Run collects from the app's graph.
type runParams struct {
	fx.In

	Runners []Runner     `group:"kernelrun:runner"`
	Logger  *slog.Logger `optional:"true"`
}

// Run builds an fx app from opts, starts it, runs its runners until the first returns or ctx ends, cancels the rest,
// waits for them and stops the app. A runner that ignores its context keeps Run waiting.
//
// Runners are checked before the start ([ErrNoRunners], [ErrDuplicateRunner], [ErrInvalidRunner], each also matching
// [ErrCheck]). Build and start failures, a panicking constructor or invoke included, are returned as their root
// cause, prefixed "building the app" or "starting the app". A start ended by ctx is a clean exit, unless a one-shot
// runner is registered: its work never ran, so Run returns an error matching [ErrInterrupted] and ctx's cause. Any
// other start failure is returned even if ctx has ended since. Runners end as [Func] describes; a recovered panic
// ([ErrPanicked]) or a [runtime.Goexit] ([ErrExited]) is a crash too, and each crash is wrapped with the runner's name.
//
// OnStop hooks run on a context with ctx's values but not its cancellation, bounded by the stop timeout, carrying the
// outcome for runerr.From. Run returns the joined crash errors and any stop failure, or nil. A start that ends early, by
// a failing hook, the start timeout or ctx, runs the OnStop hooks of what had started the same way, with the outcome
// [runerr.ErrNotStarted]; an OnStart hook still running then has the same stop timeout to return.
//
// To do that, Run decorates the app's [fx.Lifecycle], so opts can't decorate it at the app's root as well.
//
// Run never subscribes to signals or hears fx.Shutdowner; ctx is the only outside stop. With a *slog.Logger in the
// graph, crashes and stop failures log at Error and the lifecycle at Debug.
func Run(ctx context.Context, o Options, opts ...fx.Option) error {
	var (
		p runParams
		s startup
	)

	app := fx.New(
		fx.RecoverFromPanics(),
		s.decorate(),
		fx.Options(opts...),
		fx.Invoke(func(in runParams) { p = in }),
	)

	if err := app.Err(); err != nil {
		return fmt.Errorf("building the app: %w", dig.RootCause(err))
	}

	if err := check(p.Runners); err != nil {
		return &checkError{err: err}
	}

	logger := cmp.Or(p.Logger, slog.New(slog.DiscardHandler))

	if err := s.run(ctx, app, o.startTimeout(), o.stopTimeout()); err != nil {
		switch {
		// A failed hook is judged by its own error. err also holds those of the OnStop hooks run since, and one may
		// have returned a context.Canceled of its own.
		case !endedBy(ctx, cmp.Or(s.failed(), err)):
			return fmt.Errorf("starting the app: %w", dig.RootCause(err))
		case slices.ContainsFunc(p.Runners, func(r Runner) bool { return r.OneShot }):
			// The caller ended the start before a one-shot runner's work ran.
			return fmt.Errorf("starting the app: %w (%w)", ErrInterrupted, context.Cause(ctx))
		default:
			return nil
		}
	}

	outcome := errors.Join(runAll(ctx, logger, p.Runners)...)

	return errors.Join(outcome, stop(ctx, app, logger, outcome, o.stopTimeout()))
}

func (o Options) startTimeout() time.Duration {
	return cmp.Or(o.StartTimeout, DefaultStartTimeout)
}

func (o Options) stopTimeout() time.Duration {
	return cmp.Or(o.StopTimeout, DefaultStopTimeout)
}

// check reports the first problem with runners.
func check(runners []Runner) error {
	if len(runners) == 0 {
		return ErrNoRunners
	}

	seen := make(map[string]bool, len(runners))

	for _, r := range runners {
		switch {
		case r.Name == "":
			return fmt.Errorf("%w: empty name", ErrInvalidRunner)
		case r.Func == nil:
			return fmt.Errorf("%w %q: no function", ErrInvalidRunner, r.Name)
		case seen[r.Name]:
			return fmt.Errorf("%w %q", ErrDuplicateRunner, r.Name)
		}

		seen[r.Name] = true
	}

	return nil
}

// runAll runs every runner until the first returns, cancels the rest, waits for them and returns their crash errors,
// with a nil for each clean runner.
func runAll(ctx context.Context, logger *slog.Logger, runners []Runner) []error {
	runCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	crashes := make([]error, len(runners))

	var (
		first sync.Once
		wg    sync.WaitGroup
	)

	for i, r := range runners {
		logger.LogAttrs(ctx, slog.LevelDebug, "starting runner", slog.String("runner", r.Name))

		wg.Go(func() {
			var (
				err      error
				returned bool
			)

			// Deferred, so a runner that panics or exits through runtime.Goexit still ends the run, as a crash.
			defer func() {
				if v := recover(); v != nil {
					err = &panicError{value: v, stack: debug.Stack()}
				} else if !returned {
					err = ErrExited
				}

				// Classified before the cancellation below, so a first runner returning context.Canceled of its own
				// accord is a crash. Only a return can be interrupted: a panic or a Goexit is a bug, whoever stopped
				// the runner.
				crashes[i] = classify(runCtx, logger, r.Name, r.OneShot && returned, err)

				first.Do(func() {
					attrs := []slog.Attr{slog.String("runner", r.Name)}

					if err != nil {
						attrs = append(attrs, slog.Any("error", err))
					}

					logger.LogAttrs(ctx, slog.LevelDebug, "runner returned first", attrs...)
					cancel(&returnedError{runner: r.Name})
				})
			}()

			err = r.Func(runCtx)
			returned = true
		})
	}

	wg.Wait()

	logger.LogAttrs(ctx, slog.LevelDebug, "stopping the app", slog.String("cause", context.Cause(runCtx).Error()))

	return crashes
}

// classify returns nil for a clean return and the crash error otherwise, logging the crash. oneShot is set for a
// one-shot runner that returned, which crashes with ErrInterrupted when the caller's context stopped it.
func classify(runCtx context.Context, logger *slog.Logger, name string, oneShot bool, err error) error {
	switch {
	case oneShot && interrupted(runCtx, err):
		err = fmt.Errorf("%w (%w): %w", ErrInterrupted, context.Cause(runCtx), err)
	case clean(runCtx, err):
		return nil
	}

	attrs := []slog.Attr{slog.String("runner", name), slog.Any("error", err)}

	if p, ok := errors.AsType[*panicError](err); ok {
		attrs = append(attrs, slog.String("stack", string(p.stack)))
	}

	logger.LogAttrs(runCtx, slog.LevelError, "runner crashed", attrs...)

	return fmt.Errorf("running %s: %w", name, err)
}

// clean reports whether a runner returning err on runCtx exited cleanly: with nil, or with runCtx's own error once
// runCtx is done.
func clean(runCtx context.Context, err error) bool {
	return err == nil || endedBy(runCtx, err)
}

// interrupted reports whether a runner returning err on runCtx was stopped by the caller's context, a signal, a
// cancel or a deadline, rather than by another runner's return: err isn't nil, and runCtx is done with a cause other
// than a *returnedError, since context.Cause on runCtx reports the caller's cause when the caller ended it first.
func interrupted(runCtx context.Context, err error) bool {
	if err == nil || runCtx.Err() == nil {
		return false
	}

	_, byRunner := errors.AsType[*returnedError](context.Cause(runCtx))

	return !byRunner
}

// endedBy reports whether ctx is done and err is its error.
func endedBy(ctx context.Context, err error) bool {
	return ctx.Err() != nil && errors.Is(err, ctx.Err())
}

// stop runs the app's OnStop hooks under timeout, on a context that keeps ctx's values without its cancellation and
// carries outcome.
func stop(ctx context.Context, app *fx.App, logger *slog.Logger, outcome error, timeout time.Duration) error {
	stopCtx, cancel := context.WithTimeout(runerr.With(context.WithoutCancel(ctx), outcome), timeout)
	defer cancel()

	if err := app.Stop(stopCtx); err != nil {
		logger.LogAttrs(ctx, slog.LevelError, "stopping the app failed", slog.Any("error", err))

		return fmt.Errorf("stopping the app: %w", err)
	}

	logger.LogAttrs(ctx, slog.LevelDebug, "app stopped")

	return nil
}
