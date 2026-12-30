package schedule_test

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/lock"
	"go.saifmahmud.name/pkg/schedule"
)

// fiveMinutes is a job's cron expression in the loop's tests.
const fiveMinutes = "*/5 * * * *"

// everyTick returns the ticks of a five-minute job from the first to the last, in tickLayout.
func everyTick(first, last time.Time) []string {
	return ticksEvery(5*time.Minute, first, last)
}

// everyMinute returns the ticks of a minutely job from the first to the last, in tickLayout.
func everyMinute(first, last time.Time) []string {
	return ticksEvery(time.Minute, first, last)
}

// ticksEvery returns the ticks step apart from the first to the last, in tickLayout.
func ticksEvery(step time.Duration, first, last time.Time) []string {
	var ticks []string

	for tick := first; !tick.After(last); tick = tick.Add(step) {
		ticks = append(ticks, tick.Format(tickLayout))
	}

	return ticks
}

// merged returns the ticks the recorders ran, together, sorted.
func merged(recs ...*recorder) []string {
	var all []time.Time

	for _, rec := range recs {
		for _, r := range rec.records() {
			all = append(all, r.tick)
		}
	}

	slices.SortFunc(all, time.Time.Compare)

	ticks := make([]string, 0, len(all))

	for _, tick := range all {
		ticks = append(ticks, tick.Format(tickLayout))
	}

	return ticks
}

func TestJobsRunAtTheTicksTheirCronExpressionMatches(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var rec recorder

		r := start(t, &lock.Local{}, provide("purge", fiveMinutes, rec.job(nil)))

		sleepUntil(utc(time.January, 4, 10, 17))
		r.stop()

		assert.Equal(t, []string{"Jan 4 10:05 UTC", "Jan 4 10:10 UTC", "Jan 4 10:15 UTC"}, rec.ticks())

		for _, run := range rec.records() {
			assert.Equal(t, run.tick.UTC(), run.at, "a run on time starts at its tick")
		}
	})
}

func TestEachTickRunsOnOneReplica(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var a, b recorder

		store := &lock.Local{}
		ra := start(t, store, provide("purge", fiveMinutes, a.job(nil)))
		rb := start(t, store, provide("purge", fiveMinutes, b.job(nil)))

		sleepUntil(utc(time.January, 4, 11, 2))
		ra.stop()
		rb.stop()

		assert.Equal(t, everyTick(utc(time.January, 4, 10, 5), utc(time.January, 4, 11, 0)), merged(&a, &b))
	})
}

func TestALateReplicaSkipsATickThatAlreadyRan(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var a, b recorder

		store := &lock.Local{}
		tel := newTelemetry(t)

		start(t, store, provide("purge", fiveMinutes, a.job(nil)))

		late := newReplica(t, store, provide("purge", fiveMinutes, b.job(nil)), tel.option())
		release := hold(t, late.Scheduler)

		late.run()

		sleepUntil(utc(time.January, 4, 10, 5).Add(30 * time.Second))
		require.Equal(t, []string{"Jan 4 10:05 UTC"}, a.ticks(), "the first replica ran the tick to completion")

		release()
		synctest.Wait()

		assert.Empty(t, b.ticks(), "the late replica doesn't run the tick")

		spans := tel.runSpans()

		require.Len(t, spans, 1, "the late replica reached the tick")
		assert.Equal(t, "claimed_elsewhere", spanAttr(spans[0], "schedule.outcome"))
		assert.Equal(t, "2027-01-04T10:05:00Z", spanAttr(spans[0], "schedule.tick"))
	})
}

func TestAReplicaWakingHoursLateDoesntRerunAnOldTick(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var a, b recorder

		store := &lock.Local{}

		start(t, store, provide("purge", fiveMinutes, a.job(nil)))

		late := newReplica(t, store, provide("purge", fiveMinutes, b.job(nil)))
		release := hold(t, late.Scheduler)

		late.run()

		sleepUntil(utc(time.January, 4, 13, 5).Add(30 * time.Second))
		require.Equal(t, everyTick(utc(time.January, 4, 10, 5), utc(time.January, 4, 13, 5)), a.ticks())

		release()
		sleepUntil(utc(time.January, 4, 13, 32))

		assert.Equal(t, everyTick(utc(time.January, 4, 10, 5), utc(time.January, 4, 13, 30)), merged(&a, &b),
			"every tick ran once between the replicas")

		for _, run := range b.records() {
			assert.True(t, run.tick.After(utc(time.January, 4, 13, 5)), "the resumed replica ran %s", run.tick)
		}
	})
}

