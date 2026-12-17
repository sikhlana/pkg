package httphealth_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/http/httphealth"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/kernelrun"
)

// probe registers a runner that calls f with the module's Handler once the app has started, and returns f's result.
func probe(f func(ctx context.Context, h *httphealth.Handler) error) fx.Option {
	return kernelrun.ProvideRunner("probe", func(h *httphealth.Handler) kernelrun.Func {
		return func(ctx context.Context) error { return f(ctx, h) }
	})
}

func TestCheckerNotReadyBeforeTheServersServe(t *testing.T) {
	t.Parallel()

	var (
		status int
		body   readiness
	)

	err := run(t.Context(),
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard),
		provide("api", 0),
		provide("admin", 0),
		httpserver.ProvideRunner("api"),
		httpserver.ProvideRunner("admin"),
		probe(func(context.Context, *httphealth.Handler) error { return nil }),
		fx.Invoke(func(h *httphealth.Handler) {
			// Measured before the servers serve: their checks fail.
			status, body = ready(t, h, "/readyz")
		}),
	)

	require.NoError(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, status, "not ready before the servers serve")
	assert.Equal(t, map[string]string{
		"httpserver:api":   httpserver.ErrNotServing.Error(),
		"httpserver:admin": httpserver.ErrNotServing.Error(),
	}, body.Failures)
}

func TestCheckerReadyOnceEveryServerServes(t *testing.T) {
	t.Parallel()

	var (
		status int
		body   readiness
	)

	err := run(t.Context(),
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard),
		provide("api", 0),
		provide("admin", 0),
		httpserver.ProvideRunner("api"),
		httpserver.ProvideRunner("admin"),
		httphealth.ProvideCheck("db", func() httphealth.CheckFunc { return passing }),
		probe(func(_ context.Context, h *httphealth.Handler) error {
			// A runner starts alongside the servers, so give them a moment to take their listeners.
			deadline := time.Now().Add(5 * time.Second)

			for {
				status, body = ready(t, h, "/readyz")

				if status == http.StatusOK || time.Now().After(deadline) {
					return nil
				}

				time.Sleep(10 * time.Millisecond)
			}
		}),
	)

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status, body.Failures)
	assert.Empty(t, body.Failures)
}

func TestCheckerNotReadyWhileAServerDrains(t *testing.T) {
	t.Parallel()

	api := built(t, httpserver.Settings{DrainDelay: time.Second})
	h := httphealth.NewHandler(httphealth.HandlerParams{Checker: running(t, "api", api)})

	ctx, cancel := context.WithCancel(t.Context())
	done := serveIn(ctx, api)

	require.Eventually(t, func() bool {
		status, _ := serve(t, h, "/readyz")

		return status == http.StatusOK
	}, 5*time.Second, time.Millisecond, "ready while serving")

	cancel()

	require.Eventually(t, func() bool { return errors.Is(api.Ready(), httpserver.ErrDraining) },
		5*time.Second, time.Millisecond)

	status, body := ready(t, h, "/readyz")
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, map[string]string{"httpserver:api": httpserver.ErrDraining.Error()}, body.Failures)

	got, answer, err := fetch(t.Context(), api.Addr(), "/")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, got, "api still serves requests")
	assert.Equal(t, "api", answer)

	require.NoError(t, waitFor(t, done))
}

func TestCheckerIgnoresServersTheCommandDoesntRun(t *testing.T) {
	t.Parallel()

	var (
		status int
		body   readiness
	)

	err := run(t.Context(),
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard),
		provide("api", 0),
		provide("admin", 0),
		httpserver.ProvideRunner("api"),
		probe(func(_ context.Context, h *httphealth.Handler) error {
			require.Eventually(t, func() bool {
				status, body = ready(t, h, "/readyz")

				return status == http.StatusOK
			}, 5*time.Second, 10*time.Millisecond)

			return nil
		}),
	)

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status, "admin, never served, adds no failing check")
	assert.NotContains(t, body.Failures, "httpserver:admin")
}

