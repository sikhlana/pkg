package schedule_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"go.saifmahmud.name/pkg/lock"
)

func TestJobRunsAreTracedAndCountedByJob(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var rec recorder

		tel := newTelemetry(t)
		r := start(t, &lock.Local{},
			provide("purge", fiveMinutes, rec.job(nil)),
			provide("reap", fiveMinutes, rec.job(func(context.Context) error { return errDown })),
			tel.option(),
		)

		sleepUntil(utc(time.January, 4, 10, 6))
		r.stop()

		runs := map[string]sdktrace.ReadOnlySpan{}

		for _, span := range tel.runSpans() {
			runs[spanAttr(span, "schedule.job")] = span
		}

		require.Len(t, runs, 2)

		purge := runs["purge"]

		assert.Equal(t, "2027-01-04T10:05:00Z", spanAttr(purge, "schedule.tick"))
		assert.Equal(t, "succeeded", spanAttr(purge, "schedule.outcome"))
		assert.Empty(t, spanAttr(purge, "schedule.key"), "a job's span carries no key")
		assert.Equal(t, codes.Unset, purge.Status().Code)

		reap := runs["reap"]

		assert.Equal(t, "failed", spanAttr(reap, "schedule.outcome"))
		assert.Equal(t, codes.Error, reap.Status().Code)

		claim := "schedule:tick:purge:20270104T1005Z"
		nested := map[string]bool{}

		for _, span := range tel.spans.Ended() {
			if span.Name() == "lock.acquire" && span.Parent().SpanID() == purge.SpanContext().SpanID() {
				nested[spanAttr(span, "lock.name")] = true
			}
		}

		assert.Equal(t, map[string]bool{claim: true, "schedule:run:purge": true}, nested,
			"lock's claim and run lock spans nest under the run's")
		assert.Equal(t, map[string]int64{"purge/succeeded": 1, "reap/failed": 1}, tel.runs(t))

		duration, ok := tel.metrics(t)["schedule.run.duration"].(metricdata.Histogram[float64])

		require.True(t, ok)
		assert.Len(t, duration.DataPoints, 2, "one series per job and outcome")
	})
}

func TestNoProvidersRecordNothing(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sleepUntil(utc(time.January, 4, 10, 2))

		var rec recorder

		r := start(t, &lock.Local{}, provide("purge", fiveMinutes, rec.job(nil)))

		sleepUntil(utc(time.January, 4, 10, 6))
		r.stop()

		assert.Equal(t, []string{"Jan 4 10:05 UTC"}, rec.ticks())
	})
}
