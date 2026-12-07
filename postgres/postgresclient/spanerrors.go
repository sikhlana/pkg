package postgresclient

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// codeError is what a failed span records in place of the error: the SQLSTATE alone, since a Postgres error's
// message often repeats the offending value, such as an invalid uuid or a duplicate key.
type codeError struct {
	code string
}

// Error returns "SQLSTATE <code>", or "postgres error" when the error carried no SQLSTATE.
func (e *codeError) Error() string {
	if e.code == "" {
		return "postgres error"
	}

	return "SQLSTATE " + e.code
}

// spanError returns what a span records for err: a context error as it is, since it carries no value, and anything
// else as a codeError carrying only its SQLSTATE, if it has one. pgx's own errors, such as a failure to encode an
// argument, can quote the value too, so they keep no message either.
func spanError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}

	if pgErr, isPgErr := errors.AsType[*pgconn.PgError](err); isPgErr {
		return &codeError{code: pgErr.Code}
	}

	return &codeError{}
}

// codeOnlyTracerProvider hands out tracers whose spans record an error's code and never its message: otelpgx records
// the error and sets it as the status description, and neither can be turned off. otelpgx adds the SQLSTATE as an
// attribute itself.
type codeOnlyTracerProvider struct {
	trace.TracerProvider
}

// Tracer returns the named tracer, with its spans' errors reduced to their codes.
func (p codeOnlyTracerProvider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	return codeOnlyTracer{p.TracerProvider.Tracer(name, opts...)}
}

// codeOnlyTracer starts spans whose errors are reduced to their codes.
type codeOnlyTracer struct {
	trace.Tracer
}

// Start starts a span, and returns it, and a context carrying it, wrapped so its errors are reduced to their codes.
func (t codeOnlyTracer) Start(
	ctx context.Context,
	name string,
	opts ...trace.SpanStartOption,
) (context.Context, trace.Span) {
	ctx, span := t.Tracer.Start(ctx, name, opts...) //nolint:spancheck // the caller ends the span it's handed

	wrapped := codeOnlySpan{span}

	return trace.ContextWithSpan(ctx, wrapped), wrapped //nolint:spancheck // the caller ends the span it's handed
}

// codeOnlySpan records an error's code in place of the error, and sets a status with no description.
type codeOnlySpan struct {
	trace.Span
}

// RecordError records err's code alone, as spanError reduces it.
func (s codeOnlySpan) RecordError(err error, opts ...trace.EventOption) {
	if err == nil {
		return
	}

	s.Span.RecordError(spanError(err), opts...)
}

// SetStatus sets the status code with no description, since the description an instrumentation passes is the error's
// message.
func (s codeOnlySpan) SetStatus(code codes.Code, _ string) {
	s.Span.SetStatus(code, "")
}
