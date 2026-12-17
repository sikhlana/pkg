package httpserver_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpserver"
	"go.saifmahmud.name/pkg/http/httpserver/clientip"
)

const (
	// callerTraceID and callerSpanID are the caller's span in incoming.
	callerTraceID = "4bf92f3577b34da6a3ce929b0e0e4736"
	callerSpanID  = "00f067aa0ba902b7"
)

// incoming is the trace context and baggage a caller sends: a sampled span and one baggage member.
var incoming = http.Header{
	"Traceparent": {"00-" + callerTraceID + "-" + callerSpanID + "-01"},
	"Baggage":     {"tenant=acme"},
}

// w3c returns the W3C trace context and baggage propagator.
func w3c() propagation.TextMapPropagator {
	return propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})
}

// telemetryRecorder holds a tracer provider and a meter provider that keep what they record.
type telemetryRecorder struct {
	spans  *tracetest.SpanRecorder
	tp     *sdktrace.TracerProvider
	reader *sdkmetric.ManualReader
	mp     *sdkmetric.MeterProvider
}

func newTelemetryRecorder(t *testing.T) telemetryRecorder {
	t.Helper()

	spans := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	r := telemetryRecorder{
		spans:  spans,
		tp:     sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
		reader: reader,
		mp:     sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
	}

	t.Cleanup(func() {
		_ = r.tp.Shutdown(t.Context())
		_ = r.mp.Shutdown(t.Context())
	})

	return r
}

// durations returns the http.server.request.duration data points recorded so far.
func (r telemetryRecorder) durations(t *testing.T) []metricdata.HistogramDataPoint[float64] {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, r.reader.Collect(t.Context(), &rm))

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name == "http.server.request.duration" {
				hist, isHistogram := m.Data.(metricdata.Histogram[float64])
				require.True(t, isHistogram)

				return hist.DataPoints
			}
		}
	}

	return nil
}

// metrics returns the names of the metrics recorded so far.
func (r telemetryRecorder) metrics(t *testing.T) []string {
	t.Helper()

	var rm metricdata.ResourceMetrics

	require.NoError(t, r.reader.Collect(t.Context(), &rm))

	var names []string

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			names = append(names, m.Name)
		}
	}

	return names
}

// capture is a handler that keeps the request context it last served.
type capture struct {
	mu  sync.Mutex
	ctx context.Context //nolint:containedctx // the test reads what the handler was handed
}

func (c *capture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	c.ctx = r.Context()
	c.mu.Unlock()

	_, _ = io.WriteString(w, "ok")
}

func (c *capture) context() context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.ctx
}

// sendThrough serves a request carrying header with the base context and handler of the net/http server s.Serve would
// run.
func sendThrough(t *testing.T, s *httpserver.Server, header http.Header) {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header = header.Clone()

	serveThrough(t, s, req)
}

// serveThrough serves req with the base context and handler of the net/http server s.Serve would run.
func serveThrough(t *testing.T, s *httpserver.Server, req *http.Request) {
	t.Helper()

	srv := httpserver.HTTPServer(t.Context(), s)

	srv.Handler.ServeHTTP(httptest.NewRecorder(), req.WithContext(srv.BaseContext(nil)))
}

// sendTo requests / from the server at addr over plaintext, carrying header.
func sendTo(ctx context.Context, addr net.Addr, header http.Header) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr.String()+"/", nil)
	if err != nil {
		return err
	}

	req.Header = header.Clone()

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}

	_, _ = io.Copy(io.Discard, resp.Body)

	return resp.Body.Close()
}

// traceID returns the trace id of the span context in ctx, as hex.
func traceID(ctx context.Context) string {
	return trace.SpanContextFromContext(ctx).TraceID().String()
}

// telemetryOf supplies tp and propagator to the graph as their interfaces, as telemetry's modules provide them.
func telemetryOf(tp trace.TracerProvider, propagator propagation.TextMapPropagator) fx.Option {
	return fx.Supply(
		fx.Annotate(tp, fx.As(new(trace.TracerProvider))),
		fx.Annotate(propagator, fx.As(new(propagation.TextMapPropagator))),
	)
}

