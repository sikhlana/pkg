package httprouter

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires httprouter's named servers.
var wiring = fxwiring.For("httprouter")

// Module provides the Provider, over the app's *slog.Logger when it has one. List it beside httpserver.Module.
var Module = wiring.Module(
	fx.Provide(NewProvider),
)
