package httpratelimit

import "go.uber.org/fx"

// Module provides [*Limiters] through [New], from [Config] and cache's Caches and Config in the graph, so list
// cache.Module beside it, with an optional *slog.Logger and metric.MeterProvider.
var Module = fx.Module("httpratelimit", fx.Provide(New))
