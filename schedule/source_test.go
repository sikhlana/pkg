package schedule_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/lock"
	"go.saifmahmud.name/pkg/schedule"
	"go.saifmahmud.name/pkg/testing/locktest"
)

// entryCase is an entry and the sentinel it's refused with, nil when it's accepted.
type entryCase struct {
	name  string
	entry schedule.Entry
	want  error
}

// entryCases are the entries Entry.Validate and a source's reads must agree on.
func entryCases() []entryCase {
	var cases []entryCase

	for _, cron := range []string{"*/5 9-17 * * 1-5", "@hourly", "@daily"} {
		for _, tz := range []string{"UTC", "Europe/London", ""} {
			cases = append(cases, entryCase{
				name:  fmt.Sprintf("accepts %s in %q", cron, tz),
				entry: schedule.Entry{Key: "tenant-7:digest", Cron: cron, Timezone: tz},
			})
		}
	}

	return append(cases,
		entryCase{
			name:  "accepts a 100-byte key of every allowed character",
			entry: schedule.Entry{Key: "aZ09-_.:" + strings.Repeat("k", 92), Cron: "@daily"},
		},
		refused("refuses a malformed expression", "k", "every day at 9", "", schedule.ErrInvalidSchedule),
		refused("refuses @every", "k", "@every 1h", "", schedule.ErrInvalidSchedule),
		refused("refuses a prefix with no fields", "k", "CRON_TZ=Europe/London", "", schedule.ErrInvalidSchedule),
		refused("refuses a prefix before fields", "k", "TZ=UTC 0 * * * *", "", schedule.ErrInvalidSchedule),
		refused("refuses an expression that never fires", "k", "0 0 30 2 *", "", schedule.ErrInvalidSchedule),
		refused("refuses the host's zone", "k", "@daily", "Local", schedule.ErrInvalidSchedule),
		refused("refuses an unknown zone", "k", "@daily", "Mars/Olympus", schedule.ErrInvalidSchedule),
		refused("refuses an empty key", "", "@daily", "", schedule.ErrInvalidEntryKey),
		refused("refuses a 101-byte key", strings.Repeat("k", 101), "@daily", "", schedule.ErrInvalidEntryKey),
		refused("refuses an email address as a key", "user@example.com", "@daily", "", schedule.ErrInvalidEntryKey),
	)
}

// refused returns the case of an entry refused with want.
func refused(name, key, cron, tz string, want error) entryCase {
	return entryCase{name: name, entry: schedule.Entry{Key: key, Cron: cron, Timezone: tz}, want: want}
}

func TestEntryValidate(t *testing.T) {
	t.Parallel()

	for _, c := range entryCases() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			err := c.entry.Validate()

			if c.want == nil {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, c.want)

			for _, other := range []error{schedule.ErrInvalidSchedule, schedule.ErrInvalidEntryKey} {
				if !errors.Is(c.want, other) {
					assert.NotErrorIs(t, err, other)
				}
			}
		})
	}
}

func TestEntryValidateReportsKeyAndSchedule(t *testing.T) {
	t.Parallel()

	err := schedule.Entry{Key: "user@example.com", Cron: "@every 1h"}.Validate()

	require.ErrorIs(t, err, schedule.ErrInvalidEntryKey)
	require.ErrorIs(t, err, schedule.ErrInvalidSchedule)
}

func TestSourcesAreReadAtStartOnAnIntervalAndOnRequest(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		started := utc(time.January, 4, 10, 0).Add(30 * time.Second)

		sleepUntil(started)

		src := newSource()
		r := start(t, &lock.Local{}, source("digests", src))

		synctest.Wait()
		require.Equal(t, []time.Time{started}, src.readTimes(), "read at start")

		sleepUntil(started.Add(75 * time.Second))
		require.Equal(t, []time.Time{started, started.Add(time.Minute)}, src.readTimes(), "read on the interval")

		src.set(entry("tenant-7:digest", "* * * * *"))
		r.Scheduler.Refresh()
		synctest.Wait()

		require.Equal(t, []time.Time{started, started.Add(time.Minute), started.Add(75 * time.Second)}, src.readTimes(),
			"read on request")

		sleepUntil(utc(time.January, 4, 10, 2).Add(30 * time.Second))
		r.stop()

		assert.Equal(t, []string{"Jan 4 10:02 UTC"}, src.runs.ticks(), "the entry runs from its next tick")
	})
}

