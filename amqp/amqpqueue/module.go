package amqpqueue

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
	"go.saifmahmud.name/pkg/queue"
)

// wiring wires amqpqueue's Module.
var wiring = fxwiring.For("amqpqueue")

// Module registers the amqp backend, built by New with the [Settings] [WithSettings] or [AsSettings] give, or the
// defaults without them, as amqp for queue's mode to select. It takes Config and an amqpclient.Provider from the
// graph, so the app lists amqpclient.Module beside it. queue builds every registered backend, so invalid Settings fail
// startup whichever backend the mode selects. Built but not selected, it makes no connection and reads no file.
var Module = wiring.Singleton(supply, queue.ProvideBackend(mode, newBackend))

// supplied carries the Settings from Module's singleton build to the backend's constructor, which queue's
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
