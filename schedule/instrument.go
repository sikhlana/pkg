package schedule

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
const instrumentationName = "go.saifmahmud.name/pkg/schedule"

// spanRun is the name of a run's span.
const spanRun = "schedule.run"

// The module's attributes: the job or source name and the outcome, on spans and metrics, and the entry key and the
// tick, on spans only, since keys are per tenant or per row and would explode the series count.
const (
	jobKey     = attribute.Key("schedule.job")
	keyKey     = attribute.Key("schedule.key")
	tickKey    = attribute.Key("schedule.tick")
	outcomeKey = attribute.Key("schedule.outcome")
)

// outcome is how a tick of a job or entry ended on one replica.
type outcome string

// The outcomes of a tick. claimed_elsewhere means the tick's claim was already held: another replica ran it, or its
// clock time already ran in an hour daylight saving repeats.
const (
	outcomeSucceeded        outcome = "succeeded"
	outcomeFailed           outcome = "failed"
	outcomePanicked         outcome = "panicked"
	outcomeOverlapped       outcome = "overlapped"
	outcomeLockFailed       outcome = "lock_failed"
	outcomeStopped          outcome = "stopped"
	outcomeLate             outcome = "late"
	outcomeClaimedElsewhere outcome = "claimed_elsewhere"
)

// instruments records runs' spans and metrics. Built from no providers, it records nothing and never reads
// OpenTelemetry's globals.
type instruments struct {
	tracer   trace.Tracer
	runs     metric.Int64Counter
	duration metric.Float64Histogram
	failures metric.Int64Counter
	skipped  metric.Int64Gauge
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
	runs, runsErr := meter.Int64Counter(
		"schedule.runs",
		metric.WithDescription("Number of ticks of jobs and entries, by outcome, other than those already claimed."),
		metric.WithUnit("{run}"),
	)
	duration, durationErr := meter.Float64Histogram(
		"schedule.run.duration",
		metric.WithDescription("Duration of the runs that started, by outcome."),
		metric.WithUnit("s"),
		// Seconds, from quick purges to long rebuilds, not the SDK's millisecond defaults.
		metric.WithExplicitBucketBoundaries(0.01, 0.05, 0.1, 0.5, 1, 5, 10, 30, 60, 300, 900, 3600),
	)
	failures, failuresErr := meter.Int64Counter(
		"schedule.source.failures",
		metric.WithDescription("Number of source reads that failed or panicked."),
		metric.WithUnit("{read}"),
	)
	skipped, skippedErr := meter.Int64Gauge(
		"schedule.entries.skipped",
		metric.WithDescription("Number of entries skipped as invalid in the source's latest read."),
		metric.WithUnit("{entry}"),
	)

	if err := errors.Join(runsErr, durationErr, failuresErr, skippedErr); err != nil {
		return nil, fmt.Errorf("creating metric instruments: %w", err)
	}

	return &instruments{
		tracer:   tp.Tracer(instrumentationName),
		runs:     runs,
		duration: duration,
		failures: failures,
		skipped:  skipped,
	}, nil
}

// run runs fn inside the span of a run of the job name, the entry key when it isn't empty, for tick, then records the
// result fn returns: its outcome on the span, which is marked failed for failed, panicked and lock_failed, and, unless
// the tick's claim was already held (another replica ran it, or its clock time already ran in a repeated hour), a
// count by job and outcome, with the duration of a run whose function started.
func (i *instruments) run(
	ctx context.Context,
	name, key string,
	tick time.Time,
	fn func(ctx context.Context) result,
) {
	attrs := []attribute.KeyValue{jobKey.String(name), tickKey.String(tick.Format(time.RFC3339))}

	if key != "" {
		attrs = append(attrs, keyKey.String(key))
	}

	ctx, span := i.tracer.Start(ctx, spanRun, trace.WithAttributes(attrs...))
	defer span.End()

	res := fn(ctx)

	span.SetAttributes(outcomeKey.String(string(res.outcome)))

	switch res.outcome {
	case outcomeFailed, outcomePanicked, outcomeLockFailed:
		span.RecordError(res.err)
		span.SetStatus(codes.Error, res.err.Error())
	case outcomeClaimedElsewhere:
		return
	case outcomeSucceeded, outcomeOverlapped, outcomeStopped, outcomeLate:
	}

	counted := metric.WithAttributes(jobKey.String(name), outcomeKey.String(string(res.outcome)))

	i.runs.Add(ctx, 1, counted)

	if res.started {
		i.duration.Record(ctx, res.took.Seconds(), counted)
	}
}

// failRead counts a failed read of the source name.
func (i *instruments) failRead(ctx context.Context, name string) {
	i.failures.Add(ctx, 1, metric.WithAttributes(jobKey.String(name)))
}

// skip records how many entries the source name's latest read skipped.
func (i *instruments) skip(ctx context.Context, name string, n int) {
	i.skipped.Record(ctx, int64(n), metric.WithAttributes(jobKey.String(name)))
}