func TestRequestsDuringAReadLeadToOneMoreRead(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		started := utc(time.January, 4, 10, 0).Add(30 * time.Second)

		sleepUntil(started)

		src := newSource()
		r := start(t, &lock.Local{}, source("digests", src))

		synctest.Wait()

		release := src.block(t)

		r.Scheduler.Refresh()
		synctest.Wait()
		require.Len(t, src.readTimes(), 2, "the requested read has started")

		for range 3 {
			r.Scheduler.Refresh()
		}

		release()
		synctest.Wait()

		assert.Len(t, src.readTimes(), 3, "the requests made during the read lead to one more")

		sleepUntil(started.Add(61 * time.Second))
		r.stop()

		assert.Len(t, src.readTimes(), 4, "then the source is read on the interval")
	})
}

func TestARefreshWithoutTheRunnerDoesNothing(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var s *schedule.Scheduler

		src := newSource(entry("tenant-7:digest", "* * * * *"))
		app := fxtest.New(t, base(source("digests", src)), fx.Populate(&s))

		app.RequireStart()
		s.Refresh()
		synctest.Wait()
		app.RequireStop()

		assert.Empty(t, src.readTimes())
	})
}

func TestEntryChangesTakeEffectFromTheNextTick(t *testing.T) {
	t.Parallel()

	t.Run("a changed entry follows its new schedule", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			sleepUntil(utc(time.January, 4, 9, 30))

			src := newSource(entry("tenant-7", "0 * * * *"))
			r := start(t, &lock.Local{}, source("digests", src))

			sleepUntil(utc(time.January, 4, 10, 30))
			src.set(entry("tenant-7", "0 0 * * *"))
			r.Scheduler.Refresh()
			sleepUntil(utc(time.January, 5, 0, 30))
			r.stop()

			assert.Equal(t, []string{"Jan 4 10:00 UTC", "Jan 5 00:00 UTC"}, src.runs.ticks())
		})
	})

	t.Run("a removed entry stops, its run in flight finishing", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			sleepUntil(utc(time.January, 4, 10, 2))

			finished := make(chan time.Time, 1)
			src := newSource(entry("tenant-7", fiveMinutes))

			src.onRun(func(context.Context, string) error {
				time.Sleep(3 * time.Minute)

				finished <- time.Now().UTC()

				return nil
			})

			r := start(t, &lock.Local{}, source("digests", src))

			sleepUntil(utc(time.January, 4, 10, 6))
			src.set()
			r.Scheduler.Refresh()
			sleepUntil(utc(time.January, 4, 10, 20))
			r.stop()

			assert.Equal(t, []string{"Jan 4 10:05 UTC"}, src.runs.ticks())
			require.Len(t, finished, 1)
			assert.Equal(t, utc(time.January, 4, 10, 8), <-finished, "the run in flight finished")
		})
	})

	t.Run("a new timezone runs a clock time the old one already ran", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			sleepUntil(utc(time.June, 1, 7, 0))

			src := newSource(schedule.Entry{Key: "tenant-7", Cron: "0 9 * * *", Timezone: "Europe/London"})
			r := start(t, &lock.Local{}, source("digests", src))

			sleepUntil(utc(time.June, 1, 8, 30))
			src.set(schedule.Entry{Key: "tenant-7", Cron: "0 9 * * *", Timezone: "America/New_York"})
			r.Scheduler.Refresh()
			sleepUntil(utc(time.June, 1, 14, 0))
			r.stop()

			assert.Equal(t, []string{"Jun 1 09:00 BST", "Jun 1 09:00 EDT"}, src.runs.ticks())
		})
	})
}

func TestAnEntrysTickRunsItsSourceByKey(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		src := newSource(entry("tenant-7:digest", fiveMinutes))
		r := start(t, &lock.Local{}, source("digests", src))

		sleepUntil(utc(time.January, 4, 10, 6))
		r.stop()

		runs := src.runs.records()

		require.Len(t, runs, 1)
		assert.Equal(t, "tenant-7:digest", runs[0].key)
		assert.Equal(t, utc(time.January, 4, 10, 5), runs[0].tick)
	})
}

