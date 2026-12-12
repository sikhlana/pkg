package password

import "go.uber.org/fx"

// Module provides the app's *[Hasher] from its [Config]. List it once, and supply or provide the Config from the
// app's own config.
var Module = fx.Module("password", fx.Provide(New))
