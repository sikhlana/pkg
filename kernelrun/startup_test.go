package kernelrun_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/kernelrun/runerr"
)

// stopped is what the OnStop hook of a module that had started was given, and how often it ran.
type stopped struct {
	runs     int
	outcome  error
	live     bool
	value    any
	deadline time.Time
	at       time.Time
}

// hook returns the OnStop hook that records into s.
func (s *stopped) hook(ctx context.Context) error {
	s.runs++
	s.outcome = runerr.From(ctx)
	s.live = ctx.Err() == nil
	s.value = ctx.Value(ctxKey{})
	s.deadline, _ = ctx.Deadline()
	s.at = time.Now()

	return nil
}

// ignoring returns an OnStart hook that takes d, whatever its context, and returns err.
func ignoring(d time.Duration, err error) func(context.Context) error {
	return func(context.Context) error {
		time.Sleep(d)

		return err
	}
}

func TestAStartThatEndsStopsWhatHadStarted(t *testing.T) {
	t.Parallel()

	const (
		startTimeout = 10 * time.Second
		stopTimeout  = 20 * time.Second
	)

	errPing := errors.New("ping failed")

	for name, tt := range map[string]struct {
		// signal is when the caller's context is cancelled, or zero for never.
		signal time.Duration
		later  func(context.Context) error

		// ended is how long after the start began the first module is stopped, and left what it then has of the stop
		// timeout.
		ended, left time.Duration
		want        error
	}{
		"a later hook fails": {
			later: ignoring(time.Second, errPing),
			ended: time.Second, left: stopTimeout, want: errPing,
		},
		"a signal while a later hook waits": {
			signal: time.Second, later: waitDone,
			ended: time.Second, left: stopTimeout,
		},
		"the start timeout while a later hook waits": {
			later: waitDone,
			ended: startTimeout, left: stopTimeout, want: context.DeadlineExceeded,
		},
		"a signal a later hook fails on with an error of its own": {
			signal: time.Second, later: func(ctx context.Context) error {
				<-ctx.Done()

				return errPing
			},
			ended: time.Second, left: stopTimeout,
		},
		"a signal a later hook doesn't hear": {
			signal: time.Second, later: ignoring(5*time.Second, nil),
			ended: 5 * time.Second, left: stopTimeout - 4*time.Second,
		},
		"the start timeout a later hook doesn't hear": {
			later: ignoring(startTimeout+5*time.Second, nil),
			ended: startTimeout + 5*time.Second, left: stopTimeout - 5*time.Second, want: context.DeadlineExceeded,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.WithValue(t.Context(), ctxKey{}, "value"))
				defer cancel()

				if tt.signal > 0 {
					time.AfterFunc(tt.signal, cancel)
				}

				var (
					first stopped
					ran   bool
				)

				began := time.Now()
				err := runContext(ctx, kernelrun.Options{StartTimeout: startTimeout, StopTimeout: stopTimeout},
					hooks(returnNil, first.hook),
					hooks(tt.later, nil),
					kernelrun.WithRunner("api", func(context.Context) error {
						ran = true

						return nil
					}),
				)

				if tt.want == nil {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, tt.want)
					require.ErrorContains(t, err, "starting the app: ")
				}

				assert.False(t, ran, "a runner started")
				assert.Equal(t, 1, first.runs, "what had started is stopped once")
				require.ErrorIs(t, first.outcome, runerr.ErrNotStarted)
				assert.True(t, first.live, "on a context that hasn't ended")
				assert.Equal(t, "value", first.value, "with the caller's values")
				assert.Equal(t, tt.ended, first.at.Sub(began))
				assert.Equal(t, tt.left, first.deadline.Sub(first.at))
			})
		})
	}
}

func TestASignalAsTheLastHookSucceedsStopsItToo(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		var first, last stopped

		err := runContext(ctx, kernelrun.Options{},
			hooks(returnNil, first.hook),
			hooks(func(context.Context) error {
				cancel()

				return nil
			}, last.hook),
			kernelrun.WithOneShot("import", returnNil),
		)

		require.ErrorIs(t, err, kernelrun.ErrInterrupted)
		require.EqualError(t, err, "starting the app: interrupted (context canceled)")

		for _, s := range []stopped{first, last} {
			assert.Equal(t, 1, s.runs)
			assert.ErrorIs(t, s.outcome, runerr.ErrNotStarted)
		}
	})
}

func TestAStartHookThatNeverReturnsIsLeftAtTheStopTimeout(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		err := run(t, kernelrun.Options{StartTimeout: 10 * time.Second, StopTimeout: 20 * time.Second},
			hooks(ignoring(time.Hour, nil), nil),
			kernelrun.WithRunner("api", returnNil),
		)

		require.EqualError(t, err, "starting the app: context deadline exceeded")
		assert.Equal(t, 30*time.Second, time.Since(began))

		time.Sleep(time.Hour) // The bubble can't end before the hook does.
	})
}

func TestARollbackPastTheStopTimeoutStillReportsTheFailure(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var first stopped

		began := time.Now()
		err := run(t, kernelrun.Options{StopTimeout: 20 * time.Second},
			hooks(returnNil, first.hook),
			hooks(returnNil, waitDone),
			hooks(ignoring(0, errors.New("ping failed")), nil),
			kernelrun.WithRunner("api", returnNil),
		)

		require.EqualError(t, err, "starting the app: ping failed")
		assert.Equal(t, 20*time.Second, time.Since(began))

		synctest.Wait()
		assert.Zero(t, first.runs, "no time was left for it, as in a stop")
	})
}

func TestASignalDuringARollbackKeepsTheFailure(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		stop error
		want string
	}{
		"a stop hook that succeeds": {want: "starting the app: ping failed"},
		// As one that cancels a loop of its own and returns what the loop did.
		"a stop hook that returns context.Canceled": {
			stop: context.Canceled, want: "starting the app: ping failed; context canceled",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			err := runContext(ctx, kernelrun.Options{},
				hooks(returnNil, func(ctx context.Context) error {
					cancel()

					return errors.Join(ctx.Err(), tt.stop)
				}),
				hooks(ignoring(0, errors.New("ping failed")), nil),
				kernelrun.WithOneShot("import", returnNil),
			)

			require.EqualError(t, err, tt.want)
			assert.NotErrorIs(t, err, kernelrun.ErrInterrupted)
		})
	}
}

func TestAStartThatEndsStopsHooksHoweverRegistered(t *testing.T) {
	t.Parallel()

	type module struct{}

	for name, register := range map[string]func(s *stopped) fx.Option{
		"by a nested module's constructor": func(s *stopped) fx.Option {
			return fx.Module("outer", fx.Module("inner",
				fx.Provide(fx.Private, func(lc fx.Lifecycle) module {
					lc.Append(fx.StartStopHook(returnNil, s.hook))

					return module{}
				}),
				fx.Invoke(func(module) {}),
			))
		},
		"by an annotation": func(s *stopped) fx.Option {
			return fx.Module("outer",
				fx.Provide(fx.Annotate(func() module { return module{} }, fx.OnStart(returnNil), fx.OnStop(s.hook))),
				fx.Invoke(func(module) {}),
			)
		},
		"without an OnStart hook": func(s *stopped) fx.Option { return hooks(nil, s.hook) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			var s stopped

			err := runContext(ctx, kernelrun.Options{},
				register(&s),
				hooks(func(ctx context.Context) error {
					cancel()

					return waitDone(ctx)
				}, nil),
				kernelrun.WithRunner("api", returnNil),
			)

			require.NoError(t, err)
			assert.Equal(t, 1, s.runs)
			assert.True(t, s.live)
		})
	}
}
