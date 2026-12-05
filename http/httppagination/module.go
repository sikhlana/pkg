package httppagination

import "go.uber.org/fx"

// Module provides the app's *Signer from its Config and *slog.Logger. List it once, and supply or provide the Config
// from the app's own config.
var Module = fx.Module("httppagination", fx.Provide(New))
