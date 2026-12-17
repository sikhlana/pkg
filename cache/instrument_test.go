package cache_test

import (
	"context"
	"testing"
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

	"go.saifmahmud.name/pkg/cache"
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

// operations returns the operations counted so far, as "operation/outcome", failing when a data point carries a key.
func (tel telemetry) operations(t *testing.T) map[string]int64 {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, tel.reader.Collect(t.Context(), &rm))

	out := map[string]int64{}

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])

			if m.Name != "cache.operations" || !ok {
				continue
			}

			for _, dp := range sum.DataPoints {
				_, keyed := dp.Attributes.Value("cache.key")
				assert.False(t, keyed, "metrics carry no key")

				op, _ := dp.Attributes.Value("operation")
				outcome, _ := dp.Attributes.Value("outcome")
				out[op.AsString()+"/"+outcome.AsString()] += dp.Value
			}
		}
	}

	return out
}

// writeFailures returns the failed writes counted so far, by operation.
func (tel telemetry) writeFailures(t *testing.T) map[string]int64 {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, tel.reader.Collect(t.Context(), &rm))

	out := map[string]int64{}

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])

			if m.Name != "cache.write_failures" || !ok {
				continue
			}

			for _, dp := range sum.DataPoints {
				op, _ := dp.Attributes.Value("operation")
				out[op.AsString()] += dp.Value
			}
		}
	}

	return out
}

func TestTelemetryOutcomesCounted(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)

	var c *cache.Cache

	app := fxtest.New(t,
		cache.Module,
		cache.ProvideMemory(),
		cache.ProvideInstance("app"),
		fx.Supply(
			fx.Annotate(tel.tracer, fx.As(new(trace.TracerProvider))),
			fx.Annotate(tel.meter, fx.As(new(metric.MeterProvider))),
		),
		fx.Populate(&c),
	)

	app.RequireStart()
	defer app.RequireStop()

	ctx := t.Context()

	require.NoError(t, c.Put(ctx, "k", 1, time.Minute))

	_, _, err := cache.Get[int](ctx, c, "k")
	require.NoError(t, err)

	_, _, err = cache.Get[int](ctx, c, "missing")
	require.NoError(t, err)

	_, err = c.Add(ctx, "k", 2, time.Minute)
	require.NoError(t, err)

	_, err = cache.Remember(ctx, c, "loaded", time.Minute, func(context.Context) (int, error) { return 3, nil })
	require.NoError(t, err)

	_, err = cache.Remember(ctx, c, "loaded", time.Minute, func(context.Context) (int, error) { return 3, nil })
	require.NoError(t, err)

	_, _, err = c.Increment(ctx, "k", 1)
	require.NoError(t, err)

	require.ErrorIs(t, c.Put(ctx, "bad#key", 1, time.Minute), cache.ErrInvalidKey)

	assert.Equal(t, map[string]int64{
		"put/stored":     1,
		"get/hit":        1,
		"get/miss":       1,
		"add/not_stored": 1,
		"remember/miss":  1,
		"remember/hit":   1,
		"increment/hit":  1,
	}, tel.operations(t), "rejected input isn't counted")
}

func TestTelemetryLoadSpanCarriesTheKey(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	c := startWith(t, cache.Params{
		Store:          cache.NewMemory(cache.MemoryConfig{}),
		TracerProvider: tel.tracer,
		MeterProvider:  tel.meter,
	})

	_, err := cache.Remember(t.Context(), c, "report:42", time.Minute, func(context.Context) (int, error) {
		return 1, nil
	})
	require.NoError(t, err)

	_, err = cache.Remember(t.Context(), c, "failing", time.Minute, func(context.Context) (int, error) {
		return 0, errLoad
	})
	require.ErrorIs(t, err, errLoad)

	ended := tel.spans.Ended()

	require.Len(t, ended, 2)
	assert.Equal(t, "cache.load", ended[0].Name())
	assert.Contains(t, ended[0].Attributes(), attribute.String("cache.key", "report:42"))
	assert.Equal(t, codes.Unset, ended[0].Status().Code)
	assert.Equal(t, codes.Error, ended[1].Status().Code)
	assert.Equal(t, map[string]int64{"remember/miss": 1, "remember/error": 1}, tel.operations(t))
}

