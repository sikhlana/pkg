package migrate

import "go.saifmahmud.name/pkg/fx/fxwiring"

// wiring wires migrate's Module, settings and databases.
var wiring = fxwiring.For("migrate")

// Module provides one [*Migrator], built with the [Settings] [WithSettings] or [AsSettings] give, or the defaults
// without them. Listing it migrates nothing.
var Module = wiring.Singleton(New)
