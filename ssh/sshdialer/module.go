package sshdialer

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/dialer"
	"go.saifmahmud.name/pkg/fx/fxwiring"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// mode is the name [Module] registers the backend under, which an entry's mode names.
const mode = "ssh"

// wiring wires sshdialer's Module.
var wiring = fxwiring.For("sshdialer")

// Module registers the ssh backend with dialer, as ssh for an entry's mode to select, building one [Backend] by [New] for
// each dialer in use that resolves to it, from the entry's ssh section, an [sshclient.Config]. It takes an
// [sshclient.Provider] from the graph, so the app lists [sshclient.Module] beside it, and the app's *slog.Logger when it
// has one. Every ssh dialer has the [Settings] [WithSettings] or [AsSettings] give, or the defaults without them; invalid
// ones fail startup whether or not a dialer uses ssh.
var Module = wiring.Singleton(supply, dialer.ProvideBackend(mode, newFactory))

// supplied carries the Settings from Module's singleton build to the factory dialer builds.
type supplied struct {
	settings Settings
}

// supply returns the Settings the app supplied, or the zero Settings, for newFactory, or what's wrong with them.
func supply(s Settings) (supplied, error) {
	return supplied{settings: s}, s.check()
}

// factoryParams is newFactory's input.
type factoryParams struct {
	fx.In
	Params

	Supplied supplied
}

// newFactory returns the factory dialer builds each ssh dialer's [Backend] with.
func newFactory(p factoryParams) func(name string, cfg sshclient.Config) (*Backend, error) {
	return func(name string, cfg sshclient.Config) (*Backend, error) {
		return New(name, cfg, p.Supplied.settings, p.Params)
	}
}