func TestAReplicaWhoseClockRunsBehindSkipsTheTick(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var a, b recorder

		store := &lock.Local{}
		tel := newTelemetry(t)

		// Every minute, so the claim outlives the skew only by its margin past the following tick. The first replica
		// starts two minutes earlier, so every tick the second reaches is one the first had.
		start(t, store, provide("purge", "* * * * *", a.job(nil)))
		sleepUntil(utc(time.January, 4, 10, 4))

		behind := newReplica(t, store, provide("purge", "* * * * *", b.job(nil)), tel.option())

		schedule.SetNow(behind.Scheduler, func() time.Time { return time.Now().Add(-2 * time.Minute) })
		behind.run()

		sleepUntil(utc(time.January, 4, 10, 7).Add(30 * time.Second))

		assert.Equal(t, everyMinute(utc(time.January, 4, 10, 3), utc(time.January, 4, 10, 7)), a.ticks())
		assert.Empty(t, b.ticks(), "the replica running behind runs no tick")

		spans := tel.runSpans()

		require.Len(t, spans, 3, "the replica running behind reached 10:03, 10:04 and 10:05")

		for i, span := range spans {
			assert.Equal(t, "claimed_elsewhere", spanAttr(span, "schedule.outcome"))
			assert.Equal(t, utc(time.January, 4, 10, 3+i).Format(time.RFC3339), spanAttr(span, "schedule.tick"))
			assert.Equal(
				t,
				utc(time.January, 4, 10, 5+i),
				span.StartTime().UTC(),
				"it reaches the tick two minutes later",
			)
		}
	})
}

func TestAZoneChangeLandingOnTheSameInstantRunsTheTickOnce(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 9, 30))

		var a, b recorder

		store := &lock.Local{}

		// A deploy moves the job from UTC to Europe/London, the same offset in January: the old replica still runs it
		// in UTC, and the new one, its timer a little late, in London.
		start(t, store, provide("digest", "0 10 * * *", a.job(nil)))

		moved := newReplica(
			t,
			store,
			provide("digest", "0 10 * * *", b.job(nil), schedule.WithTimezone("Europe/London")),
		)
		release := hold(t, moved.Scheduler)

		moved.run()

		sleepUntil(utc(time.January, 4, 10, 0).Add(30 * time.Second))
		require.Equal(t, []string{"Jan 4 10:00 UTC"}, a.ticks())

		release()
		synctest.Wait()

		assert.Empty(t, b.ticks(), "the same instant isn't run again under the new zone")
	})
}

func TestTheLoopWakesAtLeastOnceAMinute(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var (
			rec   recorder
			wakes atomic.Int32
		)

		// The next tick is a day away, but a timer counts monotonic time, which stops while a host is suspended, so
		// the loop re-reads the clock at least once a minute.
		r := newReplica(t, &lock.Local{}, provide("digest", "0 10 * * *", rec.job(nil)))

		schedule.SetBeforeFire(r.Scheduler, func() { wakes.Add(1) })
		r.run()

		sleepUntil(utc(time.January, 4, 10, 12).Add(30 * time.Second))
		r.stop()

		assert.Equal(t, int32(10), wakes.Load(), "a wake each minute from 10:03 to 10:12")
		assert.Empty(t, rec.ticks(), "nothing fires early")
	})
}

func TestTicksBeforeStartDontRun(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 7))

		var rec recorder

		r := start(t, &lock.Local{}, provide("purge", fiveMinutes, rec.job(nil)))

		sleepUntil(utc(time.January, 4, 10, 12))
		r.stop()

		assert.Equal(t, []string{"Jan 4 10:10 UTC"}, rec.ticks())
	})
}

