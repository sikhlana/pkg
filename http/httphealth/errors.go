package httphealth

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrInvalidName fails startup for a [ProvideCheck] given an empty name, or one with a character other than a
	// lowercase letter, a digit, "-" or "_". The error carries the name. It's fxwiring's sentinel, so it also matches
	// another module's invalid name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrNoTracerProvider is returned by New when tracing is enabled but no trace.TracerProvider was given, rather
	// than tracing nothing.
	ErrNoTracerProvider = errors.New("tracing enabled without a tracer provider")
)
