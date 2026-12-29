package metric_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	otelmetric "go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metricpb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"google.golang.org/protobuf/proto"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/telemetry"
	"go.saifmahmud.name/pkg/telemetry/metric"
	"go.saifmahmud.name/pkg/telemetry/trace"
)

// otelVars are every OpenTelemetry variable the module or the SDK reads that a test could trip over.
var otelVars = []string{
	"OTEL_SDK_DISABLED",
	"OTEL_SERVICE_NAME",
	"OTEL_RESOURCE_ATTRIBUTES",
	"OTEL_EXPORTER_OTLP_ENDPOINT",
	"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
	"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT",
	"OTEL_EXPORTER_OTLP_HEADERS",
	"OTEL_EXPORTER_OTLP_METRICS_HEADERS",
	"OTEL_EXPORTER_OTLP_CERTIFICATE",
	"OTEL_EXPORTER_OTLP_METRICS_CERTIFICATE",
	"OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE",
	"OTEL_EXPORTER_OTLP_METRICS_CLIENT_CERTIFICATE",
	"OTEL_EXPORTER_OTLP_CLIENT_KEY",
	"OTEL_EXPORTER_OTLP_METRICS_CLIENT_KEY",
	"OTEL_EXPORTER_OTLP_INSECURE",
	"OTEL_EXPORTER_OTLP_METRICS_INSECURE",
	"OTEL_EXPORTER_OTLP_PROTOCOL",
	"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL",
	"OTEL_EXPORTER_OTLP_METRICS_PROTOCOL",
	"OTEL_EXPORTER_OTLP_TIMEOUT",
	"OTEL_EXPORTER_OTLP_METRICS_TIMEOUT",
	"OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE",
	"OTEL_METRIC_EXPORT_INTERVAL",
	"OTEL_METRIC_EXPORT_MAX_BATCH_SIZE",
	"OTEL_METRIC_EXPORT_TIMEOUT",
	"OTEL_METRICS_EXPORTER",
	"OTEL_TRACES_EXPORTER",
	"OTEL_TRACES_SAMPLER",
	"OTEL_TRACES_SAMPLER_ARG",
	"OTEL_BSP_EXPORT_TIMEOUT",
	"OTEL_BSP_MAX_QUEUE_SIZE",
	"OTEL_BSP_MAX_EXPORT_BATCH_SIZE",
	"OTEL_GO_X_RUNTIME_METRICS_OPTIN",
}

// runtimeMetrics are the Go runtime metrics exported by default, whatever the process's settings.
var runtimeMetrics = []string{
	"go.memory.used",
	"go.memory.allocated",
	"go.memory.allocations",
	"go.memory.gc.goal",
	"go.goroutine.count",
	"go.processor.limit",
	"go.config.gogc",
	"go.schedule.duration",
}

// gcMetrics are the Go runtime metrics exported only when OTEL_GO_X_RUNTIME_METRICS_OPTIN names them.
var gcMetrics = []string{"go.memory.gc.cycles", "go.cpu.time", "go.memory.gc.pause.duration"}

// temporalities are the OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE values export tests run under, with the
// temporality a counter is then exported with.
var temporalities = []struct {
	name       string
	preference string
	want       metricpb.AggregationTemporality
}{
	{name: "cumulative", preference: "", want: metricpb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE},
	{name: "delta", preference: "delta", want: metricpb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA},
}

// setup empties every variable in otelVars and restores OpenTelemetry's globals after the test, so neither the
// developer's shell nor another test can change its outcome.
func setup(t *testing.T) {
	t.Helper()

	for _, name := range otelVars {
		t.Setenv(name, "")
	}

	// A discarding sink, installed first so it's uninstalled last, keeps OpenTelemetry's complaints about the restore
	// below out of standard error.
	t.Cleanup(telemetry.InstallErrorSink(slog.New(slog.DiscardHandler)))

	handler := otel.GetErrorHandler()
	tp := otel.GetTracerProvider()            //nolint:forbidigo // the test restores the global it may change
	mp := otel.GetMeterProvider()             //nolint:forbidigo // the test restores the global it may change
	propagator := otel.GetTextMapPropagator() //nolint:forbidigo // the test restores the global it may change

	t.Cleanup(func() {
		otel.SetErrorHandler(handler)
		otel.SetTracerProvider(tp)            //nolint:forbidigo // restores the global the test may change
		otel.SetMeterProvider(mp)             //nolint:forbidigo // restores the global the test may change
		otel.SetTextMapPropagator(propagator) //nolint:forbidigo // restores the global the test may change
	})
}