func TestALongPauseRunsOnce(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var rec recorder

		r := newReplica(t, &lock.Local{}, provide("purge", fiveMinutes, rec.job(nil)))
		release := hold(t, r.Scheduler)

		r.run()

		sleepUntil(utc(time.January, 4, 10, 16))
		release()
		sleepUntil(utc(time.January, 4, 10, 22))
		r.stop()

		assert.Equal(t, []string{"Jan 4 10:15 UTC", "Jan 4 10:20 UTC"}, rec.ticks(),
			"the pause runs the latest of its three ticks, then the next")
		assert.Equal(t, utc(time.January, 4, 10, 16), rec.records()[0].at)
	})
}

func TestAClockTimeRunsAtMostOnce(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		cron     string
		zone     string
		from, to time.Time
		want     []string
	}{
		{
			name: "a repeated clock time runs once",
			cron: "30 1 * * *",
			from: utc(time.October, 30, 22, 0),
			to:   utc(time.November, 1, 3, 0),
			want: []string{"Oct 31 01:30 BST", "Nov 1 01:30 GMT"},
		},
		{
			name: "an hourly job skips the repeated hour",
			cron: "0 * * * *",
			from: utc(time.October, 30, 23, 30),
			to:   utc(time.October, 31, 3, 30),
			want: []string{"Oct 31 01:00 BST", "Oct 31 02:00 GMT", "Oct 31 03:00 GMT"},
		},
		{
			name: "a job more frequent than hourly skips the whole repeated hour",
			cron: "*/15 * * * *",
			from: utc(time.October, 30, 23, 50),
			to:   utc(time.October, 31, 2, 20),
			want: []string{
				"Oct 31 01:00 BST", "Oct 31 01:15 BST", "Oct 31 01:30 BST", "Oct 31 01:45 BST",
				"Oct 31 02:00 GMT", "Oct 31 02:15 GMT",
			},
		},
		{
			// Troll falls back two hours, from +02 to +00, so 01:00 and 02:00 both come round again.
			name: "an hourly job skips a repeated two hours",
			cron: "0 * * * *",
			zone: "Antarctica/Troll",
			from: utc(time.October, 30, 22, 30),
			to:   utc(time.October, 31, 3, 30),
			want: []string{"Oct 31 01:00 +02", "Oct 31 02:00 +02", "Oct 31 03:00 +00"},
		},
		{
			// Lord Howe falls back half an hour, from +11 to +1030, so 01:30 and 01:45 come round again.
			name: "a job skips a repeated half hour",
			cron: "*/15 * * * *",
			zone: "Australia/Lord_Howe",
			from: utc(time.April, 3, 14, 20),
			to:   utc(time.April, 3, 15, 50),
			want: []string{
				"Apr 4 01:30 +11", "Apr 4 01:45 +11", "Apr 4 02:00 +1030", "Apr 4 02:15 +1030",
			},
		},
		{
			name: "a clock time daylight saving skips waits for the next day",
			cron: "30 1 * * *",
			from: utc(time.March, 27, 22, 0),
			to:   utc(time.March, 29, 3, 0),
			want: []string{"Mar 29 01:30 BST"},
		},
		{
			// Cairo's clocks go from 00:00 to 01:00.
			name: "a skipped midnight waits for the next day",
			cron: "0 0 * * *",
			zone: "Africa/Cairo",
			from: utc(time.April, 28, 12, 0),
			to:   utc(time.May, 1, 12, 0),
			want: []string{"Apr 29 00:00 EET", "May 1 00:00 EEST"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				sleepUntil(tt.from)

				var rec recorder

				r := start(t, &lock.Local{},
					provide("digest", tt.cron, rec.job(nil), schedule.WithTimezone(cmp.Or(tt.zone, "Europe/London"))))

				sleepUntil(tt.to)
				r.stop()

				assert.Equal(t, tt.want, rec.ticks())
			})
		})
	}
}

