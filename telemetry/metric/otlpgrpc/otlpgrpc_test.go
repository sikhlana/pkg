package otlpgrpc_test

import (
	"context"
	"encoding/pem"
	"errors"
	"log/slog"
	"net"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	otelmetric "go.opentelemetry.io/otel/metric"
	oteltrace "go.opentelemetry.io/otel/trace"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/telemetry"
	"go.saifmahmud.name/pkg/telemetry/metric"
	"go.saifmahmud.name/pkg/telemetry/metric/otlpgrpc"
	"go.saifmahmud.name/pkg/telemetry/trace"
	traceotlpgrpc "go.saifmahmud.name/pkg/telemetry/trace/otlpgrpc"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

// collector is an in-process OTLP gRPC metrics service that keeps the metric names and metadata it receives.
type collector struct {
	colmetricpb.UnimplementedMetricsServiceServer

	mu            sync.Mutex
	metrics       []string
	authorization []string
}

func (c *collector) Export(
	ctx context.Context, req *colmetricpb.ExportMetricsServiceRequest,
) (*colmetricpb.ExportMetricsServiceResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)

	c.mu.Lock()
	defer c.mu.Unlock()

	c.authorization = append(c.authorization, md.Get("authorization")...)

	for _, rm := range req.GetResourceMetrics() {
		for _, sm := range rm.GetScopeMetrics() {
			for _, m := range sm.GetMetrics() {
				c.metrics = append(c.metrics, m.GetName())
			}
		}
	}

	return &colmetricpb.ExportMetricsServiceResponse{}, nil
}

// received returns the metric names and authorization values received so far.
func (c *collector) received() ([]string, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.metrics), slices.Clone(c.authorization)
}

// newCollector serves a collector on 127.0.0.1:0 until the test ends, and returns it with its http:// endpoint.
func newCollector(t *testing.T) (*collector, string) {
	t.Helper()

	c, addr := serve(t)

	return c, "http://" + addr
}

// newTLSCollector serves a collector as newCollector does, over TLS, and returns it with its https:// endpoint and the
// CA to verify it with.
func newTLSCollector(t *testing.T) (*collector, string, configvalue.Bytes) {
	t.Helper()

	// httptest's own certificate is valid for 127.0.0.1 and is its own CA.
	certs := httptest.NewTLSServer(nil)
	t.Cleanup(certs.Close)

	c, addr := serve(t, grpc.Creds(credentials.NewServerTLSFromCert(&certs.TLS.Certificates[0])))
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certs.Certificate().Raw})

	return c, "https://" + addr, configvalue.Literal(ca)
}

// serve serves a collector with opts on 127.0.0.1:0 until the test ends, and returns it with its address.
func serve(t *testing.T, opts ...grpc.ServerOption) (*collector, string) {
	t.Helper()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	c := &collector{}
	srv := grpc.NewServer(opts...)
	colmetricpb.RegisterMetricsServiceServer(srv, c)

	go func() { _ = srv.Serve(l) }()

	t.Cleanup(srv.Stop)

	return c, l.Addr().String()
}

// setup empties the variables the test depends on and restores OpenTelemetry's error handler after it.
func setup(t *testing.T) {
	t.Helper()

	for _, name := range []string{
		"OTEL_SDK_DISABLED", "OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT",
		"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_METRICS_HEADERS", "OTEL_EXPORTER_OTLP_INSECURE",
		"OTEL_EXPORTER_OTLP_METRICS_INSECURE", "OTEL_EXPORTER_OTLP_PROTOCOL", "OTEL_EXPORTER_OTLP_METRICS_PROTOCOL",
		"OTEL_METRICS_EXPORTER", "OTEL_METRIC_EXPORT_INTERVAL", "OTEL_METRIC_EXPORT_MAX_BATCH_SIZE",
		"OTEL_METRIC_EXPORT_TIMEOUT", "OTEL_GO_X_RUNTIME_METRICS_OPTIN", "OTEL_EXPORTER_OTLP_TIMEOUT",
		"OTEL_EXPORTER_OTLP_METRICS_TIMEOUT", "OTEL_EXPORTER_OTLP_TRACES_TIMEOUT", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
		"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", "OTEL_TRACES_EXPORTER", "OTEL_TRACES_SAMPLER", "OTEL_BSP_EXPORT_TIMEOUT",
		"OTEL_BSP_MAX_QUEUE_SIZE",
	} {
		t.Setenv(name, "")
	}

	// A discarding sink, installed first so it's uninstalled last, keeps OpenTelemetry's complaints about the restore
	// below out of standard error.
	t.Cleanup(telemetry.InstallErrorSink(slog.New(slog.DiscardHandler)))

	handler := otel.GetErrorHandler()

	t.Cleanup(func() { otel.SetErrorHandler(handler) })
}