func TestAnEntryWithoutATimezoneTakesItsSources(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.June, 1, 0, 0))

		src := newSource(entry("tenant-7", "0 9 * * *"))
		r := start(t, &lock.Local{}, source("digests", src, schedule.WithTimezone("Europe/Paris")))

		sleepUntil(utc(time.June, 2, 0, 0))
		r.stop()

		assert.Equal(t, []string{"Jun 1 09:00 CEST"}, src.runs.ticks())
	})
}

func TestInvalidEntriesAreSkipped(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		entries []schedule.Entry
		want    error
		skipped []string
		ran     []string
	}{
		{
			name:    "repeated bad keys are bad keys, not repeats",
			entries: []schedule.Entry{entry("a", fiveMinutes), entry("", fiveMinutes), entry("", "@hourly")},
			want:    schedule.ErrInvalidEntryKey,
			skipped: []string{"", ""},
			ran:     []string{"a"},
		},
		{
			name:    "identical copies of a bad entry are logged once",
			entries: []schedule.Entry{entry("a", fiveMinutes), entry("", fiveMinutes), entry("", fiveMinutes)},
			want:    schedule.ErrInvalidEntryKey,
			skipped: []string{""},
			ran:     []string{"a"},
		},
		{
			name:    "a bad entry doesn't hold up the others",
			entries: []schedule.Entry{entry("a", fiveMinutes), entry("b", "every day at 9"), entry("c", fiveMinutes)},
			want:    schedule.ErrInvalidSchedule,
			skipped: []string{"b"},
			ran:     []string{"a", "c"},
		},
		{
			name:    "a bad key doesn't hold up the others",
			entries: []schedule.Entry{entry("a", fiveMinutes), entry("user@example.com", fiveMinutes)},
			want:    schedule.ErrInvalidEntryKey,
			skipped: []string{"user@example.com"},
			ran:     []string{"a"},
		},
		{
			name:    "a repeated key skips every copy",
			entries: []schedule.Entry{entry("a", fiveMinutes), entry("b", fiveMinutes), entry("b", "@hourly")},
			want:    schedule.ErrDuplicateEntryKey,
			skipped: []string{"b", "b"},
			ran:     []string{"a"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				sleepUntil(utc(time.January, 4, 10, 2))

				var out capture

				src := newSource(tt.entries...)
				tel := newTelemetry(t)
				r := start(t, &lock.Local{}, source("digests", src), tel.option(), out.option())

				sleepUntil(utc(time.January, 4, 10, 6))
				r.stop()

				var ran []string

				for _, run := range src.runs.records() {
					ran = append(ran, run.key)
				}

				slices.Sort(ran)
				assert.Equal(t, tt.ran, ran)
				assert.Equal(t, map[string]int64{"digests": int64(len(tt.entries) - len(tt.ran))}, tel.skipped(t))

				var skipped []string

				for _, l := range out.with("schedule entry skipped") {
					assert.Equal(t, slog.LevelWarn, l.level)
					require.ErrorIs(t, l.err, tt.want)

					if !errors.Is(tt.want, schedule.ErrDuplicateEntryKey) {
						require.NotErrorIs(t, l.err, schedule.ErrDuplicateEntryKey, "the real fault isn't hidden")
					}

					skipped = append(skipped, l.attrs["key"])
				}

				assert.Equal(t, tt.skipped, skipped, "each skipped entry is logged once, however many reads list it")
			})
		})
	}
}

func TestARepeatedKeyIsLoggedOnceInWhateverOrderItsCopiesCome(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var out capture

		src := newSource(entry("b", fiveMinutes), entry("b", "@hourly"))

		src.alternateOrder()

		r := start(t, &lock.Local{}, source("digests", src), out.option())

		sleepUntil(utc(time.January, 4, 10, 6).Add(30 * time.Second))
		r.stop()

		require.GreaterOrEqual(t, len(src.readTimes()), 4, "the copies came in both orders")

		var crons []string

		for _, l := range out.with("schedule entry skipped") {
			require.ErrorIs(t, l.err, schedule.ErrDuplicateEntryKey)

			crons = append(crons, l.attrs["cron"])
		}

		assert.Equal(t, []string{fiveMinutes, "@hourly"}, crons, "one warning per copy in total")
	})
}

