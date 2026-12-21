package schedule_test

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"go.saifmahmud.name/pkg/lock"
	"go.saifmahmud.name/pkg/schedule"
	"go.saifmahmud.name/pkg/testing/locktest"
)

// errDown is the failure tests make a job or the lock store return.
var errDown = errors.New("down")

func TestALateRunReadsItsScheduledTick(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		london := zone(t, "Europe/London")

		sleepUntil(time.Date(2027, 6, 1, 9, 58, 0, 0, london))

		var rec recorder

		r := newReplica(t, &lock.Local{},
			provide("digest", "0 10 * * *", rec.job(nil), schedule.WithTimezone("Europe/London")))

		schedule.SetBeforeFire(r.Scheduler, func() { time.Sleep(40 * time.Second) })
		r.run()

		sleepUntil(time.Date(2027, 6, 1, 10, 5, 0, 0, london))
		r.stop()

		runs := rec.records()

		require.Len(t, runs, 1)
		assert.Equal(t, time.Date(2027, 6, 1, 10, 0, 40, 0, london).UTC(), runs[0].at, "the run started late")
		assert.Equal(t, "10:00:00 BST", runs[0].tick.Format("15:04:05 MST"), "the tick is the scheduled time")
		assert.Equal(t, london.String(), runs[0].tick.Location().String(), "the tick is in the job's timezone")
	})
}

func TestNoTickOutsideARun(t *testing.T) {
	t.Parallel()

	_, ok := schedule.TickFrom(t.Context())

	assert.False(t, ok)
}

func TestATickIsSkippedWhileTheJobStillRuns(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		opts       []schedule.JobOption
		want       []string
		overlapped int64
	}{
		{
			name:       "a slow job skips its next tick",
			want:       []string{"Jan 4 10:05 UTC", "Jan 4 10:15 UTC", "Jan 4 10:20 UTC"},
			overlapped: 1,
		},
		{
			name: "a job that allows overlap runs anyway",
			opts: []schedule.JobOption{schedule.AllowOverlap()},
			want: []string{"Jan 4 10:05 UTC", "Jan 4 10:10 UTC", "Jan 4 10:15 UTC", "Jan 4 10:20 UTC"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				sleepUntil(utc(time.January, 4, 10, 2))

				var (
					rec  recorder
					slow atomic.Bool
					out  logs
				)

				tel := newTelemetry(t)
				job := rec.job(func(context.Context) error {
					if slow.CompareAndSwap(false, true) {
						time.Sleep(7 * time.Minute)
					}

					return nil
				})
				r := start(t, &lock.Local{}, provide("purge", fiveMinutes, job, tt.opts...), tel.option(), out.option())

				sleepUntil(utc(time.January, 4, 10, 21))
				r.stop()

				assert.Equal(t, tt.want, rec.ticks())
				assert.Equal(t, tt.overlapped, tel.runs(t)["purge/overlapped"])

				if tt.overlapped > 0 {
					assert.Contains(t, out.String(), `level=WARN msg="schedule tick skipped: still running" job=purge`)
				}
			})
		})
	}
}

func TestADeadReplicaDoesntBlockLaterTicks(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 4).Add(30 * time.Second))

		store := &lock.Local{}

		// A replica that took the run lock and died: nothing refreshes its lease.
		ok, err := lockerOn(t, store).Lock("schedule:run:purge", time.Minute).TryAcquire(t.Context())
		require.NoError(t, err)
		require.True(t, ok)

		var rec recorder

		tel := newTelemetry(t)
		r := start(t, store, provide("purge", fiveMinutes, rec.job(nil)), tel.option())

		sleepUntil(utc(time.January, 4, 10, 11))
		r.stop()

		assert.Equal(t, []string{"Jan 4 10:10 UTC"}, rec.ticks(), "the first tick a minute after the crash runs")
		assert.Equal(t, int64(1), tel.runs(t)["purge/overlapped"], "the tick within the minute is skipped")
	})
}

