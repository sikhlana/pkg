package cache

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// instrumentationName is the scope of the module's tracer and meter.
const instrumentationName = "go.saifmahmud.name/pkg/cache"

// spanLoad wraps each loader call in [Cache.Remember] and [Cache.Flexible].
const spanLoad = "cache.load"

// The module's attributes: the key, on spans only, an operation and its outcome, on the counter, and the instance
// name of a cache from [Caches], on the counters and its warn logs.
const (
	keyKey       = attribute.Key("cache.key")
	instanceKey  = attribute.Key("cache.instance")
	operationKey = attribute.Key("operation")
	outcomeKey   = attribute.Key("outcome")
)

// operation names a cache call on the counter.
type operation string

// The operations counted.
const (
	opGet            operation = "get"
	opMany           operation = "many"
	opPull           operation = "pull"
	opUpdate         operation = "update"
	opRemember       operation = "remember"
	opFlexible       operation = "flexible"
	opHas            operation = "has"
	opPut            operation = "put"
	opPutMany        operation = "put_many"
	opAdd            operation = "add"
	opTouch          operation = "touch"
	opIncrement      operation = "increment"
	opIncrementOrAdd operation = "increment_or_add"
	opForget         operation = "forget"
	opFlush          operation = "flush"
)

// outcome is how a cache call ended.
type outcome string

// The outcomes of a cache call.
const (
	outcomeHit       outcome = "hit"
	outcomeMiss      outcome = "miss"
	outcomeStored    outcome = "stored"
	outcomeNotStored outcome = "not_stored"
	outcomeError     outcome = "error"
)

// instruments records the cache's span and counter. Built from no providers, it records nothing and never reads
// OpenTelemetry's globals.
type instruments struct {
	// instance is the cache's instance name as an attribute, or the zero, invalid attribute for a cache from [New].
	instance attribute.KeyValue

	tracer        trace.Tracer
	operations    metric.Int64Counter
	writeFailures metric.Int64Counter
}

// newInstruments returns the instruments, each absent provider replaced by a no-op, counting under instance, the
// cache's instance name, unless it's empty.
func newInstruments(tp trace.TracerProvider, mp metric.MeterProvider, instance string) (*instruments, error) {
	if tp == nil {
		tp = tracenoop.NewTracerProvider()
	}

	if mp == nil {
		mp = metricnoop.NewMeterProvider()
	}

	meter := mp.Meter(instrumentationName)
	operations, operationsErr := meter.Int64Counter(
		"cache.operations",
		metric.WithDescription("Number of cache operations, by operation and outcome."),
		metric.WithUnit("{operation}"),
	)
	writeFailures, writeFailuresErr := meter.Int64Counter(
		"cache.write_failures",
		metric.WithDescription("Number of loaded values the store failed to keep, by operation."),
		metric.WithUnit("{write}"),
	)

	if err := errors.Join(operationsErr, writeFailuresErr); err != nil {
		return nil, fmt.Errorf("creating metric instruments: %w", err)
	}

	var instanceAttr attribute.KeyValue

	if instance != "" {
		instanceAttr = instanceKey.String(instance)
	}

	return &instruments{
		instance:      instanceAttr,
		tracer:        tp.Tracer(instrumentationName),
		operations:    operations,
		writeFailures: writeFailures,
	}, nil
}

// count counts one op that ended with o.
func (i *instruments) count(ctx context.Context, op operation, o outcome) {
	opAttr, outcomeAttr := operationKey.String(string(op)), outcomeKey.String(string(o))

	if i.instance.Valid() {
		i.operations.Add(ctx, 1, metric.WithAttributes(i.instance, opAttr, outcomeAttr))

		return
	}

	i.operations.Add(ctx, 1, metric.WithAttributes(opAttr, outcomeAttr))
}

// writeFailed counts a loaded value op failed to store.
func (i *instruments) writeFailed(ctx context.Context, op operation) {
	opAttr := operationKey.String(string(op))

	if i.instance.Valid() {
		i.writeFailures.Add(ctx, 1, metric.WithAttributes(i.instance, opAttr))

		return
	}

	i.writeFailures.Add(ctx, 1, metric.WithAttributes(opAttr))
}

// load runs fn inside a load span for key, marked failed when fn fails.
func (i *instruments) load(ctx context.Context, key string, fn func(ctx context.Context) ([]byte, error)) ([]byte,
	error,
) {
	ctx, span := i.tracer.Start(ctx, spanLoad, trace.WithAttributes(keyKey.String(key)))
	defer span.End()

	b, err := fn(ctx)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}

	return b, err
}
