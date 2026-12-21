package httpratelimit

import (
	"fmt"
	"maps"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires httpratelimit's Module and its declared limiters.
var wiring = fxwiring.For("httpratelimit")

// Module provides [*Limiters] through [New], from [Config], the [Settings] [WithSettings] or [AsSettings] give, the
// limiters [DeclareLimiter] declares, and cache's Caches and default Cache in the graph, so list cache.Module beside
// it, with an optional *slog.Logger and metric.MeterProvider. While the app is built, before anything starts and
// whether or not a handler asks for a limiter, it fails with [ErrUndeclared] for an entry in [Config.Limiters] naming
// no declared limiter, and for a [Settings.Store] naming no declared cache instance; checking a set Store asks cache
// for its cache, so that instance opens with the app.
var Module = wiring.Singleton(supply,
	fx.Provide(newModuleLimiters),
	fx.Invoke(checkStore),
	wiring.CheckNames(limiterKind, "limiters", configuredLimiters),
)

// supplied carries the Settings from Module's singleton build to the Limiters' constructor and the store check.
type supplied struct {
	settings Settings
}

// supply returns the Settings the app supplied, or the zero Settings, for newModuleLimiters and checkStore.
func supply(s Settings) supplied {
	return supplied{settings: s}
}

// moduleParams is the input of the constructor Module provides [*Limiters] through.
type moduleParams struct {
	fx.In
	Params

	Supplied supplied
}

// newModuleLimiters returns the [Limiters] [New] builds from p and the supplied Settings.
func newModuleLimiters(p moduleParams) (*Limiters, error) {
	return New(p.Supplied.settings, p.Params)
}

// storeParams is the input of checkStore.
type storeParams struct {
	fx.In

	Supplied supplied
	Caches   *cache.Caches
}

// checkStore fails with [ErrUndeclared] when [Settings.Store] is set and names no declared cache instance, in every
// command, so a wrong store fails startup even where no handler asks for a limiter. The cache it asks for is the one
// [Limiters.Limiter] gets.
func checkStore(p storeParams) error {
	if p.Supplied.settings.Store == "" {
		return nil
	}

	if _, err := p.Caches.Cache(p.Supplied.settings.Store); err != nil {
		return fmt.Errorf("checking httpratelimit's Settings.Store: %w", err)
	}

	return nil
}

// limitersParams is the input of configuredLimiters.
type limitersParams struct {
	fx.In

	Config Config
}

// configuredLimiters returns the limiter names [Config.Limiters] gives, for [fxwiring.Wiring.CheckNames].
func configuredLimiters(p limitersParams) []string {
	return slices.Collect(maps.Keys(p.Config.Limiters))
}