func TestALostLeaseCancelsTheRun(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 4))

		fake := locktest.New(t)
		causes := make(chan error, 1)
		tel := newTelemetry(t)
		r := start(t, fake, provide("purge", fiveMinutes, func(ctx context.Context) error {
			<-ctx.Done()

			causes <- context.Cause(ctx)

			return ctx.Err()
		}), tel.option())

		sleepUntil(utc(time.January, 4, 10, 5).Add(10 * time.Second))
		fake.Fail(errDown)
		sleepUntil(utc(time.January, 4, 10, 6))
		fake.Fail(nil)

		select {
		case cause := <-causes:
			require.ErrorIs(t, cause, lock.ErrLeaseLost)
		default:
			require.Fail(t, "the run's context wasn't cancelled")
		}

		r.stop()

		assert.Equal(t, int64(1), tel.runs(t)["purge/failed"])
	})
}

func TestAFailedRunDoesntStopTheJob(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		fail    func() error
		opts    []schedule.JobOption
		outcome string
		logged  []string
	}{
		{
			name:    "a failing job runs again",
			fail:    func() error { return errDown },
			outcome: "failed",
			logged:  []string{`level=ERROR msg="schedule run failed" job=purge`, "error=down"},
		},
		{
			name:    "a panicking job runs again",
			fail:    func() error { panic("boom") },
			outcome: "panicked",
			logged:  []string{`level=ERROR msg="schedule run panicked" job=purge`, `error="panicked: boom"`, "stack="},
		},
		{
			name:    "a panicking job that allows overlap runs again",
			fail:    func() error { panic("boom") },
			opts:    []schedule.JobOption{schedule.AllowOverlap()},
			outcome: "panicked",
			logged:  []string{`level=ERROR msg="schedule run panicked" job=purge`, `error="panicked: boom"`, "stack="},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				sleepUntil(utc(time.January, 4, 10, 2))

				var (
					rec    recorder
					failed atomic.Bool
					out    logs
				)

				tel := newTelemetry(t)
				job := rec.job(func(context.Context) error {
					if failed.CompareAndSwap(false, true) {
						return tt.fail()
					}

					return nil
				})
				r := start(t, &lock.Local{}, provide("purge", fiveMinutes, job, tt.opts...), tel.option(), out.option())

				sleepUntil(utc(time.January, 4, 10, 11))
				r.stop()

				assert.Equal(t, []string{"Jan 4 10:05 UTC", "Jan 4 10:10 UTC"}, rec.ticks())
				assert.Equal(t, map[string]int64{"purge/" + tt.outcome: 1, "purge/succeeded": 1}, tel.runs(t))

				for _, want := range tt.logged {
					assert.Contains(t, out.String(), want)
				}
			})
		})
	}
}

func TestALockStoreFailureSkipsTheTick(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var (
			rec recorder
			out logs
		)

		fake := locktest.New(t)
		tel := newTelemetry(t)
		r := start(t, fake, provide("purge", fiveMinutes, rec.job(nil)), tel.option(), out.option())

		fake.Fail(errDown)
		sleepUntil(utc(time.January, 4, 10, 6))
		fake.Fail(nil)
		sleepUntil(utc(time.January, 4, 10, 11))
		r.stop()

		assert.Equal(t, []string{"Jan 4 10:10 UTC"}, rec.ticks(), "the tick the store failed doesn't run")
		assert.Equal(t, map[string]int64{"purge/lock_failed": 1, "purge/succeeded": 1}, tel.runs(t))
		assert.Contains(t, out.String(), `level=ERROR msg="schedule tick skipped: lock store failed" job=purge`)
	})
}

func TestARunCutOffByTheStopIsntAFailure(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		opts []schedule.JobOption
	}{
		{name: "under the run lock"},
		{name: "allowing overlap", opts: []schedule.JobOption{schedule.AllowOverlap()}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				sleepUntil(utc(time.January, 4, 10, 4))

				var out capture

				tel := newTelemetry(t)
				r := start(t, &lock.Local{}, provide("purge", fiveMinutes, func(ctx context.Context) error {
					<-ctx.Done()

					return ctx.Err()
				}, tt.opts...), tel.option(), out.option())

				sleepUntil(utc(time.January, 4, 10, 5).Add(30 * time.Second))
				r.stop()

				assert.Equal(t, map[string]int64{"purge/stopped": 1}, tel.runs(t))
				assert.Empty(t, out.with("schedule run failed"))

				stopped := out.with("schedule run stopped")

				require.Len(t, stopped, 1)
				assert.Equal(t, slog.LevelInfo, stopped[0].level)
				require.ErrorIs(t, stopped[0].err, context.Canceled)

				spans := tel.runSpans()

				require.Len(t, spans, 1)
				assert.Equal(t, "stopped", spanAttr(spans[0], "schedule.outcome"))
				assert.Equal(t, codes.Unset, spans[0].Status().Code, "a stopped run's span isn't marked failed")

				duration, ok := tel.metrics(t)["schedule.run.duration"].(metricdata.Histogram[float64])

				require.True(t, ok, "the stopped run's duration is recorded")
				assert.Equal(t, "stopped", attr(duration.DataPoints[0].Attributes, "schedule.outcome"))
			})
		})
	}
}

