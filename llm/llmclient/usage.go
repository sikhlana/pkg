package llmclient

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	genai "go.opentelemetry.io/otel/semconv/v1.41.0"
	"go.opentelemetry.io/otel/semconv/v1.41.0/genaiconv"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/fx"
)

// Usage is a call's token usage. CacheReadTokens and CacheWriteTokens are parts of InputTokens, and ReasoningTokens
// part of OutputTokens, for every provider: a part is never added to its total.
type Usage struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ReasoningTokens  int64
}

// add returns u with v's counts added.
func (u Usage) add(v Usage) Usage {
	return Usage{
		InputTokens:      u.InputTokens + v.InputTokens,
		OutputTokens:     u.OutputTokens + v.OutputTokens,
		CacheReadTokens:  u.CacheReadTokens + v.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens + v.CacheWriteTokens,
		ReasoningTokens:  u.ReasoningTokens + v.ReasoningTokens,
	}
}

// reported reports whether the provider reported any tokens.
func (u Usage) reported() bool {
	return u.InputTokens > 0 || u.OutputTokens > 0
}

// Recorder receives every model call a client or an embedder makes, when the call returns and before its error is
// handled: each [Client.Structured] attempt, refusals, provider errors and cancelled calls included. Record runs
// synchronously on the call's path, so a slow one should hand off to its own queue, and returns nothing, so metering
// never fails a call. An app has at most one; to reach several sinks, it fans out inside its own.
type Recorder interface {
	// Record receives the call's context without its cancellation, so its values, such as a tenant, are there even
	// for a call that was cancelled. The call's span is still open in it, so a recorder can annotate the span.
	Record(ctx context.Context, c Call)
}

// Call is one model call as a [Recorder] receives it.
type Call struct {
	// Client is the client's or embedder's name.
	Client string

	// Provider and Model are the client's configured provider and model.
	Provider string
	Model    string

	// Operation is chat for [Client.Complete], [Client.Stream] and [Client.Structured], and embeddings for
	// [Embedder.Embed].
	Operation string

	// Usage is what the provider reported, zero when it reported nothing.
	Usage Usage

	// Duration is the provider's time, from sending to returning, without any pacing wait or a Structured attempt's
	// validation and decoding.
	Duration time.Duration

	// Attempt is 1, or 2 for [Client.Structured]'s retry.
	Attempt int

	// Err is the error the call returned, nil on success.
	Err error
}

// AsRecorder annotates constructor, or a value, so it's provided as the app's [Recorder]. constructor returns any type
// that implements [Recorder], optionally followed by an error.
func AsRecorder(constructor any) any {
	return fx.Annotate(constructor, fx.As(new(Recorder)))
}

// WithRecorder supplies r as the app's [Recorder].
func WithRecorder(r Recorder) fx.Option {
	return fx.Supply(AsRecorder(r))
}

// The gen_ai attributes and instruments come from semconv v1.41.0, the last Go semconv package to carry them; the
// rest, error.type here, from v1.43.0, as across the repo.

// instrumentationName names the tracer and meter llmclient records through.
const instrumentationName = "go.saifmahmud.name/pkg/llm/llmclient"

// telemetry is what records a client's calls in OpenTelemetry: a span per call, and the gen_ai client token-usage and
// operation-duration histograms.
type telemetry struct {
	tracer   trace.Tracer
	tokens   genaiconv.ClientTokenUsage
	duration genaiconv.ClientOperationDuration
}

// newTelemetry returns the telemetry recording through tp and mp, each absent one a no-op, never OpenTelemetry's
// global.
func newTelemetry(tp trace.TracerProvider, mp metric.MeterProvider) (telemetry, error) {
	if tp == nil {
		tp = tracenoop.NewTracerProvider()
	}

	if mp == nil {
		mp = metricnoop.NewMeterProvider()
	}

	meter := mp.Meter(instrumentationName)

	// The boundaries are the ones the gen_ai convention advises, which genaiconv leaves out: the SDK's own are meant for
	// milliseconds and end at 10000. The duration's go on doubling past the convention's last, 81.92, to cover the
	// default 10-minute timeout.
	tokens, err := genaiconv.NewClientTokenUsage(meter, metric.WithExplicitBucketBoundaries(
		1, 4, 16, 64, 256, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864,
	))
	if err != nil {
		return telemetry{}, fmt.Errorf("creating %s: %w", tokens.Name(), err)
	}

	duration, err := genaiconv.NewClientOperationDuration(meter, metric.WithExplicitBucketBoundaries(
		0.01, 0.02, 0.04, 0.08, 0.16, 0.32, 0.64, 1.28, 2.56, 5.12, 10.24, 20.48, 40.96, 81.92, 163.84, 327.68, 655.36,
	))
	if err != nil {
		return telemetry{}, fmt.Errorf("creating %s: %w", duration.Name(), err)
	}

	return telemetry{tracer: tp.Tracer(instrumentationName), tokens: tokens, duration: duration}, nil
}

