package parallel

import (
	"context"
	"errors"
	"log/slog"
)

// Panics returns every *[PanicError] in err's tree, depth first, since errors.As finds only the first and a joined
// error can hold several.
func Panics(err error) []*PanicError {
	switch e := err.(type) { //nolint:errorlint // Walks the tree itself.
	case nil:
		return nil
	case *PanicError:
		return []*PanicError{e}
	case interface{ Unwrap() []error }:
		var out []*PanicError

		for _, inner := range e.Unwrap() {
			out = append(out, Panics(inner)...)
		}

		return out
	default:
		return Panics(errors.Unwrap(err))
	}
}

// LogPanics logs every *[PanicError] in err's tree at level, with its stack, which a PanicError's message leaves out.
func LogPanics(ctx context.Context, logger *slog.Logger, level slog.Level, err error) {
	for _, p := range Panics(err) {
		logger.LogAttrs(ctx, level, "worker panicked",
			slog.String("error", p.Error()),
			slog.String("stack", string(p.Stack)),
		)
	}
}
