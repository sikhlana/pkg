package fxwiring_test

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring is the Wiring of the module the tests wire.
var wiring = fxwiring.For("test")

// dep is a dependency the graph supplies to a build's Params.
type dep struct{ id string }

// failing builds an app from opts that fails before it starts, with fx's logs discarded.
func failing(opts ...fx.Option) *fx.App {
	return fx.New(append([]fx.Option{fx.NopLogger}, opts...)...)
}
