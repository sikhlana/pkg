package mysqlclient

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires mysqlclient's named pools.
var wiring = fxwiring.For("mysqlclient")

// Module provides the Provider, over the app's *slog.Logger, *dialer.Dialers, trace.TracerProvider and
// metric.MeterProvider when it has them.
var Module = wiring.Module(
	fx.Provide(NewProvider),
)