// restoreGlobals puts OpenTelemetry's global providers and propagator back when the test ends.
func restoreGlobals(t *testing.T) {
	t.Helper()

	tp := otel.GetTracerProvider()            //nolint:forbidigo // the test restores the global it changes
	mp := otel.GetMeterProvider()             //nolint:forbidigo // the test restores the global it changes
	propagator := otel.GetTextMapPropagator() //nolint:forbidigo // the test restores the global it changes

	t.Cleanup(func() {
		otel.SetTracerProvider(tp)            //nolint:forbidigo // restores the global the test changes
		otel.SetMeterProvider(mp)             //nolint:forbidigo // restores the global the test changes
		otel.SetTextMapPropagator(propagator) //nolint:forbidigo // restores the global the test changes
	})
}

func TestTracerProviderInTheGraphInstrumentsServers(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	h := &capture{}

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain()},
			httpserver.ProvideServer("api", func(c configs) httpserver.Spec {
				return httpserver.Spec{Config: c["api"], Handler: h}
			}),
			telemetryOf(rec.tp, w3c()),
		),
		httpserver.ProvideRunner("api"),
		probe(func(ctx context.Context, s servers) error { return sendTo(ctx, s.API.Addr(), incoming) }),
	)
	require.NoError(t, err)

	spans := rec.spans.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, trace.SpanKindServer, spans[0].SpanKind())
	assert.Equal(t, callerTraceID, spans[0].SpanContext().TraceID().String())
	assert.Equal(t, callerSpanID, spans[0].Parent().SpanID().String())
	assert.True(t, spans[0].Parent().IsRemote())
	assert.Equal(t, spans[0].SpanContext(), trace.SpanContextFromContext(h.context()))
}

func TestMeterProviderInstrumentsServers(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	s, err := httpserver.NewProvider(
		httpserver.ProviderParams{MeterProvider: rec.mp},
	)(
		httpserver.Spec{Config: plain(), Handler: ok},
	)
	require.NoError(t, err)

	sendThrough(t, s, nil)

	assert.Contains(t, rec.metrics(t), "http.server.request.duration")
}

func TestPropagatorAloneContinuesTheTrace(t *testing.T) {
	t.Parallel()

	h := &capture{}
	s, err := httpserver.NewProvider(
		httpserver.ProviderParams{Propagator: w3c()},
	)(
		httpserver.Spec{Config: plain(), Handler: h},
	)
	require.NoError(t, err)

	sendThrough(t, s, incoming)

	assert.Equal(t, callerTraceID, traceID(h.context()))
	assert.False(t, trace.SpanFromContext(h.context()).IsRecording())
}

// Sets OpenTelemetry's globals, so it isn't parallel.
func TestNothingGivenLeavesServersUninstrumented(t *testing.T) { //nolint:paralleltest // sets the globals
	restoreGlobals(t)

	global := newTelemetryRecorder(t)
	otel.SetTracerProvider(global.tp) //nolint:forbidigo // the test checks the globals aren't used
	otel.SetMeterProvider(global.mp)  //nolint:forbidigo // the test checks the globals aren't used
	otel.SetTextMapPropagator(w3c())  //nolint:forbidigo // the test checks the globals aren't used

	h := &capture{}
	s, err := httpserver.NewProvider(httpserver.ProviderParams{})(httpserver.Spec{Config: plain(), Handler: h})
	require.NoError(t, err)

	sendThrough(t, s, incoming)

	_, labeled := otelhttp.LabelerFromContext(h.context())
	assert.False(t, labeled)
	assert.False(t, trace.SpanContextFromContext(h.context()).IsValid())
	assert.Empty(t, global.spans.Ended())
	assert.Empty(t, global.metrics(t))
}

