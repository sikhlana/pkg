package password

import "go.saifmahmud.name/pkg/fx/fxwiring"

// wiring wires password's Module.
var wiring = fxwiring.For("password")

// Module provides the app's *[Hasher] from its [Config] and the [Settings] [WithSettings] or [AsSettings] give, or
// the defaults without them. List it once, and supply or provide the Config from the app's own config.
var Module = wiring.Singleton(New)
