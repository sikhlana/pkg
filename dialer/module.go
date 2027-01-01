package dialer

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires dialer's Module and its backends.
var wiring = fxwiring.For("dialer")

// Module provides [*Dialers] over the entries of the app's [Config], each on the backend its mode resolves to among
// those [ProvideBackend] registers. It registers none itself: the app lists [ProvideNative], a backend module or its
// own. As the app is built, whether or not anything asks for a dialer, it checks the entries' names, the app's backend
// sections against the registered backends, and every entry's mode, failing with the sentinels each names. An app with
// no entries starts.
//
// A client takes *Dialers in its constructor, as an optional input, so the dialers it asks for open before the client's
// own start hook runs and close after its stop hook has.
var Module = wiring.Module(
	fx.Provide(newDialers),
	fx.Invoke(func(*Dialers) {}),
)