func TestComponentNameAndVersion(t *testing.T) {
	t.Parallel()

	var h *httphealth.Handler

	app := fxtest.New(t,
		httphealth.Module,
		httphealth.WithComponentName("notary"),
		httphealth.WithComponentVersion("1.4.0"),
		fx.Populate(&h),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	_, body := ready(t, h, "/readyz")
	assert.Equal(t, "notary", body.Component.Name)
	assert.Equal(t, "1.4.0", body.Component.Version)
}

func TestComponentUnset(t *testing.T) {
	t.Parallel()

	var h *httphealth.Handler

	app := fxtest.New(t, httphealth.Module, fx.Populate(&h))
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	status, body := serve(t, h, "/readyz")
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, `"component":{"name":"","version":""}`)
}

func TestComponentThroughAsX(t *testing.T) {
	t.Parallel()

	var h *httphealth.Handler

	app := fxtest.New(t,
		httphealth.Module,
		fx.Provide(httphealth.AsComponentName(func() string { return "notary" })),
		fx.Provide(httphealth.AsComponentVersion(func() string { return "1.4.0" })),
		fx.Populate(&h),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	_, body := ready(t, h, "/readyz")
	assert.Equal(t, "notary", body.Component.Name)
	assert.Equal(t, "1.4.0", body.Component.Version)
}

// recording returns a tracer provider that records every span it ends.
func recording() (*tracetest.SpanRecorder, trace.TracerProvider) {
	spans := tracetest.NewSpanRecorder()

	return spans, sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
}

func TestTracingOffByDefault(t *testing.T) {
	t.Parallel()

	spans, tp := recording()

	var h *httphealth.Handler

	app := fxtest.New(t,
		httphealth.Module,
		fx.Supply(fx.Annotate(tp, fx.As(new(trace.TracerProvider)))),
		httphealth.ProvideCheck("db", func() httphealth.CheckFunc { return passing }),
		fx.Populate(&h),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	status, _ := serve(t, h, "/readyz")
	assert.Equal(t, http.StatusOK, status)
	assert.Empty(t, spans.Ended())
}

func TestTracingEnabled(t *testing.T) {
	t.Parallel()

	spans, tp := recording()

	var h *httphealth.Handler

	app := fxtest.New(t,
		httphealth.Module,
		fx.Supply(fx.Annotate(tp, fx.As(new(trace.TracerProvider)))),
		httphealth.WithTracing(),
		httphealth.ProvideCheck("db", func() httphealth.CheckFunc {
			return func(context.Context) error { return errors.New("connection refused") }
		}),
		fx.Populate(&h),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	status, _ := serve(t, h, "/readyz")
	require.Equal(t, http.StatusServiceUnavailable, status)

	ended := spans.Ended()

	var check, measurement sdktrace.ReadOnlySpan

	for _, s := range ended {
		if s.Name() == "db" {
			check = s
		}
	}

	require.NotNil(t, check, "a child span named for the check")

	for _, s := range ended {
		if s.SpanContext().SpanID() == check.Parent().SpanID() {
			measurement = s
		}
	}

	require.NotNil(t, measurement, "the check's span has a parent span for the measurement")
	assert.Equal(t, "connection refused", exception(check), "the span records the error")
}

// exception returns the message of the exception event a span recorded, or "" when it recorded none.
func exception(s sdktrace.ReadOnlySpan) string {
	for _, e := range s.Events() {
		if e.Name != semconv.ExceptionEventName {
			continue
		}

		for _, a := range e.Attributes {
			if a.Key == semconv.ExceptionMessageKey {
				return a.Value.AsString()
			}
		}
	}

	return ""
}

func TestTracingDisabledExplicitly(t *testing.T) {
	t.Parallel()

	spans, tp := recording()

	var h *httphealth.Handler

	app := fxtest.New(t,
		httphealth.Module,
		fx.Supply(fx.Annotate(tp, fx.As(new(trace.TracerProvider)))),
		httphealth.WithTracing(false),
		fx.Populate(&h),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	serve(t, h, "/readyz")
	assert.Empty(t, spans.Ended())
}

func TestTracingWithoutATracerProviderFailsStartup(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		httphealth.Module,
		httphealth.WithTracing(),
		fx.Invoke(func(*httphealth.Handler) {}),
	)

	require.ErrorIs(t, app.Err(), httphealth.ErrNoTracerProvider)

	_, err := httphealth.New(httphealth.Params{Tracing: true})
	require.ErrorIs(t, err, httphealth.ErrNoTracerProvider, "without fx too")
}
