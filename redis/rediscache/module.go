package rediscache

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cache"
)

// Module registers the redis connector, built by [New], as redis for cache's mode to select. It takes [Config] and a
// [redisclient.Provider] from the graph, so the app lists [redisclient.Module] beside it. Built but not selected, it
// builds no client and reads no file.
var Module = fx.Module("rediscache",
	cache.ProvideConnector(mode, New),
)
