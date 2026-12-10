package redislock

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/lock"
)

// Module registers the redis connector, built by [New], as redis for lock's mode to select. It takes [Config] and a
// [redisclient.Provider] from the graph, so the app lists [redisclient.Module] beside it. Built but not selected, it
// builds no client and reads no file.
var Module = fx.Module("redislock",
	lock.ProvideConnector(mode, New),
)
