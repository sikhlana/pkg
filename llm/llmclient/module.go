package llmclient

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires llmclient's named clients and embedders, and its providers.
var wiring = fxwiring.For("llmclient")

// Module collects the providers [ProvideProvider] registers, and fails startup with [ErrDuplicateProvider] for a name
// registered twice, whether or not any client is declared. It doesn't include [httpclient.Module], which the app lists
// itself, since every client's HTTP goes through an http/httpclient client of the same name.
var Module = wiring.Module(
	fx.Provide(newRegistry),
	fx.Invoke(func(registry) {}),
)
