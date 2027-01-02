package queue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/semconv/v1.43.0/messagingconv"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// instrumentationName is the scope of the module's tracer and meter.
const instrumentationName = "go.saifmahmud.name/pkg/queue"

// invalidDestination stands in for an invalid queue name on a failed send's span and metrics.
const invalidDestination = "invalid"

// Operation names, as messaging.operation.name.
const (
	operationSend    = "send"
	operationReceive = "receive"
	operationProcess = "process"
)

// The module's own attributes.
const (
	// brokerKey is the app's name for the broker, on every span and metric, since two may have a queue of one name.
	brokerKey = attribute.Key("queue.broker")

	// attemptKey is an attempt's number on its span.
	attemptKey = attribute.Key("queue.attempt")

	// settlementKey is how an attempt was settled, on its span.
	settlementKey = attribute.Key("queue.settlement")

	// reasonKey is why a message was dead-lettered or dropped.
	reasonKey = attribute.Key("queue.reason")
)

// instruments records a queue's spans and metrics, following OpenTelemetry's messaging conventions. Built from no
// providers, it records nothing and never reads OpenTelemetry's globals.
type instruments struct {
	tracer       trace.Tracer
	propagator   propagation.TextMapPropagator
	system       messagingconv.SystemAttr
	broker       attribute.KeyValue
	sent         messagingconv.ClientSentMessages
	consumed     messagingconv.ClientConsumedMessages
	duration     messagingconv.ProcessDuration
	retried      metric.Int64Counter
	deadLettered metric.Int64Counter
	dropped      metric.Int64Counter
	leaseLost    metric.Int64Counter
}

// newInstruments returns the instruments of the broker named broker, on the backend named backend, each absent provider
// replaced by a no-op.
func newInstruments(
	broker, backend string,
	tp trace.TracerProvider,
	mp metric.MeterProvider,
	propagator propagation.TextMapPropagator,
) (*instruments, error) {
	if tp == nil {
		tp = tracenoop.NewTracerProvider()
	}

	if mp == nil {
		mp = metricnoop.NewMeterProvider()
	}

	if propagator == nil {
		propagator = propagation.NewCompositeTextMapPropagator()
	}

	meter := mp.Meter(instrumentationName)
	sent, sentErr := messagingconv.NewClientSentMessages(meter)
	consumed, consumedErr := messagingconv.NewClientConsumedMessages(meter)
	duration, durationErr := messagingconv.NewProcessDuration(meter)
	retried, retriedErr := meter.Int64Counter(
		"queue.retried.messages",
		metric.WithDescription("Number of failed attempts whose message was retried."),
		metric.WithUnit("{message}"),
	)
	deadLettered, deadLetteredErr := meter.Int64Counter(
		"queue.dead_lettered.messages",
		metric.WithDescription("Number of messages dead-lettered."),
		metric.WithUnit("{message}"),
	)
	dropped, droppedErr := meter.Int64Counter(
		"queue.dropped.messages",
		metric.WithDescription("Number of failed messages acknowledged and discarded."),
		metric.WithUnit("{message}"),
	)
	leaseLost, leaseLostErr := meter.Int64Counter(
		"queue.lease.lost",
		metric.WithDescription("Number of attempts whose delivery stopped being this consumer's while they ran."),
		metric.WithUnit("{attempt}"),
	)

	err := errors.Join(sentErr, consumedErr, durationErr, retriedErr, deadLetteredErr, droppedErr, leaseLostErr)
	if err != nil {
		return nil, fmt.Errorf("creating metric instruments: %w", err)
	}

	return &instruments{
		tracer:       tp.Tracer(instrumentationName),
		propagator:   propagator,
		system:       messagingconv.SystemAttr("queue." + backend),
		broker:       brokerKey.String(broker),
		sent:         sent,
		consumed:     consumed,
		duration:     duration,
		retried:      retried,
		deadLettered: deadLettered,
		dropped:      dropped,
		leaseLost:    leaseLost,
	}, nil
}

// send runs fn inside the producer span of a message sent to the queue name, whose context it first injects into
// metadata, and counts the message sent, with fn's error type when it fails. fn sets the message's ID on the span.
func (i *instruments) send(
	ctx context.Context,
	name string,
	metadata map[string]string,
	fn func(ctx context.Context) error,
) error {
	ctx, span := i.tracer.Start(ctx, operationSend+" "+name,
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			semconv.MessagingSystemKey.String(string(i.system)),
			semconv.MessagingDestinationName(name),
			semconv.MessagingOperationName(operationSend),
			semconv.MessagingOperationTypeSend,
			i.broker,
		),
	)
	defer span.End()

	i.propagator.Inject(ctx, propagation.MapCarrier(metadata))

	err := fn(ctx)
	attrs := []attribute.KeyValue{semconv.MessagingDestinationName(name), i.broker}

	if err != nil {
		attrs = append(attrs, errorType(err))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}

	i.sent.Add(ctx, 1, operationSend, i.system, attrs...)

	return err
}

