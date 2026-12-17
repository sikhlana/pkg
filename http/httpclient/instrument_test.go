package httpclient_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpclient"
)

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

// clientSpans returns the client spans recorded so far.
func (r telemetryRecorder) clientSpans() []sdktrace.ReadOnlySpan {
	var spans []sdktrace.ReadOnlySpan

	for _, s := range r.spans.Ended() {
		if s.SpanKind() == trace.SpanKindClient {
			spans = append(spans, s)
		}
	}

	return spans
}

// parent starts a span on r's tracer provider and returns a context carrying it, ending it at the end of the test.
func (r telemetryRecorder) parent(t *testing.T) (context.Context, trace.Span) {
	t.Helper()

	ctx, span := r.tp.Tracer("test").Start(t.Context(), "parent")
	t.Cleanup(func() { span.End() })

	return ctx, span
}

// traceparents is a handler that answers "ok" and keeps the traceparent header of every request it serves.
type traceparents struct {
	mu   sync.Mutex
	seen []string
}

func (h *traceparents) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.seen = append(h.seen, r.Header.Get("Traceparent"))
	h.mu.Unlock()

	_, _ = io.WriteString(w, "ok")
}

func (h *traceparents) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return append([]string(nil), h.seen...)
}

// telemetryOf supplies tp and the W3C trace context and baggage propagator to the graph as their interfaces, as telemetry's
// modules provide them.
func telemetryOf(tp trace.TracerProvider) fx.Option {
	return fx.Supply(
		fx.Annotate(tp, fx.As(new(trace.TracerProvider))),
		fx.Annotate(w3c(), fx.As(new(propagation.TextMapPropagator))),
	)
}

// w3c returns the W3C trace context and baggage propagator.
func w3c() propagation.TextMapPropagator {
	return propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})
}

// withBaggage returns ctx carrying one baggage member, tenant=acme.
func withBaggage(ctx context.Context, t *testing.T) context.Context {
	t.Helper()

	member, err := baggage.NewMember("tenant", "acme")
	require.NoError(t, err)

	bag, err := baggage.New(member)
	require.NoError(t, err)

	return baggage.ContextWithBaggage(ctx, bag)
}

// propagated is a handler that answers "ok" and keeps the traceparent and baggage headers of the last request.
type propagated struct {
	mu          sync.Mutex
	traceparent string
	baggage     string
}

func (h *propagated) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.traceparent = r.Header.Get("Traceparent")
	h.baggage = r.Header.Get("Baggage")
	h.mu.Unlock()

	_, _ = io.WriteString(w, "ok")
}

