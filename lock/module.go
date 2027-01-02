package lock

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires lock's Module and stores.
var wiring = fxwiring.For("lock")

// Module provides one [*Locker] over the store the app's [Config] picks among those the app lists. It registers none
// itself: the app lists [ProvideMemory], a store module or its own, and gives its Config through [ProvideConfig] when it
// has one. As the app is built, whether or not anything uses the Locker, it checks the app's store sections against the
// listed stores and resolves the store, failing with the sentinels each names. The store is built from its section once
// something injects the Locker, and opens when the app starts.
var Module = wiring.Module(
	fx.Provide(
		pickStore,
		fx.Annotate(buildStore, fx.ResultTags(pickedStore)),
		New,
	),
	fx.Invoke(func(storeBuild) {}),
)