// received counts a delivery from the queue name.
func (i *instruments) received(ctx context.Context, name string) {
	i.consumed.Add(ctx, 1, operationReceive, i.system, semconv.MessagingDestinationName(name), i.broker)
}

// process runs fn inside the consumer span of an attempt at message m from the queue name, parented on the sender's
// context m's metadata carries. fn returns the attempt's settlement and its error, which the span records, and the
// attempt's duration is recorded with the error's type when there is one.
func (i *instruments) process(
	ctx context.Context,
	name string,
	m Message,
	attempt int,
	fn func(ctx context.Context) (settlement, error),
) {
	start := time.Now()
	ctx, span := i.tracer.Start(
		i.propagator.Extract(ctx, propagation.MapCarrier(m.Metadata)),
		operationProcess+" "+name,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			semconv.MessagingSystemKey.String(string(i.system)),
			semconv.MessagingDestinationName(name),
			semconv.MessagingOperationName(operationProcess),
			semconv.MessagingOperationTypeProcess,
			semconv.MessagingMessageID(m.ID),
			attemptKey.Int(attempt),
			i.broker,
		),
	)
	defer span.End()

	s, err := fn(ctx)
	attrs := []attribute.KeyValue{semconv.MessagingDestinationName(name), i.broker}

	span.SetAttributes(settlementKey.String(s.String()))

	if err != nil {
		attrs = append(attrs, errorType(err))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}

	i.duration.Record(ctx, time.Since(start).Seconds(), operationProcess, i.system, attrs...)
}

// retry counts a message on the queue name retried.
func (i *instruments) retry(ctx context.Context, name string) {
	i.retried.Add(ctx, 1, metric.WithAttributes(i.attrs(name)...))
}

// deadLetter counts a message on the queue name dead-lettered for reason.
func (i *instruments) deadLetter(ctx context.Context, name, reason string) {
	i.deadLettered.Add(ctx, 1, metric.WithAttributes(append(i.attrs(name), reasonKey.String(reason))...))
}

// drop counts a failed message on the queue name discarded for reason.
func (i *instruments) drop(ctx context.Context, name, reason string) {
	i.dropped.Add(ctx, 1, metric.WithAttributes(append(i.attrs(name), reasonKey.String(reason))...))
}

// loseLease counts an attempt on the queue name whose lease was lost.
func (i *instruments) loseLease(ctx context.Context, name string) {
	i.leaseLost.Add(ctx, 1, metric.WithAttributes(i.attrs(name)...))
}

// attrs returns the system's, the broker's and the queue name's attributes.
func (i *instruments) attrs(name string) []attribute.KeyValue {
	return []attribute.KeyValue{
		semconv.MessagingSystemKey.String(string(i.system)),
		semconv.MessagingDestinationName(name),
		i.broker,
	}
}

// errorType returns err's error.type: a short stable name for the queue failures a send or an attempt can meet, and
// semconv.ErrorType's reading for anything else, such as a backend's or a handler's own error.
func errorType(err error) attribute.KeyValue {
	if _, ok := errors.AsType[*retryError](err); ok {
		return semconv.ErrorTypeKey.String("retry")
	}

	for _, e := range []struct {
		err  error
		name string
	}{
		{ErrNotStarted, "not_started"},
		{ErrNotServing, "not_serving"},
		{ErrInvalidQueue, "invalid_queue"},
		{ErrUndeclared, "undeclared"},
		{ErrEncodeFailed, "encode_failed"},
		{ErrNoRoute, "no_route"},
		{ErrNoDecoder, "no_decoder"},
		{ErrInvalidJSON, "invalid_json"},
		{ErrHandlerPanic, "handler_panic"},
		{ErrHandlerTimeout, "handler_timeout"},
		{ErrLeaseLost, "lease_lost"},
		{ErrDrop, "drop"},
		{ErrDeadLetter, "dead_letter"},
	} {
		if errors.Is(err, e.err) {
			return semconv.ErrorTypeKey.String(e.name)
		}
	}

	return semconv.ErrorType(err)
}
