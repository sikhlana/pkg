package schedule_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/kernelrun"
	"go.saifmahmud.name/pkg/lock"
	"go.saifmahmud.name/pkg/schedule"
)

func TestNewBuildsAScheduler(t *testing.T) {
	t.Parallel()

	s, err := schedule.New(schedule.Config{}, schedule.Settings{}, schedule.Params{
		Locker: lockerOn(t, &lock.Local{}),
		Jobs: []schedule.Job{
			schedule.NewJob("purge", "*/5 * * * *", noop, schedule.WithTimezone("Europe/London")),
			schedule.NewSourceJob("digests", &fakeSource{}, schedule.AllowOverlap()),
		},
	})

	require.NoError(t, err)
	assert.NotNil(t, s)
	assert.NotPanics(t, s.Refresh, "a refresh without the runner does nothing")
}

func TestNewReportsEveryProblem(t *testing.T) {
	t.Parallel()

	_, err := schedule.New(schedule.Config{}, schedule.Settings{RefreshInterval: -time.Second}, schedule.Params{
		Locker: lockerOn(t, &lock.Local{}),
		Jobs: []schedule.Job{
			schedule.NewJob("Purge", "@hourly", noop),
			schedule.NewJob(strings.Repeat("a", 65), "@hourly", noop),
			schedule.NewJob("reap", "0 0 30 2 *", noop),
			schedule.NewJob("warm", "@hourly", noop),
			schedule.NewSourceJob("warm", &fakeSource{}),
			schedule.NewSourceJob("warm", &fakeSource{}),
			schedule.NewJob("idle", "@hourly", nil),
			schedule.NewSourceJob("empty", nil),
		},
	})

	require.ErrorIs(t, err, schedule.ErrInvalidName)
	require.ErrorIs(t, err, schedule.ErrInvalidSchedule)
	require.ErrorIs(t, err, schedule.ErrDuplicateJob)
	require.ErrorIs(t, err, schedule.ErrNothingToRun)

	require.ErrorContains(t, err, "Settings.RefreshInterval")
	require.ErrorContains(t, err, `"Purge"`)
	require.ErrorContains(t, err, "longer than 64 bytes")
	require.ErrorContains(t, err, "checking job reap")
	require.ErrorContains(t, err, "checking job idle: nothing to run")
	require.ErrorContains(t, err, "checking source empty: nothing to run")

	assert.Equal(t, 1, strings.Count(err.Error(), `duplicate job name: "warm"`),
		"a name given three times is reported once")
}

func TestNothingToRunFailsStartup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opt  fx.Option
		job  string
	}{
		{
			name: "a ProvideSource constructor returning nil",
			opt:  schedule.ProvideSource("digests", func() schedule.Source { return nil }),
			job:  "checking source digests",
		},
		{
			name: "a ProvideJob constructor returning nil",
			opt:  schedule.ProvideJob("purge", "@hourly", func() func(context.Context) error { return nil }),
			job:  "checking job purge",
		},
		{
			name: "a source in JobGroup with no Source",
			opt:  direct(schedule.NewSourceJob("digests", nil)),
			job:  "checking source digests",
		},
		{
			name: "a job in JobGroup with no function",
			opt:  direct(schedule.NewJob("purge", "@hourly", nil)),
			job:  "checking job purge",
		},
		{
			name: "a ProvideSource constructor returning a nil pointer",
			opt: schedule.ProvideSource("digests", func() (*fakeSource, error) {
				return nil, nil //nolint:nilnil // A constructor returning nil, nil when a feature is off is the case under test.
			}),
			job: "checking source digests",
		},
		{
			name: "a source in JobGroup whose Source is a nil pointer",
			opt:  direct(schedule.NewSourceJob("digests", (*fakeSource)(nil))),
			job:  "checking source digests",
		},
		{
			name: "a source in JobGroup whose Source is a nil func type",
			opt:  direct(schedule.NewSourceJob("digests", sourceFunc(nil))),
			job:  "checking source digests",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Bounded, so an app that wrongly starts stops rather than running until the test times out.
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()

			err := kernelrun.Run(ctx, kernelrun.Options{}, base(tt.opt), schedule.ProvideRunner())

			require.ErrorIs(t, err, schedule.ErrNothingToRun)
			assert.ErrorContains(t, err, tt.job)
		})
	}
}

func TestASchedulerBuiltByHandServesAndStops(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var job recorder

		src := newSource(entry("tenant-7", fiveMinutes))
		lc := fxtest.NewLifecycle(t)

		l, err := lock.New(lock.Params{Lifecycle: lc, Store: &lock.Local{}})
		require.NoError(t, err)

		s, err := schedule.New(schedule.Config{}, schedule.Settings{}, schedule.Params{
			Locker: l,
			Jobs: []schedule.Job{
				schedule.NewJob("purge", fiveMinutes, job.job(nil)),
				schedule.NewSourceJob("digests", src),
			},
		})
		require.NoError(t, err)

		lc.RequireStart()

		ctx, cancel := context.WithCancel(t.Context())
		served := make(chan error, 1)

		go func() { served <- s.Serve(ctx) }()

		sleepUntil(utc(time.January, 4, 10, 6))
		cancel()

		require.NoError(t, <-served)
		require.NoError(t, s.Stop(t.Context()))
		lc.RequireStop()

		assert.Equal(t, []string{"Jan 4 10:05 UTC"}, job.ticks())
		assert.Equal(t, []string{"Jan 4 10:05 UTC"}, src.runs.ticks())
	})
}

