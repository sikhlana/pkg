package httphealth_test

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/http/httphealth"
	"go.saifmahmud.name/pkg/http/httpserver"
)

// database stands in for a client a check takes, counting how often it's built.
type database struct{}

// counted provides a *database counting its builds in built, and the check db, taking it and counting its
// constructor's calls in calls.
func counted(built, calls *atomic.Int32) fx.Option {
	return fx.Options(
		fx.Provide(func() *database {
			built.Add(1)

			return &database{}
		}),
		httphealth.ProvideCheck("db", func(*database) httphealth.CheckFunc {
			calls.Add(1)

			return passing
		}),
	)
}

func TestModuleBuildsNoCheckWhereNothingServesTheProbes(t *testing.T) {
	t.Parallel()

	var built, calls atomic.Int32

	err := run(t.Context(),
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard),
		counted(&built, &calls),
		idle,
	)

	require.NoError(t, err)
	assert.Zero(t, calls.Load(), "the check's constructor didn't run")
	assert.Zero(t, built.Load(), "the check's dependency wasn't built")
}

func TestModuleBuildsNoCheckWhereAServerRunsWithoutTheProbes(t *testing.T) {
	t.Parallel()

	var built, calls atomic.Int32

	_, cancel, result := background(t, false,
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard),
		counted(&built, &calls),
		provide("api", 0),
		httpserver.ProvideRunner("api"),
	)

	cancel()
	require.NoError(t, waitFor(t, result))
	assert.Zero(t, calls.Load(), "the check's constructor didn't run")
	assert.Zero(t, built.Load(), "the check's dependency wasn't built")
}

func TestModuleServerTakesItsSettingsFromConfig(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig

	free, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	port := free.Addr().(*net.TCPAddr).Port
	require.NoError(t, free.Close())

	var s *httpserver.Server

	app := fxtest.New(t,
		httphealth.Module,
		fx.Supply(httphealth.Config{Host: "127.0.0.1", Port: port}),
		fx.Invoke(fx.Annotate(func(hs *httpserver.Server) { s = hs }, fx.ParamTags(httphealth.BuiltServer))),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	require.NoError(t, s.Listen(t.Context()))
	t.Cleanup(func() { _ = s.Close() })

	assert.Equal(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), s.Addr().String())
}

func TestModuleServerServesWithHTTPServersDefaults(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("waits out httpserver's default read header timeout")
	}

	s, cancel, result := background(t, true, httphealth.Module, fx.Supply(discard, healthConfig()),
		httphealth.ProvideRunner())

	var d net.Dialer

	conn, err := d.DialContext(t.Context(), "tcp", s.Health.Addr().String())
	require.NoError(t, err)

	t.Cleanup(func() { _ = conn.Close() })

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*httpserver.DefaultReadHeaderTimeout)))

	start := time.Now()

	// Headers that never end: the server closes the connection once its read header timeout passes.
	_, err = io.WriteString(conn, "GET /healthz HTTP/1.1\r\nHost: health\r\n")
	require.NoError(t, err)

	_, err = io.ReadAll(conn)
	require.NoError(t, err)

	elapsed := time.Since(start)
	assert.GreaterOrEqual(t, elapsed, httpserver.DefaultReadHeaderTimeout-500*time.Millisecond)
	assert.Less(t, elapsed, httpserver.DefaultReadHeaderTimeout+3*time.Second)

	cancel()
	require.NoError(t, waitFor(t, result))
}

func TestModuleConfigHoldsNoDeveloperKeys(t *testing.T) {
	t.Parallel()

	keys := configKeys(reflect.TypeFor[httphealth.Config](), "")

	assert.Subset(t, keys, []string{"host", "port", "shutdown_timeout", "tls.enabled", "public_endpoint"})

	for _, key := range []string{"read_timeout", "read_header_timeout", "write_timeout", "idle_timeout"} {
		assert.NotContains(t, keys, key)
	}
}

