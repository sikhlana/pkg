package postgresclient

import (
	"fmt"

	"go.uber.org/fx"
)

// Module provides the Provider, over the app's *slog.Logger, trace.TracerProvider and metric.MeterProvider when it
// has them.
var Module = fx.Module("postgresclient",
	fx.Provide(NewProvider),
)

// checkName returns ErrInvalidName for an empty name, or one with a character other than an ASCII letter, a digit,
// "-", "_" or ".".
func checkName(name string) error {
	valid := name != ""

	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			valid = false
		}
	}

	if !valid {
		return fmt.Errorf("%w: %q", ErrInvalidName, name)
	}

	return nil
}
