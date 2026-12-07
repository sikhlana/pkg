package redisclient

import (
	"context"
	"errors"
	"strings"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// codeError is what a failed span records in place of the error: the reply's prefix alone, such as ERR or WRONGTYPE,
// since a Redis error reply can repeat the command's arguments, its keys and values among them.
type codeError struct {
	code string
}

// Error returns the prefix, or "redis error" when the error was no Redis reply.
func (e *codeError) Error() string {
	if e.code == "" {
		return "redis error"
	}

	return e.code
}

// spanError returns what a span records for err: a context error as it is, since it carries no value, and anything
// else as a codeError carrying only its reply prefix, if it's a Redis reply. go-redis's own errors can quote an
// argument too, so they keep no message either.
func spanError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}

	return &codeError{code: replyPrefix(err)}
}

// replyPrefix returns the error code the Redis error reply err carries, the word before the first space, or "" when
// it carries none. A word that isn't shaped like a code, upper-case letters, digits and underscores starting with a
// letter, isn't one: a Lua script's or a module's reply can start with data.
func replyPrefix(err error) string {
	replyErr, isReply := errors.AsType[redis.Error](err)

	if !isReply {
		return ""
	}

	prefix, _, _ := strings.Cut(replyErr.Error(), " ")

	if !isErrorCode(prefix) {
		return ""
	}

	return prefix
}

// isErrorCode reports whether s is shaped like a Redis error code, such as ERR, WRONGTYPE or NOPERM.
func isErrorCode(s string) bool {
	if s == "" || s[0] < 'A' || s[0] > 'Z' {
		return false
	}

	for _, r := range s {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}

	return true
}

// codeOnlyTracerProvider hands out tracers whose spans record an error's code and never its message: redisotel records
// the error and sets its message as the status description, with no hook to stop it. The span records the reply
// prefix as an attribute too.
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

// RecordError records err's code alone, as spanError reduces it, and a reply's prefix as db.response.status_code.
func (s codeOnlySpan) RecordError(err error, opts ...trace.EventOption) {
	if err == nil {
		return
	}

	if prefix := replyPrefix(err); prefix != "" {
		s.SetAttributes(semconv.DBResponseStatusCode(prefix))
	}

	s.Span.RecordError(spanError(err), opts...)
}

// SetStatus sets the status code with no description, since the description an instrumentation passes is the error's
// message.
func (s codeOnlySpan) SetStatus(code codes.Code, _ string) {
	s.Span.SetStatus(code, "")
}
