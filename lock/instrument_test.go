package lock_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/lock"
)

// telemetry records an app's spans and metrics.
type telemetry struct {
	spans  *tracetest.SpanRecorder
	tracer *sdktrace.TracerProvider
	meter  *sdkmetric.MeterProvider
	reader *sdkmetric.ManualReader
}

// newTelemetry returns providers recording in memory, shut down when the test ends.
func newTelemetry(t *testing.T) telemetry {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	tel := telemetry{
		spans:  spans,
		tracer: sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
		meter:  sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
		reader: reader,
	}

	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())

		assert.NoError(t, tel.tracer.Shutdown(ctx))
		assert.NoError(t, tel.meter.Shutdown(ctx))
	})

	return tel
}

// option supplies the providers to an app.
func (tel telemetry) option() fx.Option {
	return fx.Supply(
		fx.Annotate(tel.tracer, fx.As(new(trace.TracerProvider))),
		fx.Annotate(tel.meter, fx.As(new(metric.MeterProvider))),
	)
}

// metrics returns the metrics collected so far, by name.
func (tel telemetry) metrics(t *testing.T) map[string]metricdata.Aggregation {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, tel.reader.Collect(t.Context(), &rm))

	out := map[string]metricdata.Aggregation{}

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m.Data
		}
	}

	return out
}

// acquires returns the count of acquires by outcome, failing when a data point carries the lock name.
func (tel telemetry) acquires(t *testing.T) map[string]int64 {
	t.Helper()

	out := map[string]int64{}
	sum, ok := tel.metrics(t)["lock.acquires"].(metricdata.Sum[int64])

	if !ok {
		return out
	}

	for _, dp := range sum.DataPoints {
		_, named := dp.Attributes.Value("lock.name")
		assert.False(t, named, "metrics carry no lock name")

		outcome, _ := dp.Attributes.Value("lock.outcome")
		out[outcome.AsString()] += dp.Value
	}

	return out
}

// startTelemetry returns a started Locker on the local store, recording into tel, under fx.
func startTelemetry(t *testing.T, tel telemetry) *lock.Locker {
	t.Helper()

	var l *lock.Locker

	app := fxtest.New(
		t,
		lock.Module,
		lock.ProvideLocal(),
		fx.Supply(lock.Config{Mode: "local"}),
		tel.option(),
		fx.Populate(&l),
	)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	return l
}

func TestTelemetryTimedOutWaitCounted(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	l := startTelemetry(t, tel)

	require.NoError(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 0))
	require.ErrorIs(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 100*time.Millisecond), lock.ErrNotAcquired)

	ok, err := l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	require.False(t, ok)

	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)

	require.ErrorIs(t, l.Lock("nightly", time.Minute).Acquire(ctx, time.Minute), context.Canceled)

	assert.Equal(t, map[string]int64{"acquired": 1, "timeout": 1, "held": 1, "cancelled": 1}, tel.acquires(t))

	wait, ok := tel.metrics(t)["lock.acquire.duration"].(metricdata.Histogram[float64])
	require.True(t, ok)

	var count uint64

	for _, dp := range wait.DataPoints {
		count += dp.Count
	}

	assert.Equal(t, uint64(4), count)
}

func TestTelemetrySpansCarryLockName(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	l := startTelemetry(t, tel)
	k := l.Lock("sync:tenant-42", time.Minute)

	require.NoError(t, k.Acquire(t.Context(), 0))

	_, err := k.Refresh(t.Context())
	require.NoError(t, err)

	_, err = k.Release(t.Context())
	require.NoError(t, err)

	ended := tel.spans.Ended()
	names := make([]string, 0, len(ended))

	for _, s := range ended {
		names = append(names, s.Name())
		assert.Contains(t, s.Attributes(), attribute.String("lock.name", "sync:tenant-42"))
		assert.Equal(t, codes.Unset, s.Status().Code)
	}

	assert.Equal(t, []string{"lock.acquire", "lock.refresh", "lock.release"}, names)
}

