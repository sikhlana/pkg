package metric_test

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"math"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	otelmetric "go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	oteltrace "go.opentelemetry.io/otel/trace"

	"go.saifmahmud.name/pkg/telemetry"
	"go.saifmahmud.name/pkg/telemetry/metric"
	"go.saifmahmud.name/pkg/telemetry/trace"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestDisabled(t *testing.T) {
	t.Run("nothing configured", func(t *testing.T) {
		setup(t)

		var mp otelmetric.MeterProvider

		app := fxtest.New(t,
			telemetry.Module,
			metric.Module,
			fx.Supply(slog.New(slog.DiscardHandler)),
			fx.Populate(&mp),
		)
		app.RequireStart()

		count(t, mp)

		app.RequireStop()

		assert.IsType(t, noop.MeterProvider{}, mp, "no exporter is built, so nothing connects")
	})

	t.Run("disabled through the environment", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_SDK_DISABLED", "true")

		c := newCollector(t)

		run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

		assert.Empty(t, c.all())
	})
}

func TestExporterNoneLeavesSpansAlone(t *testing.T) {
	setup(t)
	t.Setenv("OTEL_METRICS_EXPORTER", "none")

	c := newCollector(t)

	var (
		mp otelmetric.MeterProvider
		tp oteltrace.TracerProvider
	)

	app := fxtest.New(t,
		telemetry.Module,
		metric.Module,
		trace.Module,
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Supply(telemetry.Config{Endpoint: c.URL}),
		fx.Populate(&mp, &tp),
	)
	app.RequireStart()

	count(t, mp)

	_, span := tp.Tracer("test").Start(t.Context(), "served")
	span.End()

	app.RequireStop()

	assert.Empty(t, c.metrics())
	assert.Len(t, c.traces(), 1)
}

func TestEnvironmentFailsBuilding(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		want     error
		contains string
	}{
		{
			name:     "an unsupported exporter",
			env:      map[string]string{"OTEL_METRICS_EXPORTER": "prometheus"},
			want:     telemetry.ErrUnsupportedExporter,
			contains: "OTEL_METRICS_EXPORTER lists prometheus",
		},
		{
			name:     "a malformed metrics endpoint variable",
			env:      map[string]string{"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT": "collector :4318"},
			want:     telemetry.ErrInvalidEndpointVariable,
			contains: "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			err := buildErr()

			require.ErrorIs(t, err, tt.want)
			assert.Contains(t, err.Error(), tt.contains)
		})
	}
}

func TestUnsupportedExporterWithNothingRecorded(t *testing.T) {
	setup(t)
	t.Setenv("OTEL_METRICS_EXPORTER", "prometheus")

	app := fx.New(fx.NopLogger, telemetry.Module, metric.Module, fx.Supply(slog.New(slog.DiscardHandler)))

	require.ErrorIs(t, app.Err(), telemetry.ErrUnsupportedExporter)
	assert.Contains(t, app.Err().Error(), "prometheus")
}

func TestEndpointLayers(t *testing.T) {
	t.Run("a per-signal variable applies only to its signal", func(t *testing.T) {
		setup(t)

		a, b := newCollector(t), newCollector(t)

		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", b.URL)
		t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", a.URL+"/v1/metrics")

		var (
			mp otelmetric.MeterProvider
			tp oteltrace.TracerProvider
		)

		app := fxtest.New(t,
			telemetry.Module,
			metric.Module,
			trace.Module,
			fx.Supply(slog.New(slog.DiscardHandler)),
			fx.Populate(&mp, &tp),
		)
		app.RequireStart()

		count(t, mp)

		_, span := tp.Tracer("test").Start(t.Context(), "served")
		span.End()

		app.RequireStop()

		assert.Len(t, a.served(), 1)
		assert.Empty(t, a.traces())
		assert.Len(t, b.traces(), 1)
		assert.Empty(t, b.metrics())
	})

	t.Run("the config wins over a per-signal variable", func(t *testing.T) {
		setup(t)

		a, b := newCollector(t), newCollector(t)

		t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", b.URL+"/v1/metrics")

		run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: a.URL}))

		assert.Len(t, a.served(), 1)
		assert.Empty(t, b.all())
	})
}

func TestResource(t *testing.T) {
	setup(t)

	c := newCollector(t)

	run(t, &recorder{},
		fx.Supply(telemetry.Config{Endpoint: c.URL}),
		telemetry.WithServiceName("notary"),
		telemetry.WithServiceVersion("1.2.3"),
	)

	requests := c.metrics()
	require.Len(t, requests, 1)
	assert.Equal(t, "notary", requests[0].Resource["service.name"])
	assert.Equal(t, "1.2.3", requests[0].Resource["service.version"])
}

