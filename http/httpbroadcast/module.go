package httpbroadcast

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
)

// Module registers the http connector, built by New, as http for broadcast's mode to select. It takes Config, an
// httpserver.Provider and an httpclient.Provider from the graph, so the app lists httpserver.Module and
// httpclient.Module beside it, and an optional Resolver, *slog.Logger and metric.MeterProvider. Built but not
// selected, it binds, dials and reads nothing.
var Module = fx.Module("httpbroadcast",
	broadcast.ProvideConnector(mode, New),
)
