package httpratelimit

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// Settings is httpratelimit's developer settings, which [WithSettings] or [AsSettings] give [Module], and [New] takes
// beside its [Params]. The zero Settings keeps the buckets in the app's default cache.
type Settings struct {
	// Store names the declared cache instance the buckets live in, matched exactly. Empty means the app's default
	// cache, [Params.Cache]. One naming no declared instance fails with cache's ErrUndeclared, which [ErrUndeclared]
	// matches, naming the declared instances: under fx while the app is built, through [Module], and otherwise when a
	// limiter is asked for.
	Store string
}

// WithSettings supplies s as the app's [Settings].
func WithSettings(s Settings) fx.Option {
	return fxwiring.Settings(wiring, s)
}

// AsSettings annotates v, a [Settings] value for fx.Supply or a constructor returning one first for fx.Provide, to
// provide the app's Settings. It panics on anything else, such as a constructor returning a pointer to Settings.
func AsSettings(v any) any {
	return fxwiring.AsSettings[Settings](wiring, v)
}
