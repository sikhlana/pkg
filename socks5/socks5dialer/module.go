package socks5dialer

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/dialer"
)

// mode is the name [Module] registers the backend under, which an entry's mode names.
const mode = "socks5"

// Module registers the socks5 backend with dialer, as socks5 for an entry's mode to select, building one [Backend] by
// [New] for each dialer in use that resolves to it, from the entry's socks5 section, a [Config]. It takes the app's
// *slog.Logger when it has one.
var Module = fx.Module("socks5dialer",
	dialer.ProvideBackend(mode, newFactory),
)

// newFactory returns the factory dialer builds each socks5 dialer's [Backend] with.
func newFactory(p Params) func(name string, cfg Config) (*Backend, error) {
	return func(name string, cfg Config) (*Backend, error) {
		return New(name, cfg, p)
	}
}
