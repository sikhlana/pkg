package schedule

import (
	"cmp"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// DefaultRefreshInterval is how often each source is read when [Settings.RefreshInterval] is zero.
const DefaultRefreshInterval = time.Minute

// Settings is schedule's developer settings. [New] checks them.
type Settings struct {
	// RefreshInterval is how often each source is read, besides at start and on [Scheduler.Refresh]. Zero means
	// [DefaultRefreshInterval]; a negative interval fails startup.
	RefreshInterval time.Duration `validate:"gte=0"`
}

// WithSettings supplies s as the app's [Settings], which [Module]'s [Scheduler] is built with.
func WithSettings(s Settings) fx.Option {
	return fxwiring.Settings(wiring, s)
}

// AsSettings annotates v, a [Settings] value for fx.Supply or a constructor returning one first for fx.Provide, to
// provide the app's Settings. It panics on anything else, such as a constructor returning a pointer to Settings.
func AsSettings(v any) any {
	return fxwiring.AsSettings[Settings](wiring, v)
}

// check returns every problem with s's validate tags, each under its field path, such as Settings.RefreshInterval.
func (s Settings) check() error {
	return configvalidator.Validate(&struct{ Settings Settings }{s})
}

// refreshInterval returns the interval sources are read at.
func (s Settings) refreshInterval() time.Duration {
	return cmp.Or(s.RefreshInterval, DefaultRefreshInterval)
}
