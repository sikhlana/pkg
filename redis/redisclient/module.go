package redisclient

import (
	"fmt"

	"go.uber.org/fx"
)

// Module provides the Provider, over the app's *slog.Logger and trace.TracerProvider when it has them, and while the
// app runs installs the app's logger as go-redis's with InstallLogger. ProvideClient's named clients take the app's
// metric.MeterProvider themselves.
var Module = fx.Module("redisclient",
	fx.Provide(NewProvider, newLoggerInstall),
	fx.Invoke(func(loggerInstall) {}),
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