// Sets OpenTelemetry's globals, so it isn't parallel.
func TestPartialSetKeepsTheGlobalsOut(t *testing.T) { //nolint:paralleltest // sets the globals
	restoreGlobals(t)

	global := newTelemetryRecorder(t)
	otel.SetMeterProvider(global.mp) //nolint:forbidigo // the test checks the global isn't used
	otel.SetTextMapPropagator(w3c()) //nolint:forbidigo // the test checks the global isn't used

	rec := newTelemetryRecorder(t)
	h := &capture{}
	s, err := httpserver.NewProvider(
		httpserver.ProviderParams{TracerProvider: rec.tp},
	)(
		httpserver.Spec{Config: plain(), Handler: h},
	)
	require.NoError(t, err)

	sendThrough(t, s, incoming)

	spans := rec.spans.Ended()
	require.Len(t, spans, 1)
	assert.NotEqual(t, callerTraceID, spans[0].SpanContext().TraceID().String(), "no propagator was given")
	assert.Empty(t, global.metrics(t))
}

// spanStep is a middleware ordered first that keeps the span context of the request it passes on.
type spanStep struct {
	mu *sync.Mutex
	sc *trace.SpanContext
}

func (s spanStep) Order() int {
	return -1000
}

func (s spanStep) ServeHTTP(w http.ResponseWriter, r *http.Request, next http.Handler) {
	s.mu.Lock()
	*s.sc = trace.SpanContextFromContext(r.Context())
	s.mu.Unlock()

	next.ServeHTTP(w, r)
}

func TestOutermostMiddlewareRunsInsideTheSpan(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	mw := spanStep{mu: &sync.Mutex{}, sc: &trace.SpanContext{}}

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": plain()},
			httpserver.ProvideServer("api", func(c configs) httpserver.Spec {
				return httpserver.Spec{Config: c["api"], Handler: ok}
			}),
			httpserver.ProvideMiddleware("api", func() spanStep { return mw }),
			telemetryOf(rec.tp, w3c()),
		),
		httpserver.ProvideRunner("api"),
		probe(func(ctx context.Context, s servers) error { return sendTo(ctx, s.API.Addr(), nil) }),
	)
	require.NoError(t, err)

	spans := rec.spans.Ended()
	require.Len(t, spans, 1)

	mw.mu.Lock()
	defer mw.mu.Unlock()

	assert.Equal(t, spans[0].SpanContext(), *mw.sc)
}

func TestPublicServerStartsItsOwnTrace(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	h := &capture{}
	cfg := plain()
	cfg.PublicEndpoint = true

	s, err := httpserver.NewProvider(
		httpserver.ProviderParams{TracerProvider: rec.tp, Propagator: w3c()},
	)(
		httpserver.Spec{Config: cfg, Handler: h},
	)
	require.NoError(t, err)

	sendThrough(t, s, incoming)

	spans := rec.spans.Ended()
	require.Len(t, spans, 1)
	assert.NotEqual(t, callerTraceID, spans[0].SpanContext().TraceID().String())
	assert.False(t, spans[0].Parent().IsValid(), "a root span")
	require.Len(t, spans[0].Links(), 1)
	assert.Equal(t, callerTraceID, spans[0].Links()[0].SpanContext.TraceID().String())
	assert.Equal(t, callerSpanID, spans[0].Links()[0].SpanContext.SpanID().String())
	assert.Equal(t, spans[0].SpanContext(), trace.SpanContextFromContext(h.context()))
	assert.Zero(t, baggage.FromContext(h.context()).Len())
}

func TestServerThatIsNotPublicContinuesTheTrace(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	h := &capture{}

	s, err := httpserver.NewProvider(
		httpserver.ProviderParams{TracerProvider: rec.tp, Propagator: w3c()},
	)(
		httpserver.Spec{Config: plain(), Handler: h},
	)
	require.NoError(t, err)

	sendThrough(t, s, incoming)

	spans := rec.spans.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, callerTraceID, spans[0].SpanContext().TraceID().String())
	assert.Equal(t, "acme", baggage.FromContext(h.context()).Member("tenant").Value())
}

