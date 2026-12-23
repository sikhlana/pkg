package migrate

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
const instrumentationName = "go.saifmahmud.name/pkg/migrate"

// spanUp is the name of the span of one set's run on one database.
const spanUp = "migrate.up"

// The module's attributes: the set and the outcome, on spans and metrics, and the database and the number of files
// applied, on spans only, since there can be a database per tenant.
const (
	setKey      = attribute.Key("migrate.set")
	outcomeKey  = attribute.Key("migrate.outcome")
	databaseKey = attribute.Key("migrate.database")
	appliedKey  = attribute.Key("migrate.files.applied")
)

// outcome is how one set's run on one database ended.
type outcome string

// The outcomes of a run. stopped means its context ended.
const (
	outcomeSucceeded   outcome = "succeeded"
	outcomeFailed      outcome = "failed"
	outcomeLockTimeout outcome = "lock_timeout"
	outcomeStopped     outcome = "stopped"
)

// The outcomes of a database of [Migrator.UpEach], beside outcomeFailed.
const (
	outcomeMigrated outcome = "migrated"
	outcomeSkipped  outcome = "skipped"
)

// instruments records runs' spans and metrics. Built from no providers, it records nothing and never reads
// OpenTelemetry's globals.
type instruments struct {
	tracer   trace.Tracer
	duration metric.Float64Histogram
	applied  metric.Int64Counter
	targets  metric.Int64Counter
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
	duration, durationErr := meter.Float64Histogram(
		"migrate.run.duration",
		metric.WithDescription("Duration of a set's runs on one database, waiting for its lock included, by outcome."),
		metric.WithUnit("s"),
		// Seconds, from a database already up to date to an hour's data migration, not the SDK's millisecond defaults.
		metric.WithExplicitBucketBoundaries(0.01, 0.05, 0.1, 0.5, 1, 5, 10, 30, 60, 300, 900, 3600),
	)
	applied, appliedErr := meter.Int64Counter(
		"migrate.files.applied",
		metric.WithDescription("Number of migration files applied."),
		metric.WithUnit("{file}"),
	)
	targets, targetsErr := meter.Int64Counter(
		"migrate.targets",
		metric.WithDescription("Number of databases found at run time that were migrated, skipped or failed."),
		metric.WithUnit("{database}"),
	)

	if err := errors.Join(durationErr, appliedErr, targetsErr); err != nil {
		return nil, fmt.Errorf("creating metric instruments: %w", err)
	}

	return &instruments{
		tracer:   tp.Tracer(instrumentationName),
		duration: duration,
		applied:  applied,
		targets:  targets,
	}, nil
}

// run runs fn, a run of set on the database called name, or on one without a name when it's empty, inside its span, and
// records its outcome, its duration and the files it applied. A failed run's span carries no error text: a database's
// error often repeats a row's value.
func (i *instruments) run(
	ctx context.Context,
	set, name string,
	fn func(ctx context.Context) (Result, error),
) (Result, error) {
	attrs := []attribute.KeyValue{setKey.String(set)}

	if name != "" {
		attrs = append(attrs, databaseKey.String(name))
	}

	ctx, span := i.tracer.Start(ctx, spanUp, trace.WithAttributes(attrs...))
	defer span.End()

	start := time.Now()
	res, err := fn(ctx)
	took := time.Since(start)

	ended := outcomeOf(ctx, err)

	span.SetAttributes(outcomeKey.String(string(ended)), appliedKey.Int(len(res.Applied)))

	if err != nil {
		span.SetStatus(codes.Error, "")
	}

	i.duration.Record(ctx, took.Seconds(),
		metric.WithAttributes(setKey.String(set), outcomeKey.String(string(ended))))

	if n := len(res.Applied); n > 0 {
		i.applied.Add(ctx, int64(n), metric.WithAttributes(setKey.String(set)))
	}

	return res, err
}

// target counts a database of [Migrator.UpEach] by how it ended.
func (i *instruments) target(ctx context.Context, ended outcome) {
	i.targets.Add(ctx, 1, metric.WithAttributes(outcomeKey.String(string(ended))))
}

// outcomeOf returns the outcome of a run on ctx that returned err.
func outcomeOf(ctx context.Context, err error) outcome {
	switch {
	case err == nil:
		return outcomeSucceeded
	case errors.Is(err, ErrLockWait):
		return outcomeLockTimeout
	case ctx.Err() != nil && errors.Is(err, ctx.Err()):
		return outcomeStopped
	default:
		return outcomeFailed
	}
}
