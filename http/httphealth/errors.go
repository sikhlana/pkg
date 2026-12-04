package httphealth

import "errors"

var (
	// ErrInvalidName fails startup for a ProvideCheck given an empty name, or one with a character other than a
	// letter, a digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid check name")

	// ErrNoTracerProvider is returned by New when tracing is enabled but no trace.TracerProvider was given, rather
	// than tracing nothing.
	ErrNoTracerProvider = errors.New("tracing enabled without a tracer provider")
)
