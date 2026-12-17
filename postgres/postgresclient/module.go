package postgresclient

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires postgresclient's named pools.
var wiring = fxwiring.For("postgresclient")

// Module provides the Provider, over the app's *slog.Logger, trace.TracerProvider and metric.MeterProvider when it
// has them.
var Module = wiring.Module(
	fx.Provide(NewProvider),
)
