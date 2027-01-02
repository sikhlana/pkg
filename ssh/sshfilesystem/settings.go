package sshfilesystem

import (
	"cmp"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// Settings is the developer settings of all the app's sftp disks, the same in every environment. The zero Settings mean
// sshclient's defaults. [New] and [Module] check them, reporting each problem under its field path, such as
// Settings.ConnectTimeout.
type Settings struct {
	// Settings is each SSH connection's settings. ConnectTimeout bounds connecting to each address, and then starting SFTP
	// on the connection once more, so a call that finds the server silent can wait for both. KeepAliveInterval is how often
	// the server is asked for a sign of life: a dead one is noticed within two, and every call waiting on it then fails. A
	// file reads ahead no more than comes within about a quarter of it, so that a slow link has room for the answer.
	sshclient.Settings
}

// WithSettings supplies s as the app's [Settings], which every sftp disk is built with.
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

// quick returns how long what's read ahead may take to come for more to be asked for next time. Everything on a connection
// comes one after another, a keepalive's answer too, and that one has an interval.
func (s Settings) quick() time.Duration {
	return cmp.Or(s.KeepAliveInterval, sshclient.DefaultKeepAliveInterval) / 4
}

// sessionTimeout returns how long starting SFTP on a connection may take: as long as connecting.
func (s Settings) sessionTimeout() time.Duration {
	return cmp.Or(s.ConnectTimeout, sshclient.DefaultConnectTimeout)
}
