package cache

import "go.uber.org/fx"

// Module provides [*Caches] over the instances registered with [ProvideStore] and [ProvideStores], and the [*Cache]
// over the instance [Config.Default] names. It registers a [Memory] with the default budget as memory, [Discard] as
// discard, and a [Memory] per entry of [Config.Memory]. It takes [Config] from the graph, and fails startup with
// [ErrUnknownName], [ErrDuplicateStore], [ErrInvalidName] or [ErrLayeredUnder] for a default that names no single
// instance, or a [Layered] one with no plain instance beneath it, opening nothing. Each instance a cache uses opens
// when the app starts; the default instance only once the [*Cache] is injected.
var Module = fx.Module("cache",
	fx.Provide(NewCaches, defaultCache),
	fx.Invoke(checkDefault),
	ProvideStore(memoryName, func() Store { return NewMemory(MemoryConfig{}) }),
	ProvideStore(discardName, func() Store { return Discard{} }),
	ProvideStores(newMemoryStores),
)

// defaultParams is the input of the default cache's constructor and of the check [Module] runs on it.
type defaultParams struct {
	fx.In

	Caches *Caches
	Config Config
}

// defaultCache returns the cache over the instance p.Config.Default names.
func defaultCache(p defaultParams) (*Cache, error) {
	return p.Caches.Cache(p.Config.Default)
}

// checkDefault fails startup when p.Config.Default names no instance, or a [Layered] one with no plain instance beneath
// it, registering no cache, so an app that never injects the [*Cache] still fails on a wrong default and opens nothing.
func checkDefault(p defaultParams) error {
	_, _, err := p.Caches.lookup(p.Config.Default)

	return err
}
