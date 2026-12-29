package trace_test

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	oteltrace "go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/telemetry"
	"go.saifmahmud.name/pkg/telemetry/trace"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

func TestExportsOverHTTP(t *testing.T) {
	setup(t)

	c := newCollector(t)

	run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

	requests := c.all()
	require.Len(t, requests, 1, "flushed on stop")
	assert.Equal(t, "/v1/traces", requests[0].Path)
	assert.Equal(t, "application/x-protobuf", requests[0].ContentType)
	assert.Equal(t, []string{"served"}, requests[0].Spans)
}

func TestSamplers(t *testing.T) {
	tests := []struct {
		name   string
		env    map[string]string
		parent *oteltrace.SpanContext
		want   bool
	}{
		{name: "always on", env: sampler("always_on", ""), want: true},
		{name: "always off", env: sampler("always_off", ""), want: false},
		{name: "always off, in another case with spaces", env: sampler(" Always_Off ", ""), want: false},
		{name: "ratio 1", env: sampler("traceidratio", "1"), want: true},
		{name: "ratio 0", env: sampler("traceidratio", "0"), want: false},
		{name: "ratio 0 with spaces", env: sampler("traceidratio", " 0 "), want: false},
		{name: "ratio unset", env: sampler("traceidratio", ""), want: true},
		{name: "parent-based always on", env: sampler("parentbased_always_on", ""), want: true},
		{name: "parent-based always off", env: sampler("parentbased_always_off", ""), want: false},
		{name: "parent-based ratio 0", env: sampler("parentbased_traceidratio", "0"), want: false},
		{
			name:   "parent-based ratio 0 under a sampled parent",
			env:    sampler("parentbased_traceidratio", "0"),
			parent: remoteParent(oteltrace.FlagsSampled),
			want:   true,
		},
		{name: "an argument the sampler doesn't take", env: sampler("always_on", "bogus"), want: true},
		{name: "an argument without a sampler", env: sampler("", "0"), want: true},
		{name: "a blank sampler is parent-based, a root", env: sampler("   ", ""), want: true},
		{
			name:   "a blank sampler is parent-based, under an unsampled parent",
			env:    sampler("   ", ""),
			parent: remoteParent(0),
			want:   false,
		},
		{name: "parent-based by default, under an unsampled parent", parent: remoteParent(0), want: false},
		{name: "parent-based by default, a root", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			c := newCollector(t)

			var tp oteltrace.TracerProvider

			app := fxtest.New(t,
				telemetry.Module,
				trace.Module,
				fx.Supply(slog.New(slog.DiscardHandler)),
				fx.Supply(telemetry.Config{Endpoint: c.URL}),
				fx.Populate(&tp),
			)
			app.RequireStart()

			ctx := t.Context()

			if tt.parent != nil {
				ctx = oteltrace.ContextWithRemoteSpanContext(ctx, *tt.parent)
			}

			_, span := tp.Tracer("test").Start(ctx, "served")
			span.End()

			app.RequireStop()

			if tt.want {
				assert.Equal(t, []string{"served"}, c.spans())
			} else {
				assert.Empty(t, c.spans())
			}
		})
	}
}

func TestSamplerAndArgumentFromTheEnvironmentBesideTheConfigsEndpoint(t *testing.T) {
	tests := []struct {
		arg  string
		want []string
	}{
		{arg: "1", want: []string{"served"}},
		{arg: "0"},
	}

	for _, tt := range tests {
		t.Run("ratio "+tt.arg, func(t *testing.T) {
			setup(t)
			t.Setenv("OTEL_TRACES_SAMPLER", "traceidratio")
			t.Setenv("OTEL_TRACES_SAMPLER_ARG", tt.arg)

			fromConfig, fromEnv := newCollector(t), newCollector(t)
			t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", fromEnv.URL)

			run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: fromConfig.URL}))

			assert.Equal(t, tt.want, fromConfig.spans())
			assert.Empty(t, fromEnv.all())
		})
	}
}

