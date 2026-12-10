package cache

import "go.uber.org/fx"

// Module provides one [*Cache] over the store [Config.Mode] selects from those registered with [ProvideStore], and
// registers a [Memory] bounded by the memory section as memory, and [Discard] as discard. It takes [Config] from the
// graph, and fails startup with [ErrUnknownMode], [ErrDuplicateStore] or [ErrLayeredUnder] for a mode that selects no
// single store, or a [Layered] one with no plain store beneath it, opening nothing. The selected store, and any beneath
// it, opens when the app starts, once the [Cache] is injected.
var Module = fx.Module("cache",
	fx.Provide(
		fx.Annotate(selectStores, fx.ResultTags(selectedStore, underStore)),
		New,
	),
	fx.Invoke(fx.Annotate(func(Store) {}, fx.ParamTags(selectedStore))),
	ProvideStore(memoryMode, newMemoryStore),
	ProvideStore(discardMode, func() Store { return Discard{} }),
)
