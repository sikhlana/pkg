package mysqlclient

import (
	"context"
	"errors"
	"strconv"

	"github.com/go-sql-driver/mysql"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// codeError is what a failed span records in place of the error: the MySQL error number alone, since a MySQL error's
// message often repeats the offending value, such as a duplicate entry.
type codeError struct {
	code string
}

// Error returns "MySQL error <code>", or "mysql error" when the error carried no number.
func (e *codeError) Error() string {
	if e.code == "" {
		return "mysql error"
	}

	return "MySQL error " + e.code
}

// spanError returns what a span records for err: a context error as it is, since it carries no value, and anything
// else as a codeError carrying only its MySQL error number, if it has one. The driver's own errors can quote a value
// too, so they keep no message either.
func spanError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}

	return &codeError{code: errorNumber(err)}
}

// errorNumber returns the MySQL error number err carries, or "" when it carries none.
func errorNumber(err error) string {
	if myErr, isMyErr := errors.AsType[*mysql.MySQLError](err); isMyErr {
		return strconv.Itoa(int(myErr.Number))
	}

	return ""
}

// errorAttributes returns the span attributes of a failed call: its MySQL error number, when it carries one.
func errorAttributes(err error) []attribute.KeyValue {
	if number := errorNumber(err); number != "" {
		return []attribute.KeyValue{semconv.DBResponseStatusCode(number)}
	}

	return nil
}

// codeOnlyTracerProvider hands out tracers whose spans record an error's code and never its message: otelsql records
// the error itself, and its hook can only skip that, status included. errorAttributes adds the error number as an
// attribute.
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