// outcome is what a call returned, as begin's end function records it.
type outcome struct {
	attempt      int
	usage        Usage
	stop         Stop
	finishReason string
	model        string
	err          error

	// returned is when the provider returned, before any judging; zero means when the call is recorded.
	returned time.Time
}

// begin starts recording one call of operation: it starts the call's client span, returning the context the call runs
// in, and the function that records the call once it returns, in the span, the histograms and the [Recorder].
func (c *core) begin(ctx context.Context, operation string) (context.Context, func(outcome)) {
	start := time.Now()

	ctx, span := c.tracer.Start(ctx, operation+" "+c.modelID, //nolint:spancheck // the returned function ends it
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			genai.GenAIOperationNameKey.String(operation),
			genai.GenAIProviderNameKey.String(c.provider),
			genai.GenAIRequestModel(c.modelID),
		),
	)

	return ctx, func(o outcome) { //nolint:spancheck // the span ends once the recorder has seen it
		returned := o.returned

		if returned.IsZero() {
			returned = time.Now()
		}

		elapsed := returned.Sub(start)
		detached := context.WithoutCancel(ctx)

		defer span.End(trace.WithTimestamp(returned))

		c.recordSpan(span, o)
		c.recordMetrics(detached, operation, elapsed, o)

		// Before the span ends, so a recorder can annotate it through its context.
		if c.recorder != nil {
			c.recorder.Record(detached, Call{
				Client:    c.name,
				Provider:  c.provider,
				Model:     c.modelID,
				Operation: operation,
				Usage:     o.usage,
				Duration:  elapsed,
				Attempt:   o.attempt,
				Err:       o.err,
			})
		}
	}
}

// recordSpan sets the outcome on the call's span, with an error status on failure.
func (c *core) recordSpan(span trace.Span, o outcome) {
	if o.usage.reported() {
		span.SetAttributes(
			genai.GenAIUsageInputTokens(int(o.usage.InputTokens)),
			genai.GenAIUsageOutputTokens(int(o.usage.OutputTokens)),
		)
	}

	if o.model != "" {
		span.SetAttributes(genai.GenAIResponseModel(o.model))
	}

	// The provider's own reason, falling back to the normalised stop for a provider that gives none.
	if reason := cmp.Or(o.finishReason, string(o.stop)); reason != "" {
		span.SetAttributes(genai.GenAIResponseFinishReasons(reason))
	}

	if o.err != nil {
		span.SetAttributes(semconv.ErrorTypeKey.String(errorType(o.err)))
		span.RecordError(o.err)
		span.SetStatus(codes.Error, o.err.Error())
	}
}

// recordMetrics records the call's duration, and its input and output tokens, each when the provider reported some.
func (c *core) recordMetrics(ctx context.Context, operation string, elapsed time.Duration, o outcome) {
	op := genaiconv.OperationNameAttr(operation)
	provider := genaiconv.ProviderNameAttr(c.provider)
	attrs := []attribute.KeyValue{c.duration.AttrRequestModel(c.modelID)}

	if o.model != "" {
		attrs = append(attrs, c.duration.AttrResponseModel(o.model))
	}

	if o.usage.InputTokens > 0 {
		c.tokens.Record(ctx, o.usage.InputTokens, op, provider, genaiconv.TokenTypeInput, attrs...)
	}

	// Embeddings have no output, so a zero sample would only skew the distribution.
	if o.usage.OutputTokens > 0 {
		c.tokens.Record(ctx, o.usage.OutputTokens, op, provider, genaiconv.TokenTypeOutput, attrs...)
	}

	if o.err != nil {
		attrs = append(attrs, c.duration.AttrErrorType(genaiconv.ErrorTypeAttr(errorType(o.err))))
	}

	c.duration.Record(ctx, elapsed.Seconds(), op, provider, attrs...)
}

// errorType is the low-cardinality error.type of a failed call.
func errorType(err error) string {
	switch {
	case errors.Is(err, ErrInvalidAnswer):
		return "invalid_answer"
	case errors.Is(err, ErrTruncated):
		return "truncated"
	case errors.Is(err, ErrEmbeddingMismatch):
		return "embedding_mismatch"
	case errors.Is(err, ErrContentFiltered):
		return "content_filter"
	case errors.Is(err, ErrNoChoices):
		return "no_choices"
	case errors.Is(err, ErrStreamIncomplete):
		return "stream_incomplete"
	case errors.Is(err, ErrRateLimited):
		return "rate_limited"
	case errors.Is(err, ErrOverloaded):
		return "overloaded"
	case errors.Is(err, ErrDenied):
		return "denied"
	case errors.Is(err, ErrModelNotFound):
		return "model_not_found"
	case errors.Is(err, ErrRejected):
		return "rejected"
	case errors.Is(err, ErrProviderUnavailable):
		return "provider_unavailable"
	case errors.Is(err, ErrProviderTimeout):
		return "provider_timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return string(genaiconv.ErrorTypeOther)
	}
}