// TestADaysJobKeepsItsDaysWhenMidnightIsSkipped runs a 09:00 job on some days of the week or month from the day before
// a zone's clocks go forward at midnight. Go reads the missing midnight as 01:00 that day in Cairo and Beirut, and as
// 23:00 the day before in Santiago.
func TestADaysJobKeepsItsDaysWhenMidnightIsSkipped(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		cron     string
		zone     string
		from, to time.Time
		want     []string
	}{
		{
			name: "Cairo, the day before",
			cron: "0 9 * * THU",
			zone: "Africa/Cairo",
			from: utc(time.April, 29, 0, 0),
			to:   utc(time.May, 7, 0, 0),
			want: []string{"Apr 29 09:00 EET", "May 6 09:00 EEST"},
		},
		{
			name: "Cairo, the day itself",
			cron: "0 9 * * FRI",
			zone: "Africa/Cairo",
			from: utc(time.April, 29, 0, 0),
			to:   utc(time.May, 8, 0, 0),
			want: []string{"Apr 30 09:00 EEST", "May 7 09:00 EEST"},
		},
		{
			name: "Cairo, by day of the month",
			cron: "0 9 30 * *",
			zone: "Africa/Cairo",
			from: utc(time.April, 29, 0, 0),
			to:   utc(time.May, 31, 0, 0),
			want: []string{"Apr 30 09:00 EEST", "May 30 09:00 EEST"},
		},
		{
			name: "Beirut, the day before",
			cron: "0 9 * * SAT",
			zone: "Asia/Beirut",
			from: utc(time.March, 27, 0, 0),
			to:   utc(time.April, 4, 0, 0),
			want: []string{"Mar 27 09:00 EET", "Apr 3 09:00 EEST"},
		},
		{
			name: "Beirut, the day itself",
			cron: "0 9 * * SUN",
			zone: "Asia/Beirut",
			from: utc(time.March, 27, 0, 0),
			to:   utc(time.April, 5, 0, 0),
			want: []string{"Mar 28 09:00 EEST", "Apr 4 09:00 EEST"},
		},
		{
			name: "Santiago, the day before",
			cron: "0 9 * * SAT",
			zone: "America/Santiago",
			from: utc(time.September, 4, 6, 0),
			to:   utc(time.September, 12, 0, 0),
			want: []string{"Sep 4 09:00 -04", "Sep 11 09:00 -03"},
		},
		{
			name: "Santiago, the day itself",
			cron: "0 9 * * SUN",
			zone: "America/Santiago",
			from: utc(time.September, 4, 6, 0),
			to:   utc(time.September, 13, 0, 0),
			want: []string{"Sep 5 09:00 -03", "Sep 12 09:00 -03"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				sleepUntil(tt.from)

				var rec recorder

				r := start(t, &lock.Local{}, provide("digest", tt.cron, rec.job(nil), schedule.WithTimezone(tt.zone)))

				sleepUntil(tt.to)
				r.stop()

				assert.Equal(t, tt.want, rec.ticks())
			})
		})
	}
}

// TestAnEmptyTimezoneIsUTCOnAnyHost reassigns time.Local, so it doesn't run in parallel.
func TestAnEmptyTimezoneIsUTCOnAnyHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		setLocal(t, "America/New_York")
		sleepUntil(utc(time.June, 1, 0, 0))

		var rec recorder

		r := start(t, &lock.Local{}, provide("digest", "0 9 * * *", rec.job(nil)))

		sleepUntil(utc(time.June, 2, 0, 0))
		r.stop()

		assert.Equal(t, []string{"Jun 1 09:00 UTC"}, rec.ticks())
	})
}

// TestChangingTheLocalZoneAfterRegisteringChangesNothing reassigns time.Local, so it doesn't run in parallel.
func TestChangingTheLocalZoneAfterRegisteringChangesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.June, 1, 0, 0))

		var rec recorder

		r := newReplica(t, &lock.Local{},
			provide("digest", "0 9 * * *", rec.job(nil), schedule.WithTimezone("Europe/Paris")))

		setLocal(t, "America/New_York")
		r.run()

		sleepUntil(utc(time.June, 2, 0, 0))
		r.stop()

		assert.Equal(t, []string{"Jun 1 09:00 CEST"}, rec.ticks())
	})
}