func TestExportsOverGRPC(t *testing.T) {
	setup(t)

	c, endpoint := newCollector(t)

	var mp otelmetric.MeterProvider

	app := fxtest.New(t,
		telemetry.Module,
		metric.Module,
		otlpgrpc.ProvideExporter(),
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Supply(telemetry.Config{Endpoint: endpoint, Headers: map[string]string{"authorization": "Bearer x"}}),
		fx.Populate(&mp),
	)
	app.RequireStart()

	counter, err := mp.Meter("test").Int64Counter("served")
	require.NoError(t, err)

	counter.Add(t.Context(), 1)

	app.RequireStop()

	metrics, authorization := c.received()
	assert.Contains(t, metrics, "served")
	assert.Equal(t, []string{"Bearer x"}, authorization)
}

func TestTLSToAPrivateCA(t *testing.T) {
	setup(t)
	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "1000")

	c, endpoint, ca := newTLSCollector(t)

	var mp otelmetric.MeterProvider

	app := fxtest.New(t,
		telemetry.Module,
		metric.Module,
		otlpgrpc.ProvideExporter(),
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Supply(telemetry.Config{Endpoint: endpoint, TLS: tlsconfig.ClientConfig{Enabled: true, CA: ca}}),
		fx.Populate(&mp),
	)
	app.RequireStart()

	counter, err := mp.Meter("test").Int64Counter("served")
	require.NoError(t, err)

	counter.Add(t.Context(), 1)

	app.RequireStop()

	metrics, _ := c.received()
	assert.Contains(t, metrics, "served")
}

func TestRuntimeMetricsOverGRPC(t *testing.T) {
	setup(t)

	c, endpoint := newCollector(t)

	app := fxtest.New(t,
		telemetry.Module,
		metric.Module,
		otlpgrpc.ProvideExporter(),
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Supply(telemetry.Config{Endpoint: endpoint}),
	)
	app.RequireStart()
	app.RequireStop()

	metrics, _ := c.received()
	assert.Subset(t, metrics, []string{"go.goroutine.count", "go.schedule.duration"})
}

func TestDeadCollectorWhileTracesExportToo(t *testing.T) {
	setup(t)

	// Each span is an export of its own, and together they take 4 seconds to fail, longer than the app has to stop.
	const spans = 20

	t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "200")
	t.Setenv("OTEL_BSP_MAX_EXPORT_BATCH_SIZE", "1")

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	endpoint := "http://" + l.Addr().String()
	require.NoError(t, l.Close())

	var tp oteltrace.TracerProvider

	app := fxtest.New(t,
		telemetry.Module,
		metric.Module,
		trace.Module,
		otlpgrpc.ProvideExporter(),
		traceotlpgrpc.ProvideExporter(),
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Supply(telemetry.Config{Endpoint: endpoint}),
		fx.Populate(&tp),
	)
	app.RequireStart()

	for range spans {
		_, span := tp.Tracer("test").Start(t.Context(), "served")
		span.End()
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	require.NoError(t, app.Stop(ctx))
}

func TestProtocolMustBeGRPC(t *testing.T) {
	setup(t)
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL", "http/protobuf")

	_, endpoint := newCollector(t)

	app := fx.New(
		fx.NopLogger,
		telemetry.Module,
		metric.Module,
		otlpgrpc.ProvideExporter(),
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Supply(telemetry.Config{Endpoint: endpoint}),
		fx.Invoke(func(otelmetric.MeterProvider) {}),
	)

	require.ErrorIs(t, app.Err(), telemetry.ErrUnsupportedProtocol)
}

func TestLaterConstructorFails(t *testing.T) {
	setup(t)

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	t.Cleanup(func() { _ = l.Close() })

	var accepted atomic.Int32

	go func() {
		for {
			conn, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			accepted.Add(1)

			_ = conn.Close()
		}
	}()

	errLater := errors.New("a later constructor failed")

	app := fx.New(
		fx.NopLogger,
		telemetry.Module,
		metric.Module,
		otlpgrpc.ProvideExporter(),
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Supply(telemetry.Config{Endpoint: "http://" + l.Addr().String()}),
		fx.Invoke(func(otelmetric.MeterProvider) error { return errLater }),
	)

	// The gRPC client holds idle goroutines from when it's built, which the spec allows, so only the connection is
	// checked.
	require.ErrorIs(t, app.Err(), errLater)
	assert.Zero(t, accepted.Load(), "no connection attempted")
}
