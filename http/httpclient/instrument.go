package httpclient

import (
	"context"
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// instrumentation is what instruments every client a Provider builds. A nil instrumentation wraps nothing.
type instrumentation struct {
	tp         trace.TracerProvider
	mp         metric.MeterProvider
	propagator propagation.TextMapPropagator
}

// newInstrumentation returns the instrumentation for the providers given, each absent one replaced by a no-op so
// otelhttp never falls back to OpenTelemetry's globals, or nil when none is given.
func newInstrumentation(
	tp trace.TracerProvider,
	mp metric.MeterProvider,
	propagator propagation.TextMapPropagator,
) *instrumentation {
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

	return &instrumentation{tp: tp, mp: mp, propagator: propagator}
}

// wrap returns base inside a client span and the HTTP client metrics per round trip, with the trace context injected
// into each request, or base itself when i is nil. An external client's requests carry no baggage.
func (i *instrumentation) wrap(base *http.Transport, external bool) http.RoundTripper {
	if i == nil {
		return base
	}

	propagator := i.propagator

	if external {
		propagator = withoutBaggage{propagator}
	}

	return instrumentedTransport{
		Transport: otelhttp.NewTransport(base,
			otelhttp.WithTracerProvider(i.tp),
			otelhttp.WithMeterProvider(i.mp),
			otelhttp.WithPropagators(propagator),
		),
		base: base,
	}
}

// withoutBaggage injects through the propagator it wraps with the baggage removed from the context, so the trace
// context still goes out.
type withoutBaggage struct {
	propagation.TextMapPropagator
}

// Inject injects ctx without its baggage.
func (p withoutBaggage) Inject(ctx context.Context, carrier propagation.TextMapCarrier) {
	p.TextMapPropagator.Inject(baggage.ContextWithoutBaggage(ctx), carrier)
}

// instrumentedTransport passes CloseIdleConnections, which otelhttp's Transport lacks, to the transport it wraps.
type instrumentedTransport struct {
	*otelhttp.Transport

	base *http.Transport
}

// CloseIdleConnections closes the base transport's idle connections.
func (t instrumentedTransport) CloseIdleConnections() {
	t.base.CloseIdleConnections()
}