// point is a counter's data point in an export request.
type point struct {
	Value       int64
	Temporality metricpb.AggregationTemporality
}

// request is an export request a collector received. Counters, Histograms and Resource are filled only for metrics.
type request struct {
	Path       string
	Header     http.Header
	Counters   map[string]point
	Histograms []string
	Resource   map[string]string
}

// collector is an OTLP HTTP collector on 127.0.0.1 that keeps every export request it receives, for any signal.
type collector struct {
	*httptest.Server

	mu       sync.Mutex
	requests []request
}

// newCollector starts a plaintext collector, closed when the test ends.
func newCollector(t *testing.T) *collector {
	t.Helper()

	c := &collector{}
	c.Server = httptest.NewServer(http.HandlerFunc(c.handle))

	t.Cleanup(c.Close)

	return c
}

// newTLSCollector starts a collector serving cert over TLS, closed when the test ends.
func newTLSCollector(t *testing.T, cert tls.Certificate) *collector {
	t.Helper()

	c := &collector{}
	c.Server = httptest.NewUnstartedServer(http.HandlerFunc(c.handle))
	c.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	c.StartTLS()

	t.Cleanup(c.Close)

	return c
}

func (c *collector) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	req := request{Path: r.URL.Path, Header: r.Header.Clone()}

	if r.URL.Path == "/v1/metrics" {
		var export colmetricpb.ExportMetricsServiceRequest

		if unmarshalErr := proto.Unmarshal(body, &export); unmarshalErr != nil {
			http.Error(w, unmarshalErr.Error(), http.StatusBadRequest)

			return
		}

		req.Counters, req.Histograms, req.Resource = counters(&export)
	}

	c.mu.Lock()
	c.requests = append(c.requests, req)
	c.mu.Unlock()

	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(http.StatusOK)
}

// all returns the requests received so far.
func (c *collector) all() []request {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.requests)
}

// metrics returns the metrics export requests received so far.
func (c *collector) metrics() []request {
	return slices.DeleteFunc(c.all(), func(r request) bool { return r.Path != "/v1/metrics" })
}

// traces returns the trace export requests received so far.
func (c *collector) traces() []request {
	return slices.DeleteFunc(c.all(), func(r request) bool { return r.Path != "/v1/traces" })
}

// served returns the points of the counter named served received so far, in order.
func (c *collector) served() []point {
	var points []point

	for _, r := range c.metrics() {
		if p, ok := r.Counters["served"]; ok {
			points = append(points, p)
		}
	}

	return points
}

// names returns the names of the sums and histograms received so far.
func (c *collector) names() []string {
	var names []string

	for _, r := range c.metrics() {
		names = slices.AppendSeq(names, maps.Keys(r.Counters))
		names = append(names, r.Histograms...)
	}

	return names
}

// counters returns the sum data points in an export request by metric name, each the sum of its points, the names of
// its histograms, and the first resource's attributes.
func counters(export *colmetricpb.ExportMetricsServiceRequest) (map[string]point, []string, map[string]string) {
	out := make(map[string]point)
	res := make(map[string]string)

	var histograms []string

	for i, rm := range export.GetResourceMetrics() {
		if i == 0 {
			for _, kv := range rm.GetResource().GetAttributes() {
				res[kv.GetKey()] = kv.GetValue().GetStringValue()
			}
		}

		for _, sm := range rm.GetScopeMetrics() {
			for _, m := range sm.GetMetrics() {
				switch {
				case m.GetSum() != nil:
					out[m.GetName()] = total(m.GetSum())
				case m.GetHistogram() != nil:
					histograms = append(histograms, m.GetName())
				}
			}
		}
	}

	return out, histograms, res
}

// total returns sum's data points added up.
func total(sum *metricpb.Sum) point {
	p := point{Temporality: sum.GetAggregationTemporality()}

	for _, dp := range sum.GetDataPoints() {
		p.Value += dp.GetAsInt()
	}

	return p
}