func (h *propagated) last() (string, string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.traceparent, h.baggage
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

func TestTracerProviderInTheGraphInstrumentsClients(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	h := &traceparents{}
	srv := server(t, h)

	var calls atomic.Int32

	got := inject(t, shared(slog.New(slog.DiscardHandler), configs{"billing": {}},
		provide("billing", &calls),
		telemetryOf(rec.tp),
	))

	ctx, parent := rec.parent(t)
	require.NoError(t, fetch(ctx, got.Billing, srv.URL))

	spans := rec.clientSpans()
	require.Len(t, spans, 1)
	assert.Equal(t, parent.SpanContext().SpanID(), spans[0].Parent().SpanID())

	sc := spans[0].SpanContext()
	assert.Equal(t, []string{"00-" + sc.TraceID().String() + "-" + sc.SpanID().String() + "-01"}, h.all())
}

func TestMeterProviderInstrumentsClients(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	srv := server(t, ok)

	c, err := httpclient.NewProvider(httpclient.ProviderParams{MeterProvider: rec.mp})(httpclient.Spec{})
	require.NoError(t, err)

	require.NoError(t, fetch(t.Context(), c, srv.URL))

	assert.Contains(t, rec.metrics(t), "http.client.request.duration")
}

// Sets OpenTelemetry's globals, so it isn't parallel.
func TestNothingGivenLeavesClientsUninstrumented(t *testing.T) { //nolint:paralleltest // sets the globals
	restoreGlobals(t)

	global := newTelemetryRecorder(t)
	otel.SetTracerProvider(global.tp)                     //nolint:forbidigo // the test checks the globals aren't used
	otel.SetMeterProvider(global.mp)                      //nolint:forbidigo // the test checks the globals aren't used
	otel.SetTextMapPropagator(propagation.TraceContext{}) //nolint:forbidigo // the test checks the globals aren't used

	h := &traceparents{}
	srv := server(t, h)

	c, err := httpclient.NewProvider(httpclient.ProviderParams{})(httpclient.Spec{})
	require.NoError(t, err)

	ctx, _ := newTelemetryRecorder(t).parent(t)
	require.NoError(t, fetch(ctx, c, srv.URL))

	assert.Equal(t, []string{""}, h.all())
	assert.Empty(t, global.spans.Ended())
	assert.Empty(t, global.metrics(t))
}

func TestEveryAttemptGetsAClientSpan(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	srv := server(t, ok)

	var calls atomic.Int32

	got := inject(t, shared(slog.New(slog.DiscardHandler), configs{"billing": {}},
		provide("billing", &calls),
		telemetryOf(rec.tp),
		httpclient.ProvideMiddleware("billing", func() httpclient.MiddlewareFunc {
			return func(r *http.Request, next http.RoundTripper) (*http.Response, error) {
				resp, err := next.RoundTrip(r)
				if err != nil {
					return nil, err
				}

				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()

				return next.RoundTrip(r)
			}
		}),
	))

	require.NoError(t, fetch(t.Context(), got.Billing, srv.URL))

	assert.Len(t, rec.clientSpans(), 2)
}

func TestEveryRedirectHopGetsAClientSpan(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	mux := http.NewServeMux()
	mux.Handle("/from", http.RedirectHandler("/to", http.StatusFound))
	mux.Handle("/to", ok)
	srv := server(t, mux)

	c, err := httpclient.NewProvider(httpclient.ProviderParams{TracerProvider: rec.tp})(httpclient.Spec{})
	require.NoError(t, err)

	require.NoError(t, fetch(t.Context(), c, srv.URL+"/from"))

	assert.Len(t, rec.clientSpans(), 2)
}

func TestInstrumentedClientClosesIdleConnections(t *testing.T) {
	t.Parallel()

	srv := server(t, ok)

	c, err := httpclient.NewProvider(httpclient.ProviderParams{
		TracerProvider: newTelemetryRecorder(t).tp,
	})(httpclient.Spec{})
	require.NoError(t, err)

	assert.False(t, reusesConnection(t, c, srv.URL), "the first request dials")
	assert.True(t, reusesConnection(t, c, srv.URL), "an idle connection is reused")

	c.CloseIdleConnections()

	assert.False(t, reusesConnection(t, c, srv.URL), "closed idle connections aren't reused")
}

func TestExternalClientSendsNoBaggage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		external    bool
		wantBaggage string
	}{
		{name: "external", external: true, wantBaggage: ""},
		{name: "internal", wantBaggage: "tenant=acme"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := newTelemetryRecorder(t)
			h := &propagated{}
			srv := server(t, h)

			c, err := httpclient.NewProvider(httpclient.ProviderParams{TracerProvider: rec.tp, Propagator: w3c()})(
				httpclient.Spec{Config: httpclient.Config{External: tt.external}},
			)
			require.NoError(t, err)

			ctx, _ := rec.parent(t)
			require.NoError(t, fetch(withBaggage(ctx, t), c, srv.URL))

			traceparent, bag := h.last()
			assert.NotEmpty(t, traceparent)
			assert.Equal(t, tt.wantBaggage, bag)
		})
	}
}

func TestExternalIsPerClient(t *testing.T) {
	t.Parallel()

	rec := newTelemetryRecorder(t)
	billing, search := &propagated{}, &propagated{}
	billingSrv, searchSrv := server(t, billing), server(t, search)

	var calls atomic.Int32

	got := inject(
		t,
		shared(
			slog.New(slog.DiscardHandler),
			configs{"billing": {Config: httpclient.Config{External: true}}, "search": {}},
			provide("billing", &calls),
			provide("search", &calls),
			telemetryOf(rec.tp),
		),
	)

	ctx, _ := rec.parent(t)
	ctx = withBaggage(ctx, t)

	require.NoError(t, fetch(ctx, got.Billing, billingSrv.URL))
	require.NoError(t, fetch(ctx, got.Search, searchSrv.URL))

	_, billingBaggage := billing.last()
	_, searchBaggage := search.last()

	assert.Empty(t, billingBaggage)
	assert.Equal(t, "tenant=acme", searchBaggage)
}
