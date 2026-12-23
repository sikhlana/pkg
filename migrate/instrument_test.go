package migrate_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"go.saifmahmud.name/pkg/migrate"
)

// telemetry holds a tracer provider and a meter provider that keep what they record.
type telemetry struct {
	spans  *tracetest.SpanRecorder
	tp     *sdktrace.TracerProvider
	reader *sdkmetric.ManualReader
	mp     *sdkmetric.MeterProvider
}

// newTelemetry returns providers recording in memory.
func newTelemetry(t *testing.T) *telemetry {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()

	return &telemetry{
		spans:  spans,
		tp:     sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
		reader: reader,
		mp:     sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
	}
}

// params returns Params with the providers and logger.
func (r *telemetry) params(logger *slog.Logger) migrate.Params {
	return migrate.Params{Logger: logger, TracerProvider: r.tp, MeterProvider: r.mp}
}

// metrics returns every metric recorded so far, by name.
func (r *telemetry) metrics(t *testing.T) map[string]metricdata.Metrics {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, r.reader.Collect(t.Context(), &rm))

	got := make(map[string]metricdata.Metrics)

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			got[m.Name] = m
		}
	}

	return got
}

// counts returns the counter called name's value by its one attribute, called key.
func (r *telemetry) counts(t *testing.T, name string, key attribute.Key) map[string]int64 {
	t.Helper()

	got := make(map[string]int64)

	sum, ok := r.metrics(t)[name].Data.(metricdata.Sum[int64])

	if !ok {
		return got
	}

	for _, p := range sum.DataPoints {
		require.Equal(t, 1, p.Attributes.Len())

		value, found := p.Attributes.Value(key)
		require.True(t, found)

		got[value.AsString()] = p.Value
	}

	return got
}

// filesApplied returns the files applied counted by set.
func (r *telemetry) filesApplied(t *testing.T) map[string]int64 {
	t.Helper()

	return r.counts(t, "migrate.files.applied", "migrate.set")
}

// runs returns how many runs were timed, by set and outcome joined by a space.
func (r *telemetry) runs(t *testing.T) map[string]uint64 {
	t.Helper()

	got := make(map[string]uint64)

	histogram, ok := r.metrics(t)["migrate.run.duration"].Data.(metricdata.Histogram[float64])
	require.True(t, ok)

	for _, p := range histogram.DataPoints {
		require.Equal(t, 2, p.Attributes.Len())

		set, _ := p.Attributes.Value("migrate.set")
		outcome, _ := p.Attributes.Value("migrate.outcome")

		got[set.AsString()+" "+outcome.AsString()] = p.Count
	}

	return got
}

// attributes returns span's attributes by key.
func attributes(span sdktrace.ReadOnlySpan) map[string]any {
	got := make(map[string]any)

	for _, a := range span.Attributes() {
		got[string(a.Key)] = a.Value.AsInterface()
	}

	return got
}

// instrumentSuite is the scenarios of what a run traces and measures.
func instrumentSuite() map[string]scenario {
	return map[string]scenario{
		"a run is traced and measured by outcome": testOutcomes,
		"a failed run's span has no error text":   testFailedSpan,
	}
}

func testOutcomes(t *testing.T, s testDB) {
	tests := map[string]struct {
		contents map[string]string
		locker   migrate.Locker
		stopAt   string
		applied  int64
		failed   bool
	}{
		"succeeded": {contents: map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b")}, applied: 2},
		"failed": {
			contents: map[string]string{"1_a.sql": table("a"), "2_b.sql": table("a")},
			applied:  1,
			failed:   true,
		},
		"lock_timeout": {
			contents: map[string]string{"1_a.sql": table("a")},
			locker:   &scriptedLocker{freeAt: time.Now().Add(time.Hour)},
			failed:   true,
		},
		"stopped": {
			contents: map[string]string{"1_a.sql": table("a"), "2_b.sql": table("b")},
			stopAt:   "TABLE b ",
			applied:  1,
			failed:   true,
		},
	}

	for outcome, test := range tests {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			rec := newTelemetry(t)
			settings := migrate.Settings{LockWait: time.Millisecond, Lockers: s.lockers}

			if test.locker != nil {
				settings.Lockers = lockers(s.dialect, test.locker)
			}

			db := s.newDatabase(t).openHooked(t, &hooks{beforeExec: func(stmt string) error {
				if test.stopAt != "" && strings.Contains(stmt, test.stopAt) {
					cancel()
				}

				return nil
			}})

			_, err := newMigrator(t, settings, rec.params(nil)).Up(ctx, db, s.set("app", test.contents))

			assert.Equal(t, test.failed, err != nil)
			assert.Equal(t, map[string]uint64{"app " + outcome: 1}, rec.runs(t))

			want := map[string]int64{}

			if test.applied > 0 {
				want["app"] = test.applied
			}

			assert.Equal(t, want, rec.filesApplied(t))

			spans := rec.spans.Ended()

			require.Len(t, spans, 1)
			assert.Equal(t, "migrate.up", spans[0].Name())
			assert.Equal(t, map[string]any{
				"migrate.set": "app", "migrate.outcome": outcome, "migrate.files.applied": test.applied,
			}, attributes(spans[0]))

			wantStatus := codes.Unset

			if test.failed {
				wantStatus = codes.Error
			}

			assert.Equal(t, wantStatus, spans[0].Status().Code)
		})
	}
}

func testFailedSpan(t *testing.T, s testDB) {
	rec := newTelemetry(t)
	set := s.set("app", map[string]string{
		"1_a.sql": up(
			"CREATE TABLE a (email VARCHAR(100) NOT NULL PRIMARY KEY);",
			"INSERT INTO a (email) VALUES ('alice@example.com');",
			"INSERT INTO a (email) VALUES ('alice@example.com');",
		),
	})

	_, err := s.migrator(t, rec.params(nil)).Up(t.Context(), s.newDatabase(t).open(t), set)
	require.Error(t, err)

	spans := rec.spans.Ended()

	require.Len(t, spans, 1)
	assert.Equal(t, sdktrace.Status{Code: codes.Error}, spans[0].Status())
	assert.Empty(t, spans[0].Events())
}
