package httproutertest_test

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httprouter"
	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
	"go.saifmahmud.name/pkg/testing/httproutertest"
)

func TestNewServesProductionWiring(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	rec := env.Do(t, http.MethodGet, "/sites", nil)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "api", rec.Header().Get("X-Served-By"), "the server's httpserver middleware runs")

	var sites []string

	env.Decode(t, rec, &sites)
	assert.Equal(t, []string{"a.test", "b.test"}, sites)
}

func TestNewAppliesAppPlugins(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}))

	rec := env.Do(t, http.MethodPost, "/sites", map[string]string{})

	require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
	assert.Equal(t, "validation_failed", env.Problem(t, rec).Code)
}

func TestNewResolvesClientIPThroughTrustedProxies(t *testing.T) {
	t.Parallel()

	var cfg apiConfig

	cfg.API.TrustedProxies = clientip.TrustedProxies{Additional: []string{"10.0.0.0/8"}}

	env := httproutertest.New(t, "api", apiApp(cfg))

	rec := env.Do(t, http.MethodGet, "/ip", nil,
		httproutertest.WithRemoteAddr("10.1.2.3:1234"),
		httproutertest.WithHeader("X-Forwarded-For", "203.0.113.7"),
	)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "203.0.113.7", rec.Body.String())

	untrusted := env.Do(t, http.MethodGet, "/ip", nil,
		httproutertest.WithRemoteAddr("198.51.100.9:1234"),
		httproutertest.WithHeader("X-Forwarded-For", "203.0.113.7"),
	)

	assert.Equal(t, "198.51.100.9", untrusted.Body.String(), "an untrusted remote address is the client")
}

func TestNewBindsNoSocket(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig

	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	t.Cleanup(func() { _ = l.Close() })

	var cfg apiConfig

	cfg.API.Host = "127.0.0.1"
	cfg.API.Port = l.Addr().(*net.TCPAddr).Port

	env := httproutertest.New(t, "api", apiApp(cfg))

	rec := env.Do(t, http.MethodGet, "/sites", nil)

	assert.Equal(t, http.StatusOK, rec.Code, "port %s is in use, yet the server answers", strconv.Itoa(cfg.API.Port))
}

func TestNewStopsTheAppWhenTheTestEnds(t *testing.T) {
	// The subtest must run to its end, cleanup included, before the stop is checked, so it isn't parallel, and
	// tparallel then keeps the parent sequential too.
	var started, stopped bool

	t.Run("harness", func(t *testing.T) {
		httproutertest.New(t, "api", apiApp(apiConfig{}), fx.Invoke(func(lc fx.Lifecycle) {
			lc.Append(fx.Hook{
				OnStart: func(context.Context) error {
					started = true

					return nil
				},
				OnStop: func(context.Context) error {
					stopped = true

					return nil
				},
			})
		}))

		assert.True(t, started, "the app is started before requests")
		assert.False(t, stopped, "the app runs while the test does")
	})

	assert.True(t, stopped, "the app is stopped when the test ends")
}

func TestNewFailsForAnUnknownServer(t *testing.T) {
	t.Parallel()

	msg := expectFailure(t, func(tb testing.TB) {
		httproutertest.New(tb, "admin", apiApp(apiConfig{}))
	})

	assert.Contains(t, msg, "httpserver:server:admin")
}

func TestNewFailsOnAMissingDependency(t *testing.T) {
	t.Parallel()

	msg := expectFailure(t, func(tb testing.TB) {
		httproutertest.New(tb, "api", appModules(), apiModule, fx.Supply(apiConfig{}))
	})

	assert.Contains(t, msg, "missing type: httproutertest_test.store")
}

func TestNewServesTheNamedServerAmongOthers(t *testing.T) {
	t.Parallel()

	env := httproutertest.New(t, "api", apiApp(apiConfig{}),
		httprouter.ProvideServer("admin", func() httprouter.Config { return httprouter.Config{} }, inspect),
		fx.Invoke(fx.Annotate(func(*httpserver.Server) {}, fx.ParamTags(httpserver.NameTag("admin")))),
	)

	rec := env.Do(t, http.MethodGet, "/sites", nil)

	assert.Equal(t, http.StatusOK, rec.Code, "the api server answers, though admin was built too")
}

