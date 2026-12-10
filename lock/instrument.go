package lock

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// instrumentationName is the scope of the module's tracer and meter.
const instrumentationName = "go.saifmahmud.name/pkg/lock"

// Span names.
const (
	spanAcquire = "lock.acquire"
	spanRefresh = "lock.refresh"
	spanRelease = "lock.release"
)

// The module's attributes: the lock name, on spans only, and an acquire's outcome, on its metrics.
const (
	nameKey    = attribute.Key("lock.name")
	outcomeKey = attribute.Key("lock.outcome")
)

// outcome is how an acquire ended.
type outcome string

// The outcomes of an acquire.
const (
	outcomeAcquired  outcome = "acquired"
	outcomeHeld      outcome = "held"
	outcomeTimeout   outcome = "timeout"
	outcomeCancelled outcome = "cancelled"
	outcomeError     outcome = "error"
)

// instruments records the lock operations' spans and metrics. Built from no providers, it records nothing and never
// reads OpenTelemetry's globals.
type instruments struct {
	tracer    trace.Tracer
	acquires  metric.Int64Counter
	leaseLost metric.Int64Counter
	wait      metric.Float64Histogram
}

// newInstruments returns the instruments, each absent provider replaced by a no-op.
func newInstruments(tp trace.TracerProvider, mp metric.MeterProvider) (*instruments, error) {
	if tp == nil {
		tp = tracenoop.NewTracerProvider()
	}

	if mp == nil {
		mp = metricnoop.NewMeterProvider()
	}

	meter := mp.Meter(instrumentationName)
	acquires, acquiresErr := meter.Int64Counter(
		"lock.acquires",
		metric.WithDescription("Number of lock acquires, by outcome."),
		metric.WithUnit("{acquire}"),
	)
	leaseLost, leaseLostErr := meter.Int64Counter(
		"lock.lease.lost",
		metric.WithDescription("Number of leases lost while a function ran under them."),
		metric.WithUnit("{lease}"),
	)
	wait, waitErr := meter.Float64Histogram(
		"lock.acquire.duration",
		metric.WithDescription("Duration of lock acquires, including any wait for the name."),
		metric.WithUnit("s"),
		// Seconds, not the SDK's millisecond defaults, which would put nearly every acquire in the first bucket.
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60),
	)

	if err := errors.Join(acquiresErr, leaseLostErr, waitErr); err != nil {
		return nil, fmt.Errorf("creating metric instruments: %w", err)
	}

	return &instruments{
		tracer:    tp.Tracer(instrumentationName),
		acquires:  acquires,
		leaseLost: leaseLost,
		wait:      wait,
	}, nil
}

// acquire runs fn inside an acquire span for the lock name, marked failed only for outcome error, since held, timeout
// and cancelled are expected, and counts its outcome and records its duration.
func (i *instruments) acquire(ctx context.Context, name string, fn func(ctx context.Context) (outcome, error)) error {
	start := time.Now()
	ctx, span := i.tracer.Start(ctx, spanAcquire, trace.WithAttributes(nameKey.String(name)))
	defer span.End()

	o, err := fn(ctx)
	attrs := metric.WithAttributes(outcomeKey.String(string(o)))

	span.SetAttributes(outcomeKey.String(string(o)))

	if o == outcomeError {
		record(span, err)
	}

	i.acquires.Add(ctx, 1, attrs)
	i.wait.Record(ctx, time.Since(start).Seconds(), attrs)

	return err
}

// span runs fn inside a span named spanName for the lock name.
func (i *instruments) span(
	ctx context.Context,
	spanName, name string,
	fn func(ctx context.Context) (bool, error),
) (bool, error) {
	ctx, span := i.tracer.Start(ctx, spanName, trace.WithAttributes(nameKey.String(name)))
	defer span.End()

	ok, err := fn(ctx)

	record(span, err)

	return ok, err
}

// loseLease counts a lease lost under a run.
func (i *instruments) loseLease(ctx context.Context) {
	i.leaseLost.Add(ctx, 1)
}

// record marks span failed with err, when there is one.
func record(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
}