func TestAFailingSourceKeepsItsLastEntries(t *testing.T) {
	t.Parallel()

	t.Run("a source outage keeps the schedule", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			sleepUntil(utc(time.January, 4, 10, 2))

			var out capture

			src := newSource(entry("tenant-7", fiveMinutes))
			tel := newTelemetry(t)
			r := start(t, &lock.Local{}, source("digests", src), tel.option(), out.option())

			synctest.Wait()
			src.fail(errDown)
			sleepUntil(utc(time.January, 4, 10, 11).Add(30 * time.Second))
			r.stop()

			assert.Equal(t, []string{"Jan 4 10:05 UTC", "Jan 4 10:10 UTC"}, src.runs.ticks())
			assert.Equal(t, ticksEvery(time.Minute, utc(time.January, 4, 10, 2), utc(time.January, 4, 10, 11)),
				formatted(src.readTimes()), "every read after a failure is tried at the next interval")
			assert.Equal(t, map[string]int64{"digests": 9}, tel.failures(t))

			failed := out.with("schedule source read failed")

			require.Len(t, failed, 9)
			assert.Equal(t, slog.LevelError, failed[0].level)
			require.ErrorIs(t, failed[0].err, errDown)
		})
	})

	t.Run("a source failing at start doesn't block startup", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			sleepUntil(utc(time.January, 4, 10, 2))

			var job recorder

			src := newSource(entry("tenant-7", fiveMinutes))

			src.fail(errDown)

			r := start(t, &lock.Local{}, source("digests", src), provide("purge", fiveMinutes, job.job(nil)))

			sleepUntil(utc(time.January, 4, 10, 3).Add(30 * time.Second))
			src.fail(nil)
			sleepUntil(utc(time.January, 4, 10, 6))
			r.stop()

			assert.Equal(t, []string{"Jan 4 10:05 UTC"}, job.ticks(), "the job in code runs")
			assert.Equal(
				t,
				[]string{"Jan 4 10:05 UTC"},
				src.runs.ticks(),
				"the source is read again at the next interval",
			)
		})
	})

	t.Run("a panicking read is a failed read", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			sleepUntil(utc(time.January, 4, 10, 2))

			var out capture

			src := newSource(entry("tenant-7", fiveMinutes))
			tel := newTelemetry(t)
			r := start(t, &lock.Local{}, source("digests", src), tel.option(), out.option())

			synctest.Wait()
			src.panicWith("boom")
			sleepUntil(utc(time.January, 4, 10, 6).Add(30 * time.Second))
			r.stop()

			assert.Equal(t, []string{"Jan 4 10:05 UTC"}, src.runs.ticks(), "the last good entries keep running")
			assert.Equal(t, map[string]int64{"digests": 4}, tel.failures(t))

			failed := out.with("schedule source read failed")

			require.NotEmpty(t, failed)
			require.ErrorIs(t, failed[0].err, schedule.ErrPanicked)
			assert.Contains(t, failed[0].attrs["stack"], "panic")
		})
	})
}

func TestAppsCanCheckAnEntryBeforeStoringIt(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var out capture

		cases := entryCases()
		opts := []fx.Option{out.option()}
		tel := newTelemetry(t)

		for i, c := range cases {
			opts = append(opts, source(fmt.Sprintf("case-%d", i), newSource(c.entry)))
		}

		r := start(t, &lock.Local{}, append(opts, tel.option())...)

		synctest.Wait()
		r.stop()

		skipped := tel.skipped(t)
		logged := map[string]error{}

		for _, l := range out.with("schedule entry skipped") {
			logged[l.attrs["job"]] = l.err
		}

		for i, c := range cases {
			name := fmt.Sprintf("case-%d", i)

			err := c.entry.Validate()
			if err == nil {
				assert.Equal(t, int64(0), skipped[name], "%s: the source runs what Validate accepts", c.name)
				require.NoError(t, logged[name], c.name)

				continue
			}

			assert.Equal(t, int64(1), skipped[name], "%s: the source skips what Validate refuses", c.name)
			require.ErrorIs(t, logged[name], c.want, c.name)
			require.ErrorIs(t, err, c.want, c.name)
		}
	})
}

func TestAReadFinishingAfterTheRunnerStoppedDoesntBlock(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		src := newSource(entry("tenant-7", fiveMinutes))
		release := src.block(t)
		r := start(t, &lock.Local{}, source("digests", src))

		synctest.Wait()

		go func() {
			time.Sleep(time.Second)
			release()
		}()

		r.stop()

		assert.Len(t, src.readTimes(), 1)
	})
}

