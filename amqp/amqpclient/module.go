package amqpclient

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires amqpclient's named connections.
var wiring = fxwiring.For("amqpclient")

// Module provides the Provider, over the app's *slog.Logger and *dialer.Dialers when it has them.
var Module = wiring.Module(
	fx.Provide(NewProvider),
)