// run starts an app with the telemetry and metric modules, a logger over rec and opts, adds 1 to a counter named
// served, then stops the app, which exports it.
func run(t *testing.T, rec *recorder, opts ...fx.Option) {
	t.Helper()

	var mp otelmetric.MeterProvider

	app := fxtest.New(t, append([]fx.Option{
		telemetry.Module,
		metric.Module,
		fx.Supply(slog.New(rec)),
		fx.Populate(&mp),
	}, opts...)...)
	app.RequireStart()

	count(t, mp)

	app.RequireStop()
}

// count adds 1 to the counter named served on mp.
func count(t *testing.T, mp otelmetric.MeterProvider) {
	t.Helper()

	counter, err := mp.Meter("test").Int64Counter("served")
	require.NoError(t, err)

	counter.Add(t.Context(), 1)
}

// buildErr builds an app with the telemetry and metric modules and opts, and returns its construction error.
func buildErr(opts ...fx.Option) error {
	app := fx.New(append([]fx.Option{
		fx.NopLogger,
		telemetry.Module,
		metric.Module,
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Invoke(func(otelmetric.MeterProvider) {}),
	}, opts...)...)

	return app.Err()
}

// closedPort returns the address of a port on 127.0.0.1 that nothing listens on.
func closedPort(t *testing.T) string {
	t.Helper()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	addr := l.Addr().String()
	require.NoError(t, l.Close())

	return addr
}

// listener is a TCP listener on 127.0.0.1 that accepts connections, counts them and never answers, until the test
// ends.
type listener struct {
	net.Listener

	accepted atomic.Int32
}

// newListener starts a listener, closed with every connection it accepted when the test ends.
func newListener(t *testing.T) *listener {
	t.Helper()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	ln := &listener{Listener: l}

	var (
		mu    sync.Mutex
		conns []net.Conn
	)

	go func() {
		for {
			conn, acceptErr := l.Accept()
			if acceptErr != nil {
				return
			}

			ln.accepted.Add(1)

			mu.Lock()

			conns = append(conns, conn)
			mu.Unlock()
		}
	}()

	t.Cleanup(func() {
		_ = l.Close()

		mu.Lock()
		defer mu.Unlock()

		for _, conn := range conns {
			_ = conn.Close()
		}
	})

	return ln
}

// endpoint returns the listener's http:// URL.
func (l *listener) endpoint() string {
	return "http://" + l.Addr().String()
}

// moduleGoroutines returns the stacks of running goroutines inside the metric SDK, the OTLP metric exporters or gRPC.
func moduleGoroutines(t *testing.T) []string {
	t.Helper()

	var buf bytes.Buffer

	require.NoError(t, pprof.Lookup("goroutine").WriteTo(&buf, 2))

	var found []string

	for stack := range strings.SplitSeq(buf.String(), "\n\n") {
		if strings.Contains(stack, "go.opentelemetry.io/otel/sdk/metric") ||
			strings.Contains(stack, "go.opentelemetry.io/otel/exporters/otlp/otlpmetric") ||
			strings.Contains(stack, "google.golang.org/grpc") {
			found = append(found, stack)
		}
	}

	return found
}

// transport hands an exporter's requests to collector in memory, after delay, and refuses them without one, as a port
// nothing listens on does. It lets a real exporter run in a synctest bubble, whose clock stands still during network I/O.
type transport struct {
	collector *collector
	delay     time.Duration
}

func (tr transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if tr.collector == nil {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	}

	select {
	case <-time.After(tr.delay):
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}

	w := httptest.NewRecorder()
	tr.collector.handle(w, r)

	return w.Result(), nil
}

// metricsOver exports metrics with OpenTelemetry's HTTP exporter over tr.
func metricsOver(tr transport) fx.Option {
	return metric.WithExporter(metric.Exporter{
		Provider: func(ctx context.Context, cfg telemetry.Config, _ *slog.Logger) (sdkmetric.Exporter, error) {
			return otlpmetrichttp.New(ctx,
				otlpmetrichttp.WithEndpointURL(cfg.Endpoint+"/v1/metrics"),
				otlpmetrichttp.WithHTTPClient(&http.Client{Transport: tr}),
			)
		},
		Protocols: []string{telemetry.ProtocolHTTPProtobuf},
	})
}

