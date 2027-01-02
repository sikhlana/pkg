package broadcast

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
const instrumentationName = "go.saifmahmud.name/pkg/broadcast"

// Operation names, as messaging.operation.name.
const (
	operationPublish = "publish"
	operationReceive = "receive"
	operationProcess = "process"
)

// Reasons a message is dropped, as broadcast.drop.reason on broadcast.dropped.messages.
const (
	reasonQueueFull  = "queue_full"
	reasonBadFrame   = "undecodable_frame"
	reasonNotServing = "not_serving"
)

// dropReasonKey is the attribute naming why a message was dropped.
const dropReasonKey = attribute.Key("broadcast.drop.reason")

// instruments records a broadcast's spans and metrics, following OpenTelemetry's messaging conventions. Built from no
// providers, it records nothing and never reads OpenTelemetry's globals.
type instruments struct {
	tracer     trace.Tracer
	propagator propagation.TextMapPropagator
	system     messagingconv.SystemAttr
	sent       messagingconv.ClientSentMessages
	consumed   messagingconv.ClientConsumedMessages
	duration   messagingconv.ProcessDuration
	dropped    metric.Int64Counter
	missed     metric.Int64Counter
}

// newInstruments returns the instruments for the backend named backend, each absent provider replaced by a no-op.
func newInstruments(
	backend string,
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
	dropped, droppedErr := meter.Int64Counter(
		"broadcast.dropped.messages",
		metric.WithDescription("Number of messages dropped before reaching any subscriber."),
		metric.WithUnit("{message}"),
	)
	missed, missedErr := meter.Int64Counter(
		"broadcast.heartbeat.missed",
		metric.WithDescription("Number of heartbeat intervals that passed without a heartbeat arriving."),
		metric.WithUnit("{heartbeat}"),
	)

	if err := errors.Join(sentErr, consumedErr, durationErr, droppedErr, missedErr); err != nil {
		return nil, fmt.Errorf("creating metric instruments: %w", err)
	}

	return &instruments{
		tracer:     tp.Tracer(instrumentationName),
		propagator: propagator,
		system:     messagingconv.SystemAttr("broadcast." + backend),
		sent:       sent,
		consumed:   consumed,
		duration:   duration,
		dropped:    dropped,
		missed:     missed,
	}, nil
}

// publish runs send inside the producer span of a broadcast on topic, whose context it first injects into metadata,
// and counts the message sent, with send's error type when it fails.
func (i *instruments) publish(
	ctx context.Context,
	topic string,
	metadata map[string]string,
	send func(ctx context.Context) error,
) error {
	ctx, span := i.tracer.Start(ctx, operationPublish+" "+topic,
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			semconv.MessagingSystemKey.String(string(i.system)),
			semconv.MessagingDestinationName(topic),
			semconv.MessagingOperationName(operationPublish),
			semconv.MessagingOperationTypeSend,
		),
	)
	defer span.End()

	i.propagator.Inject(ctx, propagation.MapCarrier(metadata))

	err := send(ctx)
	attrs := []attribute.KeyValue{semconv.MessagingDestinationName(topic)}

	if err != nil {
		attrs = append(attrs, errorType(err))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}

	i.sent.Add(ctx, 1, operationPublish, i.system, attrs...)

	return err
}

// received counts a message on topic handed to the receiver's queue.
func (i *instruments) received(ctx context.Context, topic string) {
	i.consumed.Add(ctx, 1, operationReceive, i.system, semconv.MessagingDestinationName(topic))
}

// process runs handle inside the consumer span of one subscriber's call for a message on topic, parented on the
// sender's context carried in metadata, and records the call's duration, with handle's error type when it fails.
func (i *instruments) process(
	ctx context.Context,
	topic string,
	metadata map[string]string,
	handle func(ctx context.Context) error,
) error {
	start := time.Now()
	ctx, span := i.tracer.Start(i.propagator.Extract(ctx, propagation.MapCarrier(metadata)), operationProcess+" "+topic,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			semconv.MessagingSystemKey.String(string(i.system)),
			semconv.MessagingDestinationName(topic),
			semconv.MessagingOperationName(operationProcess),
			semconv.MessagingOperationTypeProcess,
		),
	)
	defer span.End()

	err := handle(ctx)
	attrs := []attribute.KeyValue{semconv.MessagingDestinationName(topic)}

	if err != nil {
		attrs = append(attrs, errorType(err))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}

	i.duration.Record(ctx, time.Since(start).Seconds(), operationProcess, i.system, attrs...)

	return err
}

// drop counts a message dropped for reason, on topic when it's known.
func (i *instruments) drop(ctx context.Context, topic, reason string) {
	attrs := []attribute.KeyValue{semconv.MessagingSystemKey.String(string(i.system)), dropReasonKey.String(reason)}

	if topic != "" {
		attrs = append(attrs, semconv.MessagingDestinationName(topic))
	}

	i.dropped.Add(ctx, 1, metric.WithAttributes(attrs...))
}

// unsubscribedDestination stands in for a topic no subscriber has on a refused broadcast's span and metrics.
const unsubscribedDestination = "invalid"

// errorType returns err's error.type: a short stable name for the broadcast failures a send or a subscriber call can
// meet, and semconv.ErrorType's reading for anything else, such as a backend's or a handler's own error.
func errorType(err error) attribute.KeyValue {
	switch {
	case errors.Is(err, ErrNotStarted):
		return semconv.ErrorTypeKey.String("not_started")
	case errors.Is(err, ErrEncodeFailed):
		return semconv.ErrorTypeKey.String("encode_failed")
	case errors.Is(err, ErrNoDecoder):
		return semconv.ErrorTypeKey.String("no_decoder")
	case errors.Is(err, ErrInvalidJSON):
		return semconv.ErrorTypeKey.String("invalid_json")
	case errors.Is(err, ErrSubscriberPanic):
		return semconv.ErrorTypeKey.String("subscriber_panic")
	case errors.Is(err, ErrUndeclared):
		return semconv.ErrorTypeKey.String("undeclared")
	default:
		return semconv.ErrorType(err)
	}
}

// missedHeartbeat counts one heartbeat interval that passed without a heartbeat.
func (i *instruments) missedHeartbeat(ctx context.Context) {
	i.missed.Add(ctx, 1, metric.WithAttributes(semconv.MessagingSystemKey.String(string(i.system))))
}
