package httpserver

import (
	"net"
	"net/http"
	"slices"
	"strconv"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"go.saifmahmud.name/pkg/http/httpserver/clientip"
)

// defaultOperation is otelhttp's operation for a server built without WithName.
const defaultOperation = "http.server"

// instrumentation is the otelhttp options every server a Provider builds shares. A nil instrumentation wraps nothing.
type instrumentation []otelhttp.Option

// newInstrumentation returns the instrumentation for the providers given, each absent one replaced by a no-op so
// otelhttp never falls back to OpenTelemetry's globals, or nil when none is given.
func newInstrumentation(
	tp trace.TracerProvider,
	mp metric.MeterProvider,
	propagator propagation.TextMapPropagator,
) instrumentation {
	if tp == nil && mp == nil && propagator == nil {
		return nil
	}

	if tp == nil {
		tp = tracenoop.NewTracerProvider()
	}

	if mp == nil {
		mp = metricnoop.NewMeterProvider()
	}

	if propagator == nil {
		propagator = propagation.NewCompositeTextMapPropagator()
	}

	return instrumentation{
		otelhttp.WithTracerProvider(tp),
		otelhttp.WithMeterProvider(mp),
		otelhttp.WithPropagators(propagator),
	}
}

// wrap returns handler inside a server span and the HTTP server metrics. otelhttp names the span after the method,
// whatever the operation; the server's name is the operation and the server.address the span and metrics carry, with
// cfg.Port as server.port (none when it's 0), so a client's Host header can't add metric series. The span's
// client.address is the client IP the server resolves through its trusted proxies. A public server starts a new trace
// linked to the caller's, and its handler sees neither the caller's span context nor its baggage.
func (i instrumentation) wrap(handler http.Handler, name string, cfg Config) http.Handler {
	if i == nil {
		return handler
	}

	if name == "" {
		name = defaultOperation
	}

	// Always with the port: a name without one makes otelhttp read the port from Host, and port 0 records none.
	opts := append(slices.Clip(i), otelhttp.WithServerName(net.JoinHostPort(name, strconv.Itoa(cfg.Port))))

	if cfg.PublicEndpoint {
		opts = append(opts, otelhttp.WithPublicEndpointFn(func(*http.Request) bool { return true }))
		handler = &untrusted{next: handler}
	}

	return otelhttp.NewHandler(&clientAddress{next: handler}, name, opts...)
}

// clientAddress sits just inside otelhttp on every instrumented server. It replaces the client.address otelhttp takes
// from the first X-Forwarded-For entry, unchecked, with the client IP resolved through the server's trusted proxies.
type clientAddress struct {
	next http.Handler
}

// ServeHTTP sets client.address on the request's span, when it records, and passes the request on.
func (c *clientAddress) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if span := trace.SpanFromContext(r.Context()); span.IsRecording() {
		span.SetAttributes(semconv.ClientAddress(clientip.FromRequest(r)))
	}

	c.next.ServeHTTP(w, r)
}

// untrusted sits just inside otelhttp on a public server. It drops a span context that's still the caller's, which a
// tracer ignoring otelhttp's new-root option leaves in place, and the caller's baggage, which otelhttp always leaves.
// See docs/telemetry.md.
type untrusted struct {
	next http.Handler
}

// ServeHTTP passes the request on without the caller's span context and baggage, copying back what the handler set on
// the request copy that carries them, as otelhttp does for its own copy.
func (u *untrusted) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	remote := trace.SpanContextFromContext(ctx).IsRemote()

	if !remote && baggage.FromContext(ctx).Len() == 0 {
		u.next.ServeHTTP(w, r)

		return
	}

	if remote {
		ctx = trace.ContextWithSpanContext(ctx, trace.SpanContext{})
	}

	inner := r.WithContext(baggage.ContextWithoutBaggage(ctx))

	// otelhttp reads the pattern for the span name and http.route, and net/http removes multipart temp files only
	// through the request it handed out, a handler that panics included.
	defer func() {
		r.Pattern = inner.Pattern

		if inner.MultipartForm != nil {
			r.MultipartForm = inner.MultipartForm
		}
	}()

	u.next.ServeHTTP(w, inner)
}
