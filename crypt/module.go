package crypt

import "go.uber.org/fx"

// Module provides the app's *[Keyring] from its [Config] and *slog.Logger. List it once, and supply or provide the
// Config from the app's own config.
var Module = fx.Module("crypt", fx.Provide(New))