func TestPublicEndpointIsPerServer(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	api, admin := &capture{}, &capture{}
	public := plain()
	public.PublicEndpoint = true

	err := run(t,
		shared(slog.New(slog.DiscardHandler), configs{"api": public, "admin": plain()},
			httpserver.ProvideServer("api", func(c configs) httpserver.Spec {
				return httpserver.Spec{Config: c["api"], Handler: api}
			}),
			httpserver.ProvideServer("admin", func(c configs) httpserver.Spec {
				return httpserver.Spec{Config: c["admin"], Handler: admin}
			}),
			telemetryOf(rec.tp, w3c()),
		),
		httpserver.ProvideRunner("api"),
		httpserver.ProvideRunner("admin"),
		probe(func(ctx context.Context, s servers) error {
			if err := sendTo(ctx, s.API.Addr(), incoming); err != nil {
				return err
			}

			return sendTo(ctx, s.Admin.Addr(), incoming)
		}),
	)
	require.NoError(t, err)

	spans := rec.spans.Ended()
	require.Len(t, spans, 2)
	assert.NotEqual(t, callerTraceID, traceID(api.context()))
	assert.Equal(t, callerTraceID, traceID(admin.context()))
}

func TestPublicServerDropsTheCallersContextWithoutATracer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		params httpserver.ProviderParams
	}{
		{
			name:   "tracing off",
			params: httpserver.ProviderParams{TracerProvider: tracenoop.NewTracerProvider(), Propagator: w3c()},
		},
		{
			name:   "only a propagator",
			params: httpserver.ProviderParams{Propagator: w3c()},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := &capture{}
			cfg := plain()
			cfg.PublicEndpoint = true

			s, err := httpserver.NewProvider(tt.params)(httpserver.Spec{Config: cfg, Handler: h})
			require.NoError(t, err)

			sendThrough(t, s, incoming)

			assert.NotEqual(t, callerTraceID, traceID(h.context()))
			assert.Zero(t, baggage.FromContext(h.context()).Len())
		})
	}
}

func BenchmarkInstrumentation(b *testing.B) {
	noops := httpserver.ProviderParams{
		TracerProvider: tracenoop.NewTracerProvider(),
		MeterProvider:  metricnoop.NewMeterProvider(),
		Propagator:     w3c(),
	}

	for name, params := range map[string]httpserver.ProviderParams{"unwrapped": {}, "wrapped": noops} {
		b.Run(name, func(b *testing.B) {
			s, err := httpserver.NewProvider(params)(httpserver.Spec{Config: plain(), Handler: ok})
			require.NoError(b, err)

			srv := httpserver.HTTPServer(b.Context(), s)
			req := httptest.NewRequestWithContext(srv.BaseContext(nil), http.MethodGet, "/", nil)

			b.ReportAllocs()

			for b.Loop() {
				srv.Handler.ServeHTTP(httptest.NewRecorder(), req)
			}
		})
	}
}

func TestHostHeaderAddsNoMetricSeries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		opts    []httpserver.Option
		port    int
		address string
	}{
		{name: "unnamed", port: 8080, address: "http.server"},
		{name: "named", opts: []httpserver.Option{httpserver.WithName("api")}, port: 8080, address: "api"},
		{name: "port 0", opts: []httpserver.Option{httpserver.WithName("api")}, address: "api"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := newTelemetryRecorder(t)
			cfg := plain()
			cfg.Port = tt.port

			s, err := httpserver.NewProvider(
				httpserver.ProviderParams{MeterProvider: rec.mp},
			)(
				httpserver.Spec{Config: cfg, Handler: ok},
				tt.opts...)
			require.NoError(t, err)

			for _, host := range []string{"a1.example", "a2.example:1234", "a3.example:9999"} {
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.Host = host

				serveThrough(t, s, req)
			}

			points := rec.durations(t)
			require.Len(t, points, 1)

			address, _ := points[0].Attributes.Value(semconv.ServerAddressKey)
			port, hasPort := points[0].Attributes.Value(semconv.ServerPortKey)

			assert.Equal(t, tt.address, address.AsString())

			if tt.port == 0 {
				assert.False(t, hasPort, "a free port isn't known when the server is built, so none is recorded")
			} else {
				assert.Equal(t, int64(tt.port), port.AsInt64())
			}
		})
	}
}

