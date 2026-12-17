package httprestclient

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires httprestclient's named clients.
var wiring = fxwiring.For("httprestclient")

// Module provides the Provider. List it beside httpclient.Module.
var Module = wiring.Module(
	fx.Provide(NewProvider),
)