func TestShortInterval(t *testing.T) {
	for _, tt := range temporalities {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			t.Setenv("OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE", tt.preference)
			t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "100")

			c := newCollector(t)

			var mp otelmetric.MeterProvider

			app := fxtest.New(t,
				telemetry.Module,
				metric.Module,
				fx.Supply(slog.New(slog.DiscardHandler)),
				fx.Supply(telemetry.Config{Endpoint: c.URL}),
				fx.Populate(&mp),
			)
			app.RequireStart()

			// Counting on every poll keeps a delta counter in each export.
			assert.Eventually(t, func() bool {
				count(t, mp)

				return len(c.served()) >= 2
			}, time.Second, 20*time.Millisecond, "repeated exports before stop")

			app.RequireStop()

			for _, p := range c.served() {
				assert.Equal(t, tt.want, p.Temporality)
			}
		})
	}
}

func TestMalformedInterval(t *testing.T) {
	setup(t)
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "soon")

	c := newCollector(t)
	rec := &recorder{}

	run(t, rec, fx.Supply(telemetry.Config{Endpoint: c.URL}))

	var named bool

	for _, r := range rec.at(slog.LevelError) {
		named = named || mentions(r, "OTEL_METRIC_EXPORT_INTERVAL")
	}

	assert.True(t, named, "an error-level record names the variable")
	assert.Len(t, c.served(), 1, "the default interval applies")
}

func TestMeasurementBeforeStart(t *testing.T) {
	for _, tt := range temporalities {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			t.Setenv("OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE", tt.preference)

			c := newCollector(t)

			app := fxtest.New(t,
				telemetry.Module,
				metric.Module,
				fx.Supply(slog.New(slog.DiscardHandler)),
				fx.Supply(telemetry.Config{Endpoint: c.URL}),
				fx.Invoke(func(mp otelmetric.MeterProvider) { count(t, mp) }),
			)
			app.RequireStart()
			app.RequireStop()

			assert.Equal(t, []point{{Value: 1, Temporality: tt.want}}, c.served())
		})
	}
}

func TestFlushedOnStop(t *testing.T) {
	for _, tt := range temporalities {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			t.Setenv("OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE", tt.preference)

			c := newCollector(t)

			var mp otelmetric.MeterProvider

			app := fxtest.New(t,
				telemetry.Module,
				metric.Module,
				fx.Supply(slog.New(slog.DiscardHandler)),
				fx.Supply(telemetry.Config{Endpoint: c.URL}),
				fx.Populate(&mp),
			)
			app.RequireStart()

			assert.Empty(t, c.all(), "nothing exported before the default interval")

			count(t, mp)

			app.RequireStop()

			assert.Equal(t, []point{{Value: 1, Temporality: tt.want}}, c.served())
		})
	}
}

func TestCollectorHangsOnStop(t *testing.T) {
	setup(t)

	rec := &recorder{}

	var mp otelmetric.MeterProvider

	app := fx.New(
		fx.NopLogger,
		telemetry.Module,
		metric.Module,
		fx.Supply(slog.New(rec)),
		fx.Supply(telemetry.Config{Endpoint: newListener(t).endpoint()}),
		fx.Populate(&mp),
	)
	require.NoError(t, app.Start(t.Context()))

	count(t, mp)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	require.NoError(t, app.Stop(ctx))
	assert.NotEmpty(t, rec.at(slog.LevelWarn), "the export cut off is logged")
}

func TestSlowCollectorOnStop(t *testing.T) {
	setup(t)

	synctest.Test(t, func(t *testing.T) {
		c := &collector{}

		var mp otelmetric.MeterProvider

		app := fxtest.New(t,
			telemetry.Module,
			metric.Module,
			metricsOver(transport{collector: c, delay: fx.DefaultTimeout / 3}),
			fx.Supply(slog.New(slog.DiscardHandler)),
			fx.Supply(telemetry.Config{Endpoint: "http://collector:4318"}),
			fx.Populate(&mp),
		)
		app.RequireStart()

		count(t, mp)

		ctx, cancel := context.WithTimeout(t.Context(), fx.DefaultTimeout)
		defer cancel()

		require.NoError(t, app.Stop(ctx))
		assert.Len(t, c.served(), 1, "received by the time stopping returns")
	})
}

func TestOnlyTheTracesCollectorIsDead(t *testing.T) {
	setup(t)

	synctest.Test(t, func(t *testing.T) {
		// The SDK goes on retrying the span in the background, and the bubble can't end before it gives up.
		defer time.Sleep(time.Minute)

		c := &collector{}

		var (
			mp otelmetric.MeterProvider
			tp oteltrace.TracerProvider
		)

		app := fxtest.New(t,
			telemetry.Module,
			// Built first, so metrics stop last, with what the span flush leaves.
			metric.Module,
			trace.Module,
			metricsOver(transport{collector: c}),
			tracesOver(transport{}),
			fx.Supply(slog.New(slog.DiscardHandler)),
			fx.Supply(telemetry.Config{Endpoint: "http://collector:4318"}),
			fx.Populate(&mp, &tp),
		)
		app.RequireStart()

		count(t, mp)

		_, span := tp.Tracer("test").Start(t.Context(), "served")
		span.End()

		ctx, cancel := context.WithTimeout(t.Context(), fx.DefaultTimeout)
		defer cancel()

		require.NoError(t, app.Stop(ctx))
		assert.Len(t, c.served(), 1, "received by the time stopping returns")
	})
}

