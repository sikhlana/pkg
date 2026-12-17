package cache

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// Settings is cache's developer settings, which [WithSettings] or [AsSettings] give [Module]. The zero Settings is
// fine for an app with one declared instance.
type Settings struct {
	// Default names the instance the app's default cache uses, resolved like a mode among the declared instances:
	// unset, the only one; with several, it's required, and startup fails with [ErrChoiceRequired]; naming none of
	// them, with [ErrUndeclared]; with none declared, with [ErrNothingDeclared]. It's resolved even when nothing uses
	// the default cache, opening nothing.
	Default string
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