func TestStopKeepsAReserveOfItsDeadline(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		stopCtx  func(ctx context.Context) (context.Context, context.CancelFunc)
		returned time.Duration
	}{
		{
			name: "with a deadline, a second before it",
			stopCtx: func(ctx context.Context) (context.Context, context.CancelFunc) {
				return context.WithTimeout(ctx, 10*time.Second)
			},
			returned: 9 * time.Second,
		},
		{
			name: "with a deadline under a second away, at once",
			stopCtx: func(ctx context.Context) (context.Context, context.CancelFunc) {
				return context.WithTimeout(ctx, 500*time.Millisecond)
			},
		},
		{
			name: "without a deadline, when it ends",
			stopCtx: func(ctx context.Context) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(ctx)

				time.AfterFunc(3*time.Second, cancel)

				return ctx, cancel
			},
			returned: 3 * time.Second,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				sleepUntil(utc(time.January, 4, 10, 4))

				var out capture

				release := make(chan struct{})

				s, err := schedule.New(schedule.Config{}, schedule.Settings{}, schedule.Params{
					Locker: lockerOn(t, &lock.Local{}),
					Jobs: []schedule.Job{schedule.NewJob("purge", fiveMinutes, func(context.Context) error {
						<-release // ignores cancellation

						return nil
					})},
					Logger: slog.New(&out),
				})
				require.NoError(t, err)

				ctx, cancel := context.WithCancel(t.Context())
				served := make(chan error, 1)

				go func() { served <- s.Serve(ctx) }()

				sleepUntil(utc(time.January, 4, 10, 5).Add(30 * time.Second))
				cancel()
				require.NoError(t, <-served)

				stopCtx, stopCancel := tt.stopCtx(t.Context())
				defer stopCancel()

				begun := time.Now()

				require.NoError(t, s.Stop(stopCtx))
				assert.Equal(t, tt.returned, time.Since(begun))

				abandoned := out.with("abandoning schedule runs and reads still in flight")

				require.Len(t, abandoned, 1)
				assert.Equal(t, "1", abandoned[0].attrs["runs"])
				assert.Equal(t, "0", abandoned[0].attrs["reads"])

				close(release)
				require.NoError(t, s.Stop(t.Context()), "the abandoned run finishes once released")
			})
		})
	}
}

func TestServeReturnsDespiteAReadIgnoringItsContext(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 4))

		var out capture

		src := newSource(entry("tenant-7", fiveMinutes))
		release := src.block(t) // Entries waits, ignoring its context

		s, err := schedule.New(schedule.Config{}, schedule.Settings{}, schedule.Params{
			Locker: lockerOn(t, &lock.Local{}),
			Jobs:   []schedule.Job{schedule.NewSourceJob("digests", src)},
			Logger: slog.New(&out),
		})
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(t.Context())
		served := make(chan error, 1)

		go func() { served <- s.Serve(ctx) }()

		synctest.Wait()
		require.Len(t, src.readTimes(), 1, "the read has started")
		cancel()
		synctest.Wait()

		select {
		case serveErr := <-served:
			require.NoError(t, serveErr)
		default:
			require.Fail(t, "Serve is still waiting for the read")
		}

		stopCtx, stopCancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer stopCancel()

		begun := time.Now()

		require.NoError(t, s.Stop(stopCtx))
		assert.Equal(t, 9*time.Second, time.Since(begun), "Stop waits for the read, keeping its reserve")

		abandoned := out.with("abandoning schedule runs and reads still in flight")

		require.Len(t, abandoned, 1)
		assert.Equal(t, "0", abandoned[0].attrs["runs"])
		assert.Equal(t, "1", abandoned[0].attrs["reads"])

		release()
		require.NoError(t, s.Stop(t.Context()), "the read ends once its source returns")
		assert.Empty(t, src.runs.ticks(), "a read finishing after the stop isn't applied")
	})
}

func TestStopWithAnEndedContextAndNoRunsDoesntWarn(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var out capture

		s, err := schedule.New(schedule.Config{}, schedule.Settings{}, schedule.Params{
			Locker: lockerOn(t, &lock.Local{}),
			Jobs:   []schedule.Job{schedule.NewJob("purge", fiveMinutes, noop)},
			Logger: slog.New(&out),
		})
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		for range 100 {
			require.NoError(t, s.Stop(ctx))
		}

		assert.Empty(t, out.with("abandoning schedule runs and reads still in flight"))
	})
}

// sourceFunc is a Source of a func type, whose nil value is a typed nil inside a non-nil Source.
type sourceFunc func(ctx context.Context) ([]schedule.Entry, error)

// Entries calls f.
func (f sourceFunc) Entries(ctx context.Context) ([]schedule.Entry, error) {
	return f(ctx)
}

// Run does nothing.
func (sourceFunc) Run(context.Context, string) error {
	return nil
}
