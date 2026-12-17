package password

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

const (
	// DefaultIterations is the number of passes over memory when [Settings.Iterations] is zero.
	DefaultIterations = 3

	// DefaultParallelism is the number of lanes when [Settings.Parallelism] is zero.
	DefaultParallelism = 4
)

// Settings is the developer's argon2id cost parameters beside the operator's [Config]: the same in every environment,
// since raising them is a code change that spreads through rehashing on sign-in. Each zero means its default. [New]
// checks them.
type Settings struct {
	// Iterations is the number of passes over memory, up to 16. Zero means [DefaultIterations].
	Iterations int `validate:"gte=0,lte=16"`

	// Parallelism is the number of lanes, up to 255. Zero means [DefaultParallelism].
	Parallelism int `validate:"gte=0,lte=255"`
}

// WithSettings supplies s as the app's [Settings], which [Module]'s Hasher is built with.
func WithSettings(s Settings) fx.Option {
	return fxwiring.Settings(wiring, s)
}

// AsSettings annotates v, a [Settings] value for fx.Supply or a constructor returning one first for fx.Provide, to
// provide the app's Settings. It panics on anything else, such as a constructor returning a pointer to Settings.
func AsSettings(v any) any {
	return fxwiring.AsSettings[Settings](wiring, v)
}

// check returns every problem with s's validate tags, each under its field path, such as Settings.Parallelism.
func (s Settings) check() error {
	return configvalidator.Validate(&struct{ Settings Settings }{s})
}

// iterations returns the number of passes, [DefaultIterations] when Iterations is zero.
func (s Settings) iterations() uint32 {
	if s.Iterations <= 0 {
		return DefaultIterations
	}

	return uint32(s.Iterations) //nolint:gosec // checked to at most 16
}

// parallelism returns the number of lanes, [DefaultParallelism] when Parallelism is zero.
func (s Settings) parallelism() uint8 {
	if s.Parallelism <= 0 {
		return DefaultParallelism
	}

	return uint8(s.Parallelism) //nolint:gosec // checked to at most 255
}