func TestATickTheStopCutsOffDoesntLogALockFailure(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		prefix string
	}{
		{name: "while claiming the tick", prefix: "schedule:tick:"},
		{name: "while taking the run lock", prefix: "schedule:run:"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				sleepUntil(utc(time.January, 4, 10, 4))

				var (
					rec recorder
					out capture
				)

				tel := newTelemetry(t)
				r := start(t, &hookedStore{waitAcquire: tt.prefix},
					provide("purge", fiveMinutes, rec.job(nil)), tel.option(), out.option())

				sleepUntil(utc(time.January, 4, 10, 5).Add(30 * time.Second))
				r.stop()

				assert.Empty(t, rec.ticks(), "the tick didn't run")
				assert.Equal(t, map[string]int64{"purge/stopped": 1}, tel.runs(t))
				assert.Empty(t, out.with("schedule tick skipped: lock store failed"))
				assert.Len(t, out.with("schedule run stopped"), 1)

				_, ok := tel.metrics(t)["schedule.run.duration"]

				assert.False(t, ok, "no duration for a run whose function never started")
			})
		})
	}
}

func TestAFailedReleaseLeavesTheRunSucceeded(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 4))

		var (
			rec recorder
			out capture
		)

		tel := newTelemetry(t)
		r := start(t, &hookedStore{failRelease: "schedule:run:"},
			provide("purge", fiveMinutes, rec.job(nil)), tel.option(), out.option())

		sleepUntil(utc(time.January, 4, 10, 6))
		r.stop()

		assert.Equal(t, []string{"Jan 4 10:05 UTC"}, rec.ticks())
		require.NotEmpty(t, out.with("releasing lock"), "lock logged the failed release")
		assert.Equal(t, map[string]int64{"purge/succeeded": 1}, tel.runs(t))
		assert.Empty(t, out.with("schedule run failed"))
	})
}

func TestAClaimThatHasntLandedByTheFollowingTickDoesntRun(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 4))

		var (
			rec recorder
			out capture
		)

		// A claim stuck in a partition, which a single-node Redis bounds only by the context's deadline.
		tel := newTelemetry(t)
		r := start(t, &hookedStore{waitAcquire: "schedule:tick:"},
			provide("purge", fiveMinutes, rec.job(nil)), tel.option(), out.option())

		sleepUntil(utc(time.January, 4, 10, 10).Add(30 * time.Second))

		assert.Empty(t, rec.ticks(), "the stale claim doesn't run its tick")
		assert.Equal(t, map[string]int64{"purge/late": 1}, tel.runs(t), "a claim the following tick cuts off is late")

		late := out.with("schedule tick skipped: started after its following tick")

		require.Len(t, late, 1)
		require.ErrorIs(t, late[0].err, schedule.ErrLate)
		require.ErrorIs(t, late[0].err, context.DeadlineExceeded)

		spans := tel.runSpans()

		require.Len(t, spans, 1)
		assert.Equal(t, "2027-01-04T10:05:00Z", spanAttr(spans[0], "schedule.tick"))
		assert.Equal(
			t,
			utc(time.January, 4, 10, 10),
			spans[0].EndTime().UTC(),
			"the claim gave up at the following tick",
		)

		r.stop()
	})
}