func TestFinalExportDeadline(t *testing.T) {
	tests := []struct {
		name string
		stop time.Duration
		want time.Duration
	}{
		{name: "three quarters of the time left to stop", stop: 20 * time.Second, want: 15 * time.Second},
		{name: "the SDK's own timeout without a stop deadline", want: 30 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)

			exporter := &stubExporter{}

			app := fxtest.New(t,
				telemetry.Module,
				metric.Module,
				metric.WithExporter(metric.Exporter{
					Provider: func(context.Context, telemetry.Config, *slog.Logger) (sdkmetric.Exporter, error) {
						return exporter, nil
					},
					Protocols: []string{telemetry.ProtocolHTTPProtobuf},
				}),
				fx.Supply(slog.New(slog.DiscardHandler)),
				fx.Supply(telemetry.Config{Endpoint: "http://127.0.0.1:4318"}),
			)
			app.RequireStart()

			ctx := t.Context()

			if tt.stop > 0 {
				var cancel context.CancelFunc

				ctx, cancel = context.WithTimeout(ctx, tt.stop)
				defer cancel()
			}

			require.NoError(t, app.Stop(ctx))
			require.Len(t, exporter.left, 1)
			assert.InDelta(t, tt.want, exporter.left[0], float64(time.Second))
		})
	}
}

func TestNothingListening(t *testing.T) {
	setup(t)
	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "500")

	rec := &recorder{}

	run(t, rec, fx.Supply(telemetry.Config{Endpoint: "http://" + closedPort(t)}))

	warnings := rec.at(slog.LevelWarn)
	require.NotEmpty(t, warnings)
	assert.True(t, hasError(warnings[0]), "the warning carries the error")
}

func TestBuildFailure(t *testing.T) {
	setup(t)

	var started bool

	app := fx.New(
		fx.NopLogger,
		telemetry.Module,
		metric.Module,
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Supply(telemetry.Config{
			Endpoint: "https://127.0.0.1:4318",
			TLS:      tlsconfig.ClientConfig{Enabled: true, CA: fileURI(filepath.Join(t.TempDir(), "missing.pem"))},
		}),
		fx.Invoke(func(lc fx.Lifecycle) {
			lc.Append(fx.StartHook(func() { started = true }))
		}),
	)

	require.ErrorIs(t, app.Err(), fs.ErrNotExist)
	assert.Contains(t, app.Err().Error(), "building metric exporter: ")
	require.Error(t, app.Start(t.Context()), "an app that failed to build can't start")
	assert.False(t, started)
}

func TestLaterConstructorFails(t *testing.T) {
	setup(t)

	l := newListener(t)
	errLater := errors.New("a later constructor failed")

	before := moduleGoroutines(t)

	app := fx.New(
		fx.NopLogger,
		telemetry.Module,
		metric.Module,
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Supply(telemetry.Config{Endpoint: l.endpoint()}),
		fx.Invoke(func(otelmetric.MeterProvider) error { return errLater }),
	)

	require.ErrorIs(t, app.Err(), errLater)
	assert.Equal(t, before, moduleGoroutines(t), "no goroutine started by the module")
	assert.Zero(t, l.accepted.Load(), "no connection attempted")
}

func TestRuntimeMetricsWithNothingRecorded(t *testing.T) {
	setup(t)

	c := newCollector(t)

	app := fxtest.New(t,
		telemetry.Module,
		metric.Module,
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Supply(telemetry.Config{Endpoint: c.URL}),
	)
	app.RequireStart()
	app.RequireStop()

	assert.Subset(t, c.names(), runtimeMetrics)
}

func TestMemoryLimit(t *testing.T) {
	// limited exports from a process whose Go memory limit is limit, and returns the collector.
	limited := func(t *testing.T, limit int64) *collector {
		t.Helper()

		setup(t)

		previous := debug.SetMemoryLimit(limit)

		t.Cleanup(func() { debug.SetMemoryLimit(previous) })

		c := newCollector(t)

		run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

		return c
	}

	t.Run("set", func(t *testing.T) {
		requests := limited(t, 1<<30).metrics()

		require.Len(t, requests, 1)
		require.Contains(t, requests[0].Counters, "go.memory.limit")
		assert.Equal(t, int64(1073741824), requests[0].Counters["go.memory.limit"].Value)
	})

	t.Run("not set", func(t *testing.T) {
		names := limited(t, math.MaxInt64).names()

		assert.Subset(t, names, runtimeMetrics)
		assert.NotContains(t, names, "go.memory.limit")
	})
}

