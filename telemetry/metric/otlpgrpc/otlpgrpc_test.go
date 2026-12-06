package otlpgrpc_test

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	otelmetric "go.opentelemetry.io/otel/metric"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"go.saifmahmud.name/pkg/telemetry"
	"go.saifmahmud.name/pkg/telemetry/metric"
	"go.saifmahmud.name/pkg/telemetry/metric/otlpgrpc"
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

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	c := &collector{}
	srv := grpc.NewServer()
	colmetricpb.RegisterMetricsServiceServer(srv, c)

	go func() { _ = srv.Serve(l) }()

	t.Cleanup(srv.Stop)

	return c, "http://" + l.Addr().String()
}

// setup empties the variables the test depends on and restores OpenTelemetry's error handler after it.
func setup(t *testing.T) {
	t.Helper()

	for _, name := range []string{
		"OTEL_SDK_DISABLED", "OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT",
		"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_METRICS_HEADERS", "OTEL_EXPORTER_OTLP_INSECURE",
		"OTEL_EXPORTER_OTLP_METRICS_INSECURE", "OTEL_EXPORTER_OTLP_PROTOCOL", "OTEL_EXPORTER_OTLP_METRICS_PROTOCOL",
		"OTEL_METRICS_EXPORTER", "OTEL_METRIC_EXPORT_INTERVAL", "OTEL_METRIC_EXPORT_TIMEOUT",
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
	assert.Equal(t, []string{"served"}, metrics)
	assert.Equal(t, []string{"Bearer x"}, authorization)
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
