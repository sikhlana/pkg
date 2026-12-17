package cache

import (
	"fmt"

	"go.uber.org/fx"
)

// DefaultInstance is the instance the app's default [*Cache] is built over, as [Module] resolves it from
// [Settings.Default]: the default's name, and a nil store, which means the declared instance's own. A test double may
// decorate it, building a new value or changing the one it's given. A non-nil Store makes the default cache a
// replacement on that store, labelled with Name, which needn't be declared, while the declared instances, how the
// default resolves and every cache asked for by name, Name's included, stay as they were, and asking [Caches.Cache]
// for an undeclared Name fails like any undeclared name. A Name alone, Store left nil, makes that declared instance
// the default, the same cache [Caches.Cache] hands out under it.
type DefaultInstance struct {
	// Name is the instance's name.
	Name string

	// Store is a replacement's store, or nil for the declared instance Name names.
	Store Store
}

// defaultParams is the input of [DefaultInstance]'s constructor.
type defaultParams struct {
	fx.In

	Caches *Caches
}

// newDefaultInstance resolves s.Default among the declared instances.
func newDefaultInstance(s Settings, p defaultParams) (DefaultInstance, error) {
	name, err := wiring.Choose(instanceKind, "Settings.Default", s.Default, p.Caches.declared)
	if err != nil {
		return DefaultInstance{}, err //nolint:wrapcheck // fxwiring's error names cache and the key.
	}

	return DefaultInstance{Name: name}, nil
}

// defaultCacheParams is the input of the default cache's constructor and of the check [Module] runs on it.
type defaultCacheParams struct {
	fx.In

	Caches  *Caches
	Default DefaultInstance
}

// defaultCache returns the cache over p.Default: the cache p.Caches hands out under its name when its store is nil,
// and otherwise one over the replacement's store.
func defaultCache(p defaultCacheParams) (*Cache, error) {
	if p.Default.Store == nil {
		return p.Caches.Cache(p.Default.Name)
	}

	return p.Caches.cacheOver(namedStore{name: p.Default.Name, store: p.Default.Store, replacement: true})
}

// checkDefault fails startup when p.Default names no declared instance and has no store of its own, or is [Layered]
// with no plain declared instance beneath it, registering no cache, so an app that never injects the [*Cache] still
// fails on a wrong default and opens nothing.
func checkDefault(p defaultCacheParams) error {
	s := namedStore{name: p.Default.Name, store: p.Default.Store, replacement: true}

	if p.Default.Store == nil {
		declared, ok := p.Caches.stores[p.Default.Name]

		if !ok {
			return fmt.Errorf("%w: cache: the default names no declared instance %q; %s", ErrUndeclared,
				p.Default.Name, p.Caches.declaredList())
		}

		s = declared
	}

	_, err := p.Caches.beneath(s)

	return err
}
