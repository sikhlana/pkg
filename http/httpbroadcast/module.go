package httpbroadcast

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires httpbroadcast's Module and its Settings.
var wiring = fxwiring.For("httpbroadcast")

// Module registers the http backend, built by New with the [Settings] [WithSettings] or [AsSettings] give, or the
// defaults without them, as http for broadcast's mode to select. It takes Config, an httpserver.Provider and an
// httpclient.Provider from the graph, so the app lists httpserver.Module and httpclient.Module beside it, and an
// optional Resolver, *slog.Logger and metric.MeterProvider. broadcast builds every registered backend, so invalid
// Settings fail startup whichever backend the mode selects. Built but not selected, it binds, dials and reads nothing.
var Module = wiring.Singleton(supply,
	broadcast.ProvideBackend(mode, newBackend),
)

// supplied carries the Settings from Module's singleton build to the backend's constructor, which broadcast's
// registration builds.
type supplied struct {
	settings Settings
}

// supply returns the Settings the app supplied, or the zero Settings, for newBackend.
func supply(s Settings) supplied {
	return supplied{settings: s}
}

// backendParams is newBackend's input.
type backendParams struct {
	fx.In
	Params

	Supplied supplied
}

// newBackend builds the backend through New from the graph and the supplied Settings.
func newBackend(p backendParams) (*Backend, error) {
	return New(p.Supplied.settings, p.Params)
}