func TestInvalidSamplerFailsStartup(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		want     error
		variable string
	}{
		{
			name:     "an unknown sampler",
			env:      sampler("sometimes", ""),
			want:     trace.ErrInvalidSampler,
			variable: `OTEL_TRACES_SAMPLER is "sometimes"`,
		},
		{
			name:     "an unknown sampler with spaces, quoted trimmed",
			env:      sampler(" sometimes ", ""),
			want:     trace.ErrInvalidSampler,
			variable: `OTEL_TRACES_SAMPLER is "sometimes"`,
		},
		{
			name:     "a ratio with spaces, quoted trimmed",
			env:      sampler("traceidratio", " 1.5 "),
			want:     trace.ErrInvalidSamplerArg,
			variable: `OTEL_TRACES_SAMPLER_ARG is "1.5"`,
		},
		{
			name:     "a ratio out of range",
			env:      sampler("traceidratio", "1.5"),
			want:     trace.ErrInvalidSamplerArg,
			variable: `OTEL_TRACES_SAMPLER_ARG is "1.5"`,
		},
		{
			name:     "a negative ratio",
			env:      sampler("parentbased_traceidratio", "-0.1"),
			want:     trace.ErrInvalidSamplerArg,
			variable: `OTEL_TRACES_SAMPLER_ARG is "-0.1"`,
		},
		{
			name:     "a ratio that isn't a number",
			env:      sampler("traceidratio", "half"),
			want:     trace.ErrInvalidSamplerArg,
			variable: `OTEL_TRACES_SAMPLER_ARG is "half"`,
		},
		{
			name:     "NaN",
			env:      sampler("traceidratio", "NaN"),
			want:     trace.ErrInvalidSamplerArg,
			variable: `OTEL_TRACES_SAMPLER_ARG is "NaN"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			c := newCollector(t)

			err := startErr(fx.Supply(telemetry.Config{Endpoint: c.URL}))

			require.ErrorIs(t, err, tt.want)
			assert.Contains(t, err.Error(), tt.variable)
		})
	}
}

func TestInvalidSamplerNothingReads(t *testing.T) {
	t.Run("export off", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_TRACES_SAMPLER", "sometimes")

		require.NoError(t, startErr())
	})

	t.Run("a supplied provider", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_TRACES_SAMPLER", "sometimes")
		t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", newCollector(t).URL+"/v1/traces")

		supplied := noop.NewTracerProvider()

		var tp oteltrace.TracerProvider

		require.NoError(t, startErr(trace.WithTracerProvider(supplied), fx.Populate(&tp)))
		assert.Equal(t, supplied, tp)
	})
}

// TestSamplersTheSDKAccepts keeps checkSampler's accepted names and ratios in step with the SDK's: each builds a
// provider through the module, and the SDK must report nothing through otel.Handle.
func TestSamplersTheSDKAccepts(t *testing.T) {
	tests := []map[string]string{
		sampler("always_on", ""),
		sampler("always_off", ""),
		sampler("traceidratio", ""),
		sampler("traceidratio", "0.5"),
		sampler("parentbased_always_on", ""),
		sampler("parentbased_always_off", ""),
		sampler("parentbased_traceidratio", ""),
		sampler("parentbased_traceidratio", "0.5"),
	}

	for _, env := range tests {
		t.Run(env["OTEL_TRACES_SAMPLER"]+" "+env["OTEL_TRACES_SAMPLER_ARG"], func(t *testing.T) {
			setup(t)

			for k, v := range env {
				t.Setenv(k, v)
			}

			rec := &recorder{}
			t.Cleanup(telemetry.InstallErrorSink(slog.New(rec)))

			require.NoError(t, startErr(fx.Supply(telemetry.Config{Endpoint: newCollector(t).URL})))
			assert.Empty(t, rec.warnings())
		})
	}

	t.Run("the SDK's reports are captured", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_TRACES_SAMPLER", "sometimes")

		rec := &recorder{}
		t.Cleanup(telemetry.InstallErrorSink(slog.New(rec)))

		require.NoError(t, sdktrace.NewTracerProvider().Shutdown(t.Context()))
		assert.Len(t, rec.warnings(), 1)
	})
}

// sampler returns the sampler variables set to name and arg.
func sampler(name, arg string) map[string]string {
	return map[string]string{"OTEL_TRACES_SAMPLER": name, "OTEL_TRACES_SAMPLER_ARG": arg}
}

func TestDisabled(t *testing.T) {
	t.Run("nothing configured passes trace context through", func(t *testing.T) {
		setup(t)

		var (
			tp         oteltrace.TracerProvider
			propagator propagation.TextMapPropagator
		)

		app := fxtest.New(t,
			telemetry.Module,
			trace.Module,
			fx.Supply(slog.New(slog.DiscardHandler)),
			fx.Populate(&tp, &propagator),
		)
		app.RequireStart()

		assert.IsType(t, noop.TracerProvider{}, tp, "no exporter is built")

		parent := remoteParent(oteltrace.FlagsSampled)
		ctx, span := tp.Tracer("test").Start(oteltrace.ContextWithRemoteSpanContext(t.Context(), *parent), "served")
		span.End()

		assert.Equal(t, parent.TraceID(), span.SpanContext().TraceID())
		assert.Equal(t, parent.SpanID(), span.SpanContext().SpanID())

		carrier := propagation.MapCarrier{}
		propagator.Inject(ctx, carrier)

		assert.Contains(t, carrier.Get("traceparent"), parent.TraceID().String())

		app.RequireStop()
	})

	t.Run("disabled through the environment", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_SDK_DISABLED", "TRUE")

		c := newCollector(t)

		run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

		assert.Empty(t, c.all())
	})

	t.Run("any other value doesn't disable", func(t *testing.T) {
		setup(t)
		t.Setenv("OTEL_SDK_DISABLED", "1")

		c := newCollector(t)

		run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

		assert.Equal(t, []string{"served"}, c.spans())
	})
}

func TestSuppliedProvider(t *testing.T) {
	setup(t)

	c := newCollector(t)
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", c.URL+"/v1/traces")

	spans := tracetest.NewSpanRecorder()
	supplied := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	rec := &recorder{}

	run(t, rec, trace.WithTracerProvider(supplied))

	_, span := supplied.Tracer("test").Start(t.Context(), "after stop")
	span.End()

	var names []string

	for _, s := range spans.Ended() {
		names = append(names, s.Name())
	}

	assert.Equal(t, []string{"served", "after stop"}, names, "still usable after the app stops")
	assert.Empty(t, c.all())
	assert.Empty(t, rec.warnings())
}

func TestSuppliedProviderLogsNothing(t *testing.T) {
	tests := []struct {
		name string
		opts []fx.Option
		env  map[string]string
	}{
		{
			name: "the trace endpoint and sampler variables",
			env: map[string]string{
				"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "http://c:4318/v1/traces",
				"OTEL_TRACES_SAMPLER":                "always_off",
			},
		},
		{
			name: "the shared endpoint variable alone",
			env:  map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://c:4318"},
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

			run(t, rec, append(tt.opts, trace.WithTracerProvider(noop.NewTracerProvider()))...)

			assert.Empty(t, rec.warnings())
		})
	}
}

func TestNothingListening(t *testing.T) {
	setup(t)
	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "500")

	rec := &recorder{}

	run(t, rec, fx.Supply(telemetry.Config{Endpoint: "http://" + closedPort(t)}))

	warnings := rec.warnings()
	require.NotEmpty(t, warnings)
	assert.True(t, hasError(warnings[0]), "the warning carries the error")
}

func TestCollectorHangsOnStop(t *testing.T) {
	setup(t)

	rec := &recorder{}

	var tp oteltrace.TracerProvider

	app := fxtest.New(t,
		telemetry.Module,
		trace.Module,
		fx.Supply(slog.New(rec)),
		fx.Supply(telemetry.Config{Endpoint: newHungCollector(t)}),
		fx.Populate(&tp),
	)
	app.RequireStart()

	_, span := tp.Tracer("test").Start(t.Context(), "served")
	span.End()

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	require.NoError(t, app.Stop(ctx))
	assert.NotEmpty(t, rec.warnings(), "the flush cut off is logged")
}

func TestFlushErrorsReachTheLoggerWhateverTheOrder(t *testing.T) {
	setup(t)
	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "500")

	rec := &recorder{}

	var tp oteltrace.TracerProvider

	app := fxtest.New(t,
		// Listed first, so its invoke builds the provider before telemetry.Module's invoke runs.
		fx.Module("early", fx.Invoke(func(p oteltrace.TracerProvider) { tp = p })),
		telemetry.Module,
		trace.Module,
		fx.Supply(slog.New(rec)),
		fx.Supply(telemetry.Config{Endpoint: "http://" + closedPort(t)}),
	)
	app.RequireStart()

	_, span := tp.Tracer("test").Start(t.Context(), "served")
	span.End()

	app.RequireStop()

	var sunk int

	for _, r := range rec.warnings() {
		if r.Message == "opentelemetry error" {
			sunk++
		}
	}

	assert.Positive(t, sunk, "the failed flush went through the error sink before it was uninstalled")
}

func TestExporterBuiltOnStart(t *testing.T) {
	t.Run("not built when the app never starts", func(t *testing.T) {
		setup(t)

		var built atomic.Int32

		errLater := errors.New("a later constructor failed")

		app := fx.New(
			fx.NopLogger,
			telemetry.Module,
			trace.Module,
			fx.Supply(slog.New(slog.DiscardHandler)),
			fx.Supply(telemetry.Config{Endpoint: newCollector(t).URL}),
			trace.WithExporter(countingExporter(&built)),
			fx.Invoke(func(oteltrace.TracerProvider) error { return errLater }),
		)

		require.ErrorIs(t, app.Err(), errLater)
		assert.Zero(t, built.Load())
	})

	t.Run("a failure to build it fails start", func(t *testing.T) {
		setup(t)

		var tp oteltrace.TracerProvider

		app := fx.New(
			fx.NopLogger,
			telemetry.Module,
			trace.Module,
			fx.Supply(slog.New(slog.DiscardHandler)),
			fx.Supply(telemetry.Config{
				Endpoint: "https://127.0.0.1:4318",
				TLS:      tlsconfig.ClientConfig{Enabled: true, CA: fileURI(filepath.Join(t.TempDir(), "missing.pem"))},
			}),
			fx.Populate(&tp),
		)
		require.NoError(t, app.Err())

		err := app.Start(t.Context())

		require.ErrorIs(t, err, fs.ErrNotExist)
		assert.Contains(t, err.Error(), "building span exporter: ")
	})
}

// countingExporter returns an HTTP exporter that counts how often it's built.
func countingExporter(built *atomic.Int32) trace.Exporter {
	return trace.Exporter{
		Provider: func(ctx context.Context, cfg telemetry.Config, logger *slog.Logger) (sdktrace.SpanExporter, error) {
			built.Add(1)

			return trace.NewHTTPExporter(ctx, cfg, logger)
		},
		Protocols: []string{trace.ProtocolHTTPProtobuf},
	}
}

func TestInstallGlobals(t *testing.T) {
	setup(t)

	var (
		tp         oteltrace.TracerProvider
		propagator propagation.TextMapPropagator
	)

	app := fxtest.New(t,
		telemetry.Module,
		trace.Module,
		telemetry.InstallGlobals,
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Populate(&tp, &propagator),
	)
	app.RequireStart()

	assert.Equal(t, tp, otel.GetTracerProvider())            //nolint:forbidigo // checks the global was set
	assert.Equal(t, propagator, otel.GetTextMapPropagator()) //nolint:forbidigo // checks the global was set

	app.RequireStop()

	assert.Equal(t, tp, otel.GetTracerProvider(), "never put back") //nolint:forbidigo // checks the global stays
}

func TestEnvironmentFailsStartup(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want error
	}{
		{
			name: "an exporter other than otlp",
			env:  map[string]string{"OTEL_TRACES_EXPORTER": "console"},
			want: telemetry.ErrUnsupportedExporter,
		},
		{
			name: "a malformed endpoint variable",
			env:  map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "collector :4318"},
			want: telemetry.ErrInvalidEndpointVariable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)

			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			require.ErrorIs(t, startErr(), tt.want)
		})
	}
}

func TestExporterNone(t *testing.T) {
	setup(t)
	t.Setenv("OTEL_TRACES_EXPORTER", "none")

	c := newCollector(t)

	run(t, &recorder{}, fx.Supply(telemetry.Config{Endpoint: c.URL}))

	assert.Empty(t, c.all())
}

// remoteParent returns a remote span context with flags.
func remoteParent(flags oteltrace.TraceFlags) *oteltrace.SpanContext {
	sc := oteltrace.NewSpanContext(oteltrace.SpanContextConfig{
		TraceID:    oteltrace.TraceID{0xab, 1},
		SpanID:     oteltrace.SpanID{0xcd, 2},
		TraceFlags: flags,
		Remote:     true,
	})

	return &sc
}