func TestPublicServerKeepsWhatTheHandlerSetsOnItsRequest(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(0); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
	})

	cfg := plain()
	cfg.PublicEndpoint = true

	s, err := httpserver.NewProvider(
		httpserver.ProviderParams{TracerProvider: rec.tp, Propagator: w3c()},
	)(
		httpserver.Spec{Config: cfg, Handler: mux},
	)
	require.NoError(t, err)

	body, contentType := multipartUpload(t)
	req := httptest.NewRequestWithContext(
		httpserver.HTTPServer(t.Context(), s).BaseContext(nil), http.MethodPost, "/users/1", body,
	)
	req.Header = incoming.Clone()
	req.Header.Set("Content-Type", contentType)

	httpserver.HTTPServer(t.Context(), s).Handler.ServeHTTP(httptest.NewRecorder(), req)

	spans := rec.spans.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, "POST /users/{id}", spans[0].Name())

	require.NotNil(t, req.MultipartForm, "net/http finds the form to remove its temp files")
	assert.Len(t, req.MultipartForm.File["avatar"], 1)
	require.NoError(t, req.MultipartForm.RemoveAll())
}

func TestSpanClientAddressFollowsTrustedProxies(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		trusted    clientip.TrustedProxies
		remoteAddr string
		want       string
	}{
		{name: "untrusted forwarding", remoteAddr: "192.0.2.10:1234", want: "192.0.2.10"},
		{
			name:       "trusted proxy",
			trusted:    clientip.TrustedProxies{Private: true},
			remoteAddr: "10.0.0.2:1234",
			want:       "203.0.113.7",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := newTelemetryRecorder(t)
			cfg := plain()
			cfg.TrustedProxies = tt.trusted

			s, err := httpserver.NewProvider(
				httpserver.ProviderParams{TracerProvider: rec.tp},
			)(
				httpserver.Spec{Config: cfg, Handler: ok},
			)
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remoteAddr
			req.Header.Set("X-Forwarded-For", "203.0.113.7")

			serveThrough(t, s, req)

			spans := rec.spans.Ended()
			require.Len(t, spans, 1)

			assert.Equal(t, tt.want, spanClientAddress(spans[0]))
		})
	}
}

func TestPublicServerKeepsTheMultipartFormOfAnAbortedHandler(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	handler := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(0)

		panic(http.ErrAbortHandler)
	})

	cfg := plain()
	cfg.PublicEndpoint = true

	s, err := httpserver.NewProvider(
		httpserver.ProviderParams{TracerProvider: rec.tp, Propagator: w3c()},
	)(
		httpserver.Spec{Config: cfg, Handler: handler},
	)
	require.NoError(t, err)

	body, contentType := multipartUpload(t)
	srv := httpserver.HTTPServer(t.Context(), s)
	req := httptest.NewRequestWithContext(srv.BaseContext(nil), http.MethodPost, "/", body)
	req.Header = incoming.Clone()
	req.Header.Set("Content-Type", contentType)

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		srv.Handler.ServeHTTP(httptest.NewRecorder(), req)
	})

	require.NotNil(t, req.MultipartForm, "net/http finds the form to remove its temp files")
	assert.Len(t, req.MultipartForm.File["avatar"], 1)
	require.NoError(t, req.MultipartForm.RemoveAll())
}

// multipartUpload returns a multipart body with a 1 KiB file under avatar, and its content type.
func multipartUpload(t *testing.T) (*bytes.Buffer, string) {
	t.Helper()

	var body bytes.Buffer

	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("avatar", "avatar.png")
	require.NoError(t, err)
	_, err = part.Write(bytes.Repeat([]byte("x"), 1024))
	require.NoError(t, err)
	require.NoError(t, form.Close())

	return &body, form.FormDataContentType()
}
