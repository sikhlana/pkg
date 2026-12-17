package amqpqueue

import (
	"fmt"
	"slices"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// maxDefaultTier is the longest of DefaultRetryTiers: 512s, past queue's default 5m retry max delay.
const maxDefaultTier = 512 * time.Second

// Settings is the amqp backend's developer settings: its retry tiers, which follow the queue policy's retry delays in
// code and are the same in every environment. The zero Settings mean the defaults. [New] checks them.
type Settings struct {
	// RetryTiers are the delays a retry can wait, each a positive whole number of seconds and each a retry queue,
	// <queue>.retry.<seconds>, the operator provisions. A retry waits on the shortest tier at or above its delay, and
	// on the longest when its delay is longer, so the longest should reach the queue policy's RetryMaxDelay. Empty
	// means [DefaultRetryTiers].
	RetryTiers []time.Duration
}

// WithSettings supplies s as the app's [Settings], which [Module]'s backend is built with.
func WithSettings(s Settings) fx.Option {
	return fxwiring.Settings(wiring, s)
}

// AsSettings annotates v, a [Settings] value for fx.Supply or a constructor returning one first for fx.Provide, to
// provide the app's Settings. It panics on anything else, such as a constructor returning a pointer to Settings.
func AsSettings(v any) any {
	return fxwiring.AsSettings[Settings](wiring, v)
}

// DefaultRetryTiers returns the tiers an empty [Settings.RetryTiers] stands for: the powers of two from 1s to 512s,
// which cover queue's default 5m retry max delay.
func DefaultRetryTiers() []time.Duration {
	var tiers []time.Duration

	for d := time.Second; d <= maxDefaultTier; d *= 2 {
		tiers = append(tiers, d)
	}

	return tiers
}

// check returns a problem, as a [configvalidator.Errors], for each tier that isn't a positive whole number of seconds,
// under its field path, such as Settings.RetryTiers[1], with [ErrInvalidRetryTier].
func (s Settings) check() error {
	var errs configvalidator.Errors

	for i, d := range s.RetryTiers {
		if d <= 0 || d%time.Second != 0 {
			errs = append(errs, &configvalidator.Error{
				Key: fmt.Sprintf("Settings.RetryTiers[%d]", i),
				Err: fmt.Errorf("%w: %s", ErrInvalidRetryTier, d),
			})
		}
	}

	if len(errs) == 0 {
		return nil
	}

	return errs
}

// tiers returns the tiers sorted, or DefaultRetryTiers when there are none.
func (s Settings) tiers() []time.Duration {
	if len(s.RetryTiers) == 0 {
		return DefaultRetryTiers()
	}

	return slices.Sorted(slices.Values(s.RetryTiers))
}