func TestAJobThatExitsWithoutReturningFails(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		opts []schedule.JobOption
	}{
		{name: "under the run lock"},
		{name: "allowing overlap", opts: []schedule.JobOption{schedule.AllowOverlap()}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				sleepUntil(utc(time.January, 4, 10, 2))

				var (
					rec    recorder
					exited atomic.Bool
					out    capture
				)

				tel := newTelemetry(t)
				job := rec.job(func(context.Context) error {
					if exited.CompareAndSwap(false, true) {
						runtime.Goexit() // as t.FailNow in a job does
					}

					return nil
				})
				r := start(t, &lock.Local{}, provide("purge", fiveMinutes, job, tt.opts...), tel.option(), out.option())

				sleepUntil(utc(time.January, 4, 10, 11))
				r.stop()

				assert.Equal(t, []string{"Jan 4 10:05 UTC", "Jan 4 10:10 UTC"}, rec.ticks(), "the job runs again")
				assert.Equal(t, map[string]int64{"purge/failed": 1, "purge/succeeded": 1}, tel.runs(t))

				failed := out.with("schedule run failed")

				require.Len(t, failed, 1)
				require.ErrorIs(t, failed[0].err, schedule.ErrExited)

				var outcomes []string

				for _, span := range tel.runSpans() {
					outcomes = append(outcomes, spanAttr(span, "schedule.outcome"))
				}

				assert.Equal(t, []string{"failed", "succeeded"}, outcomes)
			})
		})
	}
}

func TestAClaimCutOffByItsFollowingTickIsLate(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var (
			b   recorder
			out capture
		)

		// a holds the only slot until half a second before b's following tick, and b's claim takes a second.
		store := &hookedStore{slowAcquire: "schedule:tick:b:", slowFor: time.Second}
		tel := newTelemetry(t)
		r := start(t, store, concurrency(1), tel.option(), out.option(),
			provide("a", "4 * * * *", func(context.Context) error {
				time.Sleep(5*time.Minute + 59*time.Second + 500*time.Millisecond)

				return nil
			}),
			provide("b", fiveMinutes, b.job(nil)),
		)

		sleepUntil(utc(time.January, 4, 10, 11))
		r.stop()

		assert.Equal(t, []string{"Jan 4 10:10 UTC"}, b.ticks())
		assert.Equal(t, map[string]int64{"a/succeeded": 1, "b/late": 1, "b/succeeded": 1}, tel.runs(t))
		assert.Empty(t, out.with("schedule tick skipped: lock store failed"), "a healthy store isn't blamed")

		late := out.with("schedule tick skipped: started after its following tick")

		require.Len(t, late, 1)
		require.ErrorIs(t, late[0].err, schedule.ErrLate)
		require.ErrorIs(t, late[0].err, context.DeadlineExceeded)
	})
}

func TestAPanicOutsideTheJobIsLoggedAndCounted(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var (
			rec recorder
			out capture
		)

		tel := newTelemetry(t)
		r := start(t, &hookedStore{panicAcquire: "schedule:tick:"},
			provide("purge", fiveMinutes, rec.job(nil)), tel.option(), out.option())

		sleepUntil(utc(time.January, 4, 10, 6))
		r.stop()

		assert.Empty(t, rec.ticks())
		assert.Equal(t, map[string]int64{"purge/panicked": 1}, tel.runs(t))

		panicked := out.with("schedule run panicked")

		require.Len(t, panicked, 1)
		require.ErrorIs(t, panicked[0].err, schedule.ErrPanicked)
		assert.Contains(t, panicked[0].attrs["stack"], "hookedStore")
	})
}

func TestARunLockTakenAfterTheFollowingTickDoesntRun(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 4))

		var (
			rec recorder
			out capture
		)

		// The store stalls just after the 10:05 claim lands, and recovers after the following tick.
		store := &hookedStore{stallFirst: "schedule:run:", stalled: make(chan struct{})}
		tel := newTelemetry(t)
		r := start(t, store, provide("purge", fiveMinutes, rec.job(nil)), tel.option(), out.option())

		sleepUntil(utc(time.January, 4, 10, 11))
		close(store.stalled)
		synctest.Wait()
		r.stop()

		assert.Equal(t, []string{"Jan 4 10:10 UTC"}, rec.ticks(), "the stale 10:05 tick never runs")
		assert.Equal(t, map[string]int64{"purge/late": 1, "purge/succeeded": 1}, tel.runs(t))
		assert.Empty(t, out.with("schedule tick skipped: lock store failed"))

		late := out.with("schedule tick skipped: started after its following tick")

		require.Len(t, late, 1)
		assert.Equal(t, slog.LevelWarn, late[0].level)
		require.ErrorIs(t, late[0].err, schedule.ErrLate)
		require.ErrorContains(t, late[0].err, "run lock taken after the following tick")
	})
}