func TestGarbageCollectionDetail(t *testing.T) {
	t.Run("named in the variable", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_GO_X_RUNTIME_METRICS_OPTIN", strings.Join(gcMetrics, ","))

		c := newCollector(t)

		runtime.GC()
		run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

		assert.Subset(t, c.names(), gcMetrics)
		assert.Subset(t, c.names(), runtimeMetrics, "beside the default metrics")
	})

	t.Run("not named", func(t *testing.T) {
		setup(t)

		c := newCollector(t)

		run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

		names := c.names()
		require.Subset(t, names, runtimeMetrics)

		for _, name := range gcMetrics {
			assert.NotContains(t, names, name)
		}
	})
}

func TestSuppliedProvider(t *testing.T) {
	setup(t)

	c := newCollector(t)
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", c.URL+"/v1/metrics")

	reader := sdkmetric.NewManualReader()
	supplied := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	rec := &recorder{}

	run(t, rec, metric.WithMeterProvider(supplied))

	count(t, supplied)

	var rm metricdata.ResourceMetrics

	require.NoError(t, reader.Collect(t.Context(), &rm), "still usable after the app stops")
	require.Len(t, rm.ScopeMetrics, 1)
	require.Len(t, rm.ScopeMetrics[0].Metrics, 1)

	sum, ok := rm.ScopeMetrics[0].Metrics[0].Data.(metricdata.Sum[int64])
	require.True(t, ok)
	require.Len(t, sum.DataPoints, 1)
	assert.Equal(t, int64(2), sum.DataPoints[0].Value, "recorded during and after the app")

	assert.Empty(t, c.all())
	assert.Empty(t, rec.at(slog.LevelWarn))
}

func TestSuppliedProviderGetsNoRuntimeMetrics(t *testing.T) {
	setup(t)

	reader := sdkmetric.NewManualReader()

	run(t, &recorder{},
		fx.Supply(telemetry.Config{Endpoint: newCollector(t).URL}),
		metric.WithMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))),
	)

	var rm metricdata.ResourceMetrics

	require.NoError(t, reader.Collect(t.Context(), &rm))

	var names []string

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			names = append(names, m.Name)
		}
	}

	require.Contains(t, names, "served", "the provider records")

	for _, name := range names {
		assert.False(t, strings.HasPrefix(name, "go."), "%s recorded", name)
	}
}

func TestSuppliedProviderLogsNothing(t *testing.T) {
	tests := []struct {
		name string
		opts []fx.Option
		env  map[string]string
	}{
		{
			name: "the metric variables",
			env: map[string]string{
				"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT": "http://127.0.0.1:4318/v1/metrics",
				"OTEL_METRIC_EXPORT_INTERVAL":         "1000",
				"OTEL_METRIC_EXPORT_TIMEOUT":          "500",
			},
		},
		{
			name: "the config's endpoint alone",
			opts: []fx.Option{fx.Supply(telemetry.Config{Endpoint: "http://127.0.0.1:4318"})},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			rec := &recorder{}

			run(t, rec, append(tt.opts, metric.WithMeterProvider(noop.NewMeterProvider()))...)

			assert.Empty(t, rec.at(slog.LevelWarn))
		})
	}
}

func TestSuppliedTracerProviderBesideMetricsOnTheSharedEndpoint(t *testing.T) {
	setup(t)

	c := newCollector(t)
	rec := &recorder{}

	run(t, rec,
		trace.Module,
		trace.WithTracerProvider(tracenoop.NewTracerProvider()),
		fx.Supply(telemetry.Config{Endpoint: c.URL}),
		fx.Invoke(func(oteltrace.TracerProvider) {}),
	)

	assert.Len(t, c.served(), 1, "metrics export through the config's endpoint")
	assert.Empty(t, rec.at(slog.LevelWarn), "the shared endpoint isn't unused")
}

func TestInstallGlobals(t *testing.T) {
	setup(t)

	var (
		mp otelmetric.MeterProvider
		tp oteltrace.TracerProvider
	)

	app := fxtest.New(t,
		telemetry.Module,
		metric.Module,
		trace.Module,
		telemetry.InstallGlobals,
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Populate(&mp, &tp),
	)
	app.RequireStart()

	assert.Equal(t, mp, otel.GetMeterProvider()) //nolint:forbidigo // checks the global was set

	app.RequireStop()

	assert.Equal(t, mp, otel.GetMeterProvider(), "never put back")  //nolint:forbidigo // checks the global stays
	assert.Equal(t, tp, otel.GetTracerProvider(), "never put back") //nolint:forbidigo // checks the global stays
}