func TestNewComposesWithTheAppsProviderDecoration(t *testing.T) {
	t.Parallel()

	var drainDelays []time.Duration

	env := httproutertest.New(t, "api", apiApp(apiConfig{}),
		// As httphealth's README has an app add its drain delay, at the root.
		fx.Decorate(func(p httpserver.Provider) httpserver.Provider {
			return func(cfg httpserver.Config, h http.Handler, opts ...httpserver.Option) (*httpserver.Server, error) {
				drainDelays = append(drainDelays, time.Second)

				return p(cfg, h, append(opts, httpserver.WithDrainDelay(time.Second))...)
			}
		}),
	)

	assert.Equal(t, []time.Duration{time.Second}, drainDelays, "the app's decoration builds the server")

	rec := env.Do(t, http.MethodGet, "/sites", nil)

	assert.Equal(t, http.StatusOK, rec.Code, "the harness still serves the handler it captured")
	assert.Equal(t, "api", rec.Header().Get("X-Served-By"))
}

func TestNewFailsForAServerBuiltAroundTheProvider(t *testing.T) {
	t.Parallel()

	msg := expectFailure(t, func(tb testing.TB) {
		httproutertest.New(tb, "api", appModules(),
			fx.Module("rogue",
				fx.Decorate(func() httpserver.Provider { return httpserver.NewProvider(httpserver.ProviderParams{}) }),
				apiModule,
			),
			fx.Supply(apiConfig{}),
			fx.Supply(fx.Annotate(fakeStore{}, fx.As(new(store)))),
		)
	})

	assert.Contains(t, msg, `server "api" wasn't built through httpserver.Provider`)
}

// recordingTracer returns a tracer provider that keeps the spans it ends, and an option supplying it to the graph as
// telemetry's module provides it.
func recordingTracer(t *testing.T) (*tracetest.SpanRecorder, fx.Option) {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))

	t.Cleanup(func() { _ = tp.Shutdown(context.WithoutCancel(t.Context())) })

	return spans, fx.Supply(fx.Annotate(tp, fx.As(new(trace.TracerProvider))))
}

func TestNewServesTheServersTelemetry(t *testing.T) {
	t.Parallel()

	spans, tracer := recordingTracer(t)
	env := httproutertest.New(t, "api", apiApp(apiConfig{}), tracer)

	rec := env.Do(t, http.MethodGet, "/users/42", nil)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	ended := spans.Ended()
	require.Len(t, ended, 1)
	assert.Equal(t, trace.SpanKindServer, ended[0].SpanKind())
	assert.Equal(t, "GET /users/:id", ended[0].Name())
}

func TestNewServesAPublicServersOwnTrace(t *testing.T) {
	t.Parallel()

	const callerTraceID = "4bf92f3577b34da6a3ce929b0e0e4736"

	var cfg apiConfig

	cfg.API.PublicEndpoint = true

	spans, tracer := recordingTracer(t)
	env := httproutertest.New(t, "api", apiApp(cfg), tracer,
		fx.Supply(fx.Annotate(propagation.TraceContext{}, fx.As(new(propagation.TextMapPropagator)))),
	)

	rec := env.Do(t, http.MethodGet, "/sites", nil,
		httproutertest.WithHeader("Traceparent", "00-"+callerTraceID+"-00f067aa0ba902b7-01"),
	)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	ended := spans.Ended()
	require.Len(t, ended, 1)
	assert.NotEqual(t, callerTraceID, ended[0].SpanContext().TraceID().String())
}

func TestNewPutsTheTrustedClientAddressOnTheSpan(t *testing.T) {
	t.Parallel()

	var cfg apiConfig

	cfg.API.TrustedProxies = clientip.TrustedProxies{Additional: []string{"10.0.0.0/8"}}

	spans, tracer := recordingTracer(t)
	env := httproutertest.New(t, "api", apiApp(cfg), tracer)

	rec := env.Do(t, http.MethodGet, "/sites", nil,
		httproutertest.WithRemoteAddr("10.1.2.3:1234"),
		// otelhttp alone would record the first entry, 203.0.113.7.
		httproutertest.WithHeader("X-Forwarded-For", "203.0.113.7, 198.51.100.4"),
	)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	ended := spans.Ended()
	require.Len(t, ended, 1)

	var got string

	for _, a := range ended[0].Attributes() {
		if a.Key == semconv.ClientAddressKey {
			got = a.Value.AsString()
		}
	}

	assert.Equal(t, "198.51.100.4", got)
}
