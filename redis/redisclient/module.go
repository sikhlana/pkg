package redisclient

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires redisclient's named clients.
var wiring = fxwiring.For("redisclient")

// Module provides the Provider, over the app's *slog.Logger, trace.TracerProvider and *dialer.Dialers when it has them,
// and while the app runs installs the app's logger as go-redis's with InstallLogger. ProvideClient's named clients take
// the app's metric.MeterProvider themselves.
var Module = wiring.Module(
	fx.Provide(NewProvider, newLoggerInstall),
	fx.Invoke(func(loggerInstall) {}),
)
