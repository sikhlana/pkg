package metric_test

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"testing"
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

	l := newListener(t)

	var mp otelmetric.MeterProvider

	app := fx.New(
		fx.NopLogger,
		telemetry.Module,
		metric.Module,
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Supply(telemetry.Config{Endpoint: l.endpoint()}),
		fx.Populate(&mp),
	)
	require.NoError(t, app.Start(t.Context()))

	count(t, mp)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	began := time.Now()
	err := app.Stop(ctx)

	assert.Less(t, time.Since(began), 1500*time.Millisecond, "the final export is bounded by the stop deadline")
	assert.Positive(t, l.accepted.Load(), "the final export reached the collector")

	// The exporter retries until the hook's context ends, and fx reports a hook still running at its deadline as the
	// deadline's error, even though the hook itself returns nil.
	if err != nil {
		require.ErrorIs(t, err, context.DeadlineExceeded)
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
		fx.Invoke(func(lc fx.Lifecycle, _ otelmetric.MeterProvider) {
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

	warnings := rec.at(slog.LevelWarn)
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0].Message, "settings are unused")
	assert.Equal(t, "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", attrValue(warnings[0], "unused"))
}

func TestSuppliedProviderUnusedSettings(t *testing.T) {
	tests := []struct {
		name string
		opts []fx.Option
		env  map[string]string
		want string
	}{
		{
			name: "the interval and timeout variables",
			env:  map[string]string{"OTEL_METRIC_EXPORT_INTERVAL": "1000", "OTEL_METRIC_EXPORT_TIMEOUT": "500"},
			want: "OTEL_METRIC_EXPORT_INTERVAL, OTEL_METRIC_EXPORT_TIMEOUT",
		},
		{
			name: "the shared endpoint in the config alone",
			opts: []fx.Option{fx.Supply(telemetry.Config{Endpoint: "http://127.0.0.1:4318"})},
		},
		{
			name: "the shared endpoint variable alone",
			env:  map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4318"},
		},
		{name: "nothing"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			rec := &recorder{}

			run(t, rec, append(tt.opts, metric.WithMeterProvider(noop.NewMeterProvider()))...)

			if tt.want == "" {
				assert.Empty(t, rec.at(slog.LevelWarn))

				return
			}

			require.Len(t, rec.at(slog.LevelWarn), 1)
			assert.Equal(t, tt.want, attrValue(rec.at(slog.LevelWarn)[0], "unused"))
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
