package schedule_test

import (
	"context"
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

func TestWithoutTheRunnerNothingRuns(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var (
			rec     recorder
			runners runnersParams
		)

		app := fxtest.New(t,
			base(provide("purge", fiveMinutes, rec.job(nil))),
			fx.Invoke(func(*schedule.Scheduler, runnersParams) {}),
			fx.Populate(&runners),
		)

		app.RequireStart()
		sleepUntil(utc(time.January, 4, 11, 2))
		app.RequireStop()

		assert.Empty(t, runners.Runners)
		assert.Empty(t, rec.ticks())
	})
}

func TestStoppingWaitsForARunToReturn(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 4))

		var rec recorder

		returned := make(chan time.Time, 1)
		r := start(t, &lock.Local{}, provide("purge", "* * * * *", rec.job(func(ctx context.Context) error {
			<-ctx.Done()
			time.Sleep(10 * time.Second)

			returned <- time.Now()

			return nil
		})))

		sleepUntil(utc(time.January, 4, 10, 5).Add(30 * time.Second))
		r.stop()

		stopped := time.Now()

		require.Len(t, returned, 1, "the run returned before the stop completed")
		assert.Equal(t, utc(time.January, 4, 10, 5).Add(40*time.Second), (<-returned).UTC())
		assert.Equal(t, utc(time.January, 4, 10, 5).Add(40*time.Second), stopped.UTC(), "the stop waited for the run")

		sleepUntil(utc(time.January, 4, 10, 10))

		assert.Equal(t, []string{"Jan 4 10:05 UTC"}, rec.ticks(), "no tick starts after the stop began")
	})
}

func TestRunnerUnderKernelrun(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		ran := make(chan time.Time, 1)
		err := kernelrun.Run(t.Context(), kernelrun.Options{},
			base(provide("purge", fiveMinutes, func(ctx context.Context) error {
				tick, _ := schedule.TickFrom(ctx)

				ran <- tick

				return nil
			})),
			schedule.ProvideRunner(),
			kernelrun.ProvideRunner("probe", func() kernelrun.Func {
				return func(ctx context.Context) error {
					select {
					case <-ran:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			}),
		)

		require.NoError(t, err)
		assert.Equal(t, utc(time.January, 4, 10, 5), time.Now().UTC(), "the job ran at its first tick")
	})
}