func TestTelemetryFailedWriteAfterLoadCounted(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)

	store.EXPECT().Open(gomock.Any()).Return(nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)
	store.EXPECT().Get(gomock.Any(), "k").Return(nil, time.Duration(0), nil)
	store.EXPECT().Put(gomock.Any(), "k", []byte("1"), time.Minute).Return(errStore)

	c := startWith(t, cache.Params{Store: store, MeterProvider: tel.meter})

	v, err := cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (int, error) { return 1, nil })
	require.NoError(t, err)
	assert.Equal(t, 1, v)

	assert.Equal(t, map[string]int64{"remember/miss": 1}, tel.operations(t), "one outcome per call")
	assert.Equal(t, map[string]int64{"remember": 1}, tel.writeFailures(t))
}

func TestTelemetryManyCountsOnePerCall(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	c := startWith(t, cache.Params{Store: cache.NewMemory(cache.MemoryConfig{}), MeterProvider: tel.meter})

	require.NoError(t, c.Put(t.Context(), "a", 1, time.Minute))

	_, err := cache.Many[int](t.Context(), c, []string{"a", "b", "c"})
	require.NoError(t, err)

	_, err = cache.Many[int](t.Context(), c, []string{"b", "c"})
	require.NoError(t, err)

	assert.Equal(t, map[string]int64{"put/stored": 1, "many/hit": 1, "many/miss": 1}, tel.operations(t))
}

// instances returns, for each counter, the cache.instance each data point carries, by counter name, "" for none.
func (tel telemetry) instances(t *testing.T) map[string]map[string]int64 {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, tel.reader.Collect(t.Context(), &rm))

	out := map[string]map[string]int64{}

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			sum, ok := m.Data.(metricdata.Sum[int64])

			if !ok {
				continue
			}

			for _, dp := range sum.DataPoints {
				instance, _ := dp.Attributes.Value("cache.instance")

				if out[m.Name] == nil {
					out[m.Name] = map[string]int64{}
				}

				out[m.Name][instance.AsString()] += dp.Value
			}
		}
	}

	return out
}

func TestTelemetryCountsAndLogsCarryTheInstanceName(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	out := &logs{}
	failing := NewMockStore(gomock.NewController(t))

	failing.EXPECT().Open(gomock.Any()).Return(nil)
	failing.EXPECT().Close(gomock.Any()).Return(nil)
	failing.EXPECT().Get(gomock.Any(), "k").Return(nil, time.Duration(0), nil)
	failing.EXPECT().Put(gomock.Any(), "k", []byte("1"), time.Minute).Return(errStore)

	lc := fxtest.NewLifecycle(t)
	caches, err := cache.NewCaches(cache.CachesParams{
		Lifecycle:     lc,
		Stores:        append(memoryStores("app", "limiter"), cache.NamedStore{Name: "failing", Store: failing}),
		Logger:        out.logger(),
		MeterProvider: tel.meter,
	})
	require.NoError(t, err)

	app, limiter, flaky := mustCache(t, caches, "app"), mustCache(t, caches, "limiter"), mustCache(t, caches, "failing")

	lc.RequireStart()
	defer lc.RequireStop()

	for _, c := range []*cache.Cache{app, limiter} {
		_, _, err = cache.Get[int](t.Context(), c, "k")
		require.NoError(t, err)
	}

	_, err = cache.Remember(t.Context(), flaky, "k", time.Minute, func(context.Context) (int, error) { return 1, nil })
	require.NoError(t, err)

	assert.Equal(t, map[string]map[string]int64{
		"cache.operations":     {"app": 1, "limiter": 1, "failing": 1},
		"cache.write_failures": {"failing": 1},
	}, tel.instances(t))
	assert.Contains(t, out.String(), "cache.instance=failing")
}

func TestTelemetryStandaloneCacheCarriesNoInstanceName(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	c := startWith(t, cache.Params{Store: cache.NewMemory(cache.MemoryConfig{}), MeterProvider: tel.meter})

	_, _, err := cache.Get[int](t.Context(), c, "k")
	require.NoError(t, err)

	assert.Equal(t, map[string]map[string]int64{"cache.operations": {"": 1}}, tel.instances(t))
}
