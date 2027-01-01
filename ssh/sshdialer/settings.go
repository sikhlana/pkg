package sshdialer

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// Settings is the developer settings of all the app's ssh dialers, the same in every environment. The zero Settings mean
// sshclient's defaults. [New] and [Module] check them, reporting each problem under its field path, such as
// Settings.ConnectTimeout.
type Settings struct {
	// Settings is each SSH connection's settings: how long connecting to an address may take, and how often the server
	// is asked for a sign of life.
	sshclient.Settings
}

// WithSettings supplies s as the app's [Settings], which every ssh dialer is built with.
func WithSettings(s Settings) fx.Option {
	return fxwiring.Settings(wiring, s)
}

// AsSettings annotates v, a [Settings] value for fx.Supply or a constructor returning one first for fx.Provide, to
// provide the app's Settings. It panics on anything else, such as a constructor returning a pointer to Settings.
func AsSettings(v any) any {
	return fxwiring.AsSettings[Settings](wiring, v)
}

// check returns every problem with s, under its field path.
func (s Settings) check() error {
	// As sshclient reports them, when it's given the same settings in its own Spec.
	spec := sshclient.Spec{Settings: s.Settings}

	return configvalidator.ValidateField(&spec, &spec.Settings) //nolint:wrapcheck // its errors name the field
}