// tracesOver exports spans with OpenTelemetry's HTTP exporter over tr. With an HTTP client of its own the exporter sets
// no timeout, so it retries a refused export for the SDK's 30 seconds per batch.
func tracesOver(tr transport) fx.Option {
	return trace.WithExporter(trace.Exporter{
		Provider: func(ctx context.Context, cfg telemetry.Config, _ *slog.Logger) (sdktrace.SpanExporter, error) {
			return otlptracehttp.New(ctx,
				otlptracehttp.WithEndpointURL(cfg.Endpoint+"/v1/traces"),
				otlptracehttp.WithHTTPClient(&http.Client{Transport: tr}),
			)
		},
		Protocols: []string{telemetry.ProtocolHTTPProtobuf},
	})
}

// stubExporter is a metric exporter that sends nothing and keeps how long each export had left until its deadline.
type stubExporter struct {
	left []time.Duration
}

func (*stubExporter) Temporality(kind sdkmetric.InstrumentKind) metricdata.Temporality {
	return sdkmetric.DefaultTemporalitySelector(kind)
}

func (*stubExporter) Aggregation(kind sdkmetric.InstrumentKind) sdkmetric.Aggregation {
	return sdkmetric.DefaultAggregationSelector(kind)
}

func (e *stubExporter) Export(ctx context.Context, _ *metricdata.ResourceMetrics) error {
	deadline, ok := ctx.Deadline()

	if !ok {
		return errors.New("no deadline")
	}

	e.left = append(e.left, time.Until(deadline))

	return nil
}

func (*stubExporter) ForceFlush(context.Context) error {
	return nil
}

func (*stubExporter) Shutdown(context.Context) error {
	return nil
}

// pki is a private CA and a leaf it issued for 127.0.0.1, with the CA's certificate written to CAFile.
type pki struct {
	CAFile string
	Leaf   tls.Certificate
}

// newPKI generates a CA and a leaf for 127.0.0.1, writing the CA's certificate into the test's temp dir.
func newPKI(t *testing.T) pki {
	t.Helper()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}

	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	require.NoError(t, err)

	ca, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	leafDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "collector"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, ca, &leafKey.PublicKey, caKey)
	require.NoError(t, err)

	caFile := filepath.Join(t.TempDir(), "ca.pem")
	require.NoError(t, os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o600))

	return pki{
		CAFile: caFile,
		Leaf:   tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey},
	}
}

// fileURI returns a TLS setting backed by path as a file: URI, as an operator would give it. path must be absolute.
func fileURI(path string) configvalue.Bytes {
	var v configvalue.Bytes

	if err := v.UnmarshalText([]byte("file://" + path)); err != nil {
		panic(err)
	}

	return v
}

// recorder is a slog.Handler that keeps every record it's handed, at every level.
type recorder struct {
	mu      sync.Mutex
	records []slog.Record
}

func (*recorder) Enabled(context.Context, slog.Level) bool {
	return true
}

func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.records = append(r.records, rec.Clone())

	return nil
}

func (r *recorder) WithAttrs([]slog.Attr) slog.Handler {
	return r
}

func (r *recorder) WithGroup(string) slog.Handler {
	return r
}

// at returns the records handed to the recorder so far at level.
func (r *recorder) at(level slog.Level) []slog.Record {
	r.mu.Lock()
	defer r.mu.Unlock()

	var out []slog.Record

	for _, rec := range r.records {
		if rec.Level == level {
			out = append(out, rec)
		}
	}

	return out
}

// hasError reports whether a record carries an error attribute.
func hasError(r slog.Record) bool {
	var found bool

	r.Attrs(func(a slog.Attr) bool {
		_, found = a.Value.Any().(error)

		return !found
	})

	return found
}

// mentions reports whether any of a record's message or attribute values contains s.
func mentions(r slog.Record, s string) bool {
	found := strings.Contains(r.Message, s)

	r.Attrs(func(a slog.Attr) bool {
		found = found || strings.Contains(a.Value.String(), s)

		return !found
	})

	return found
}