func TestModuleConfigValidatesUnderItsKey(t *testing.T) {
	t.Parallel()

	type app struct {
		Health httphealth.Config `mapstructure:"health"`
	}

	err := configvalidator.Validate(&app{Health: httphealth.Config{Config: httpserver.Config{Port: 70000}}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "health.port")
}

func TestModuleInvalidConfigFailsStartupWhereTheServerRuns(t *testing.T) {
	t.Parallel()

	err := run(t.Context(),
		httphealth.Module,
		fx.Supply(httphealth.Config{Host: "127.0.0.1", Port: 70000}),
		httphealth.ProvideRunner(),
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "port")
}

func TestModuleAppWideDecorationsDontReachTheHealthServer(t *testing.T) {
	t.Parallel()

	var wrapped atomic.Int32

	s, cancel, result := background(t, true,
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard, healthConfig()),
		provide("api", 0),
		httpserver.ProvideRunner("api"),
		httphealth.ProvideRunner(),
		fx.Decorate(func(p httpserver.Provider) httpserver.Provider {
			return func(spec httpserver.Spec, opts ...httpserver.Option) (*httpserver.Server, error) {
				h := spec.Handler
				spec.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					wrapped.Add(1)
					h.ServeHTTP(w, r)
				})

				return p(spec, opts...)
			}
		}),
	)

	status, _, err := fetch(t.Context(), s.Health.Addr(), "/healthz")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status)
	assert.Zero(t, wrapped.Load(), "the health server's request skipped the wrap")

	_, _, err = fetch(t.Context(), s.API.Addr(), "/")
	require.NoError(t, err)
	assert.Equal(t, int32(1), wrapped.Load(), "the decoration reaches the app's own server")

	cancel()
	require.NoError(t, waitFor(t, result))
}

func TestModuleTelemetryInTheAppDoesntReachTheHealthServer(t *testing.T) {
	t.Parallel()

	spans, tp := recording()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	s, cancel, result := background(t, true,
		httpserver.Module,
		httphealth.Module,
		fx.Supply(discard, healthConfig()),
		fx.Supply(
			fx.Annotate(tp, fx.As(new(trace.TracerProvider))),
			fx.Annotate(metric.MeterProvider(mp), fx.As(new(metric.MeterProvider))),
		),
		provide("api", 0),
		httpserver.ProvideRunner("api"),
		httphealth.ProvideRunner(),
	)

	for _, path := range []string{"/healthz", "/readyz"} {
		status, _, err := fetch(t.Context(), s.Health.Addr(), path)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, status)
	}

	assert.Empty(t, spans.Ended(), "no server span for a probe")
	assert.Zero(t, serverRequests(t, reader), "no server metric for a probe")

	_, _, err := fetch(t.Context(), s.API.Addr(), "/")
	require.NoError(t, err)

	assert.Len(t, spans.Ended(), 1, "the app's own server is instrumented")
	assert.Equal(t, uint64(1), serverRequests(t, reader))

	cancel()
	require.NoError(t, waitFor(t, result))
}

// serverRequests returns how many requests http.server.request.duration has recorded, across every series.
func serverRequests(t *testing.T, reader *sdkmetric.ManualReader) uint64 {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, reader.Collect(t.Context(), &rm))

	var n uint64

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if hist, isHistogram := m.Data.(metricdata.Histogram[float64]); isHistogram &&
				m.Name == "http.server.request.duration" {
				for _, dp := range hist.DataPoints {
					n += dp.Count
				}
			}
		}
	}

	return n
}

// syncBuffer is a buffer safe for concurrent writes and reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func TestModuleHealthServerRecordsCarryItsName(t *testing.T) {
	t.Parallel()

	var out syncBuffer

	_, cancel, result := background(t, true,
		httphealth.Module,
		fx.Supply(slog.New(slog.NewJSONHandler(&out, nil)), healthConfig()),
		httphealth.ProvideRunner(),
	)

	cancel()
	require.NoError(t, waitFor(t, result))
	assert.Contains(t, out.String(), `"msg":"http server listening","server":"httphealth"`)
}

func TestModuleMiddlewareCantTargetTheHealthServer(t *testing.T) {
	t.Parallel()

	app := fx.New(
		fx.NopLogger,
		httpserver.Module,
		httphealth.Module,
		fx.Supply(healthConfig()),
		httpserver.ProvideMiddleware(httphealth.DefaultRunnerName, func() httpserver.Middleware { return nil }),
		httphealth.ProvideRunner(),
	)

	require.ErrorIs(t, app.Err(), httpserver.ErrUnknownServer)
}

func TestModuleWorksWithoutALogger(t *testing.T) {
	t.Parallel()

	_, cancel, result := background(t, true, httphealth.Module, fx.Supply(healthConfig()), httphealth.ProvideRunner())

	cancel()
	require.NoError(t, waitFor(t, result))
}