func TestRunsAreCappedPerReplica(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var rec recorder

		slow := rec.job(func(context.Context) error {
			time.Sleep(time.Minute)

			return nil
		})
		r := start(t, &lock.Local{}, concurrency(2),
			provide("a", fiveMinutes, slow), provide("b", fiveMinutes, slow), provide("c", fiveMinutes, slow))

		sleepUntil(utc(time.January, 4, 10, 8))
		r.stop()

		var started []time.Time

		for _, run := range rec.records() {
			started = append(started, run.at)
		}

		slices.SortFunc(started, time.Time.Compare)
		assert.Equal(
			t,
			[]time.Time{utc(time.January, 4, 10, 5), utc(time.January, 4, 10, 5), utc(time.January, 4, 10, 6)},
			started,
			"two run at the tick, and the third once one finishes",
		)
	})
}

func TestConcurrencyDefaultsToAHundred(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var rec recorder

		slow := rec.job(func(context.Context) error {
			time.Sleep(time.Minute)

			return nil
		})
		opts := make([]fx.Option, 0, 101)

		for i := range 101 {
			opts = append(opts, provide(fmt.Sprintf("job-%d", i), fiveMinutes, slow))
		}

		r := start(t, &lock.Local{}, opts...)

		sleepUntil(utc(time.January, 4, 10, 8))
		r.stop()

		starts := map[time.Time]int{}

		for _, run := range rec.records() {
			starts[run.at]++
		}

		assert.Equal(t, map[time.Time]int{utc(time.January, 4, 10, 5): 100, utc(time.January, 4, 10, 6): 1}, starts)
	})
}

func TestATickStillWaitingAtItsFollowingTickIsLate(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var (
			a, b recorder
			out  capture
		)

		tel := newTelemetry(t)
		r := start(t, &lock.Local{}, concurrency(1), tel.option(), out.option(),
			// a holds the only slot from 10:04 to 10:11, past b's 10:05 tick and its following one.
			provide("a", "4 * * * *", a.job(func(context.Context) error {
				time.Sleep(7 * time.Minute)

				return nil
			})),
			provide("b", fiveMinutes, b.job(nil)),
		)

		sleepUntil(utc(time.January, 4, 10, 12))
		r.stop()

		assert.Equal(
			t,
			[]string{"Jan 4 10:10 UTC"},
			b.ticks(),
			"the 10:05 tick never runs; 10:10's runs once a slot frees",
		)
		assert.Equal(t, utc(time.January, 4, 10, 11), b.records()[0].at)
		assert.Equal(t, map[string]int64{"a/succeeded": 1, "b/late": 1, "b/succeeded": 1}, tel.runs(t))

		late := out.with("schedule tick skipped: started after its following tick")

		require.Len(t, late, 1)
		assert.Equal(t, slog.LevelWarn, late[0].level)
		assert.Equal(t, "b", late[0].attrs["job"])
		require.ErrorIs(t, late[0].err, schedule.ErrLate)

		for _, span := range tel.runSpans() {
			if spanAttr(span, "schedule.outcome") == "late" {
				assert.Equal(t, codes.Unset, span.Status().Code, "a late tick's span isn't marked failed")
			}
		}
	})
}

func TestTicksWaitingAtTheStopAreStopped(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var (
			b   recorder
			out capture
		)

		tel := newTelemetry(t)
		r := start(t, &lock.Local{}, concurrency(1), tel.option(), out.option(),
			provide("a", "4 * * * *", func(ctx context.Context) error {
				<-ctx.Done()

				return ctx.Err()
			}),
			provide("b", fiveMinutes, b.job(nil)),
		)

		sleepUntil(utc(time.January, 4, 10, 5).Add(30 * time.Second))
		r.stop()

		assert.Equal(t, utc(time.January, 4, 10, 5).Add(30*time.Second), time.Now().UTC(), "the stop didn't wait")
		assert.Empty(t, b.ticks(), "the waiting tick never runs")
		assert.Equal(t, map[string]int64{"a/stopped": 1, "b/stopped": 1}, tel.runs(t))
		assert.Len(t, out.with("schedule run stopped"), 1, "only the run the stop cut off is logged")

		for _, span := range tel.spans.Ended() {
			if span.Name() == "lock.acquire" {
				assert.NotContains(
					t,
					spanAttr(span, "lock.name"),
					"schedule:tick:b:",
					"the waiting tick claims nothing",
				)
			}
		}
	})
}
