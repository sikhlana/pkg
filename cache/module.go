package cache

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires cache's Module, its stores and its instances.
var wiring = fxwiring.For("cache")

// Module provides [*Caches] over the instances [ProvideInstance] declares, each on the store its entry in [Config]
// resolves to among those [ProvideStore] and [ProvidePinnedStore] register. It registers no store itself: the app lists
// [ProvideMemory], [ProvideDiscard] or a store module, and gives its Config through [ProvideConfig] when it has one. At
// startup, before anything opens, it checks the keys under the cache section against the declared instances, the app's
// store sections against the registered stores, and resolves every instance's store and builds it, failing with the
// sentinels each names. An app that declares no instance starts.
//
// What caches takes *Caches in its constructor and asks for its cache there, by the instance's name, so the instance
// opens before its own start hook runs and closes after its stop hook has. One nothing asks for never opens.
var Module = wiring.Module(
	fx.Provide(newCaches),
	fx.Invoke(func(*Caches) {}),
	wiring.CheckNames(instanceKind, cacheSection, configuredInstances),
)