func TestAnEntryOverlapIsLoggedAtDebug(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var out capture

		src := newSource(entry("tenant-7", fiveMinutes))

		src.onRun(func(context.Context, string) error {
			time.Sleep(7 * time.Minute)

			return nil
		})

		r := start(t, &lock.Local{}, source("digests", src), out.option())

		sleepUntil(utc(time.January, 4, 10, 13))
		r.stop()

		overlaps := out.with("schedule tick skipped: still running")

		require.Len(t, overlaps, 1)
		assert.Equal(t, slog.LevelDebug, overlaps[0].level)
		assert.Equal(t, "tenant-7", overlaps[0].attrs["key"])
	})
}

func TestAnEntrysSkippedTicksAreLoggedAtDebug(t *testing.T) {
	t.Parallel()

	t.Run("a lock store failure", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			sleepUntil(utc(time.January, 4, 10, 2))

			var out capture

			fake := locktest.New(t)
			tel := newTelemetry(t)
			r := start(
				t,
				fake,
				source("digests", newSource(entry("tenant-7", fiveMinutes))),
				tel.option(),
				out.option(),
			)

			synctest.Wait()
			fake.Fail(errDown)
			sleepUntil(utc(time.January, 4, 10, 6))
			fake.Fail(nil)
			r.stop()

			failed := out.with("schedule tick skipped: lock store failed")

			require.Len(t, failed, 1)
			assert.Equal(t, slog.LevelDebug, failed[0].level, "schedule.runs carries the signal")
			assert.Equal(t, "tenant-7", failed[0].attrs["key"])
			assert.Equal(t, int64(1), tel.runs(t)["digests/lock_failed"])
		})
	})

	t.Run("a late tick", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			sleepUntil(utc(time.January, 4, 10, 2))

			var out capture

			tel := newTelemetry(t)
			r := start(t, &lock.Local{}, concurrency(1), tel.option(), out.option(),
				// The job holds the only slot from 10:04 to 10:11, past the entry's 10:05 tick and its following one.
				provide("hog", "4 * * * *", func(context.Context) error {
					time.Sleep(7 * time.Minute)

					return nil
				}),
				source("digests", newSource(entry("tenant-7", fiveMinutes))),
			)

			sleepUntil(utc(time.January, 4, 10, 12))
			r.stop()

			late := out.with("schedule tick skipped: started after its following tick")

			require.Len(t, late, 1)
			assert.Equal(t, slog.LevelDebug, late[0].level, "schedule.runs carries the signal")
			assert.Equal(t, "tenant-7", late[0].attrs["key"])
			assert.Equal(t, int64(1), tel.runs(t)["digests/late"])
		})
	})
}

func TestSourceMetricsCarryNoKey(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		entries := make([]schedule.Entry, 0, 50)

		for i := range 50 {
			entries = append(entries, entry(fmt.Sprintf("tenant-%d:digest", i), fiveMinutes))
		}

		tel := newTelemetry(t)
		r := start(t, &lock.Local{}, source("digests", newSource(entries...)), tel.option())

		sleepUntil(utc(time.January, 4, 10, 6))
		r.stop()

		assert.Equal(t, map[string]int64{"digests/succeeded": 50}, tel.runs(t))
		assert.Equal(t, map[string]int64{"digests": 0}, tel.skipped(t))

		duration, ok := tel.metrics(t)["schedule.run.duration"].(metricdata.Histogram[float64])

		require.True(t, ok)
		require.Len(t, duration.DataPoints, 1)
		assert.Equal(t, uint64(50), duration.DataPoints[0].Count)

		_, keyed := duration.DataPoints[0].Attributes.Value("schedule.key")

		assert.False(t, keyed, "schedule.run.duration carries no entry key")

		keys := map[string]bool{}

		for _, span := range tel.runSpans() {
			keys[spanAttr(span, "schedule.key")] = true
		}

		assert.Len(t, keys, 50, "the spans carry the keys")
	})
}

// formatted returns times in tickLayout.
func formatted(times []time.Time) []string {
	out := make([]string, 0, len(times))

	for _, t := range times {
		out = append(out, t.Format(tickLayout))
	}

	return out
}