func TestTelemetryStoreErrorsRecorded(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	store := mockStore(t)
	l := startWith(t, lock.Params{Store: store, TracerProvider: tel.tracer, MeterProvider: tel.meter})

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).Return(false, errStore)
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(false, nil)

	_, err := l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.ErrorIs(t, err, errStore)

	_, err = l.Lock("nightly job", time.Minute).TryAcquire(t.Context())
	require.ErrorIs(t, err, lock.ErrInvalidLockName)

	assert.Equal(t, map[string]int64{"error": 1}, tel.acquires(t), "rejected input isn't counted")

	ended := tel.spans.Ended()

	require.Len(t, ended, 2, "the acquire, then the release of what it may have taken")
	assert.Equal(t, "lock.acquire", ended[0].Name())
	assert.Equal(t, codes.Error, ended[0].Status().Code)
	assert.Equal(t, "lock.release", ended[1].Name())
}

func TestTelemetryLostLeaseCounted(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		tel := newTelemetry(t)
		store := mockStore(t)
		l := startWith(t, lock.Params{Store: store, TracerProvider: tel.tracer, MeterProvider: tel.meter})

		store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), 30*time.Millisecond).Return(true, nil)
		store.EXPECT().Refresh(gomock.Any(), "nightly", gomock.Any(), 30*time.Millisecond).Return(false, nil)
		store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(false, nil)

		_, err := l.Lock("nightly", 30*time.Millisecond).Run(t.Context(), func(ctx context.Context) error {
			<-ctx.Done()

			return nil
		})
		require.ErrorIs(t, err, lock.ErrLeaseLost)

		lost, ok := tel.metrics(t)["lock.lease.lost"].(metricdata.Sum[int64])
		require.True(t, ok)
		require.Len(t, lost.DataPoints, 1)
		assert.Equal(t, int64(1), lost.DataPoints[0].Value)
		assert.Zero(t, lost.DataPoints[0].Attributes.Len())
	})
}

func TestTelemetryAbsentRecordsNothing(t *testing.T) {
	t.Parallel()

	l := startLocker(t)

	ran, err := l.Lock("nightly", time.Minute).Run(t.Context(), func(context.Context) error { return nil })

	require.NoError(t, err)
	assert.True(t, ran)
}

func TestTelemetryEndedContextsCounted(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	store := mockStore(t)
	l := startWith(t, lock.Params{Store: store, TracerProvider: tel.tracer, MeterProvider: tel.meter})
	ctx, cancel := context.WithCancel(t.Context())

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).DoAndReturn(
		func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
			<-ctx.Done()

			return false, ctx.Err()
		})
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(false, nil)

	require.ErrorIs(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 50*time.Millisecond), lock.ErrNotAcquired)

	cancel()

	_, err := l.Lock("nightly", time.Minute).TryAcquire(ctx)
	require.ErrorIs(t, err, context.Canceled)

	assert.Equal(t, map[string]int64{"timeout": 1, "cancelled": 1}, tel.acquires(t))

	var outcomes []attribute.KeyValue

	for _, span := range tel.spans.Ended() {
		if span.Name() != "lock.acquire" {
			continue
		}

		assert.Equal(t, codes.Unset, span.Status().Code, "an expected outcome isn't an error span")

		for _, kv := range span.Attributes() {
			if kv.Key == "lock.outcome" {
				outcomes = append(outcomes, kv)
			}
		}
	}

	assert.ElementsMatch(t, []attribute.KeyValue{
		attribute.String("lock.outcome", "timeout"),
		attribute.String("lock.outcome", "cancelled"),
	}, outcomes)
}

func TestTelemetryAcquireDurationInSecondBuckets(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	l := startTelemetry(t, tel)

	require.NoError(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 0))

	wait, ok := tel.metrics(t)["lock.acquire.duration"].(metricdata.Histogram[float64])
	require.True(t, ok)
	require.Len(t, wait.DataPoints, 1)
	assert.Equal(t, []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60},
		wait.DataPoints[0].Bounds, "the duration is in seconds, so its buckets are too")
}
