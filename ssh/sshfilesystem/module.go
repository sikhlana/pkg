package sshfilesystem

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/filesystem"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// driverName is the name [Module] registers the driver under, which a disk's driver key names.
const driverName = "sftp"

// wiring wires sshfilesystem's Module.
var wiring = fxwiring.For("sshfilesystem")

// Module registers the sftp driver with filesystem, as sftp for a disk's driver key to choose, building one [Driver] by
// [New] for each disk in use that resolves to it, from the entry's sftp section, a [Config]. It takes an
// [sshclient.Provider] from the graph, so the app lists [sshclient.Module] beside it, and the app's *slog.Logger when it
// has one. Every sftp disk has the [Settings] [WithSettings] or [AsSettings] give, or the defaults without them; invalid
// ones fail startup whether or not a disk is on sftp.
var Module = wiring.Singleton(supply, filesystem.ProvideDriver(driverName, newFactory))

// supplied carries the Settings from Module's singleton build to the factory filesystem builds.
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

// newFactory returns the factory filesystem builds each sftp disk's [Driver] with.
func newFactory(p factoryParams) func(name string, cfg Config) (*Driver, error) {
	return func(name string, cfg Config) (*Driver, error) {
		return New(name, cfg, p.Supplied.settings, p.Params)
	}
}
