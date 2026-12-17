package cache

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires cache's Module, its stores and its instances.
var wiring = fxwiring.For("cache")

// Module provides [*Caches] over the instances [ProvideInstance] declares, each on the store its entry in [Config]
// resolves to among those [ProvideStore] and [ProvidePinnedStore] register, the [DefaultInstance] [Settings.Default]
// resolves to, and the [*Cache] over it. It registers no store itself: the app lists [ProvideMemory], [ProvideDiscard]
// or a store module, and gives its Config through [ProvideConfig] when it has one. At startup, before anything opens,
// it checks the keys under the cache section against the declared instances, the app's store sections against the
// registered stores, resolves every instance's store and builds it, and resolves the default, failing with the
// sentinels each names. Each instance a cache uses opens when the app starts; the default instance only once the
// [*Cache] is injected.
var Module = wiring.Singleton(newDefaultInstance,
	fx.Provide(newCaches, defaultCache),
	fx.Invoke(checkDefault),
	wiring.CheckNames(instanceKind, cacheSection, configuredInstances),
)
