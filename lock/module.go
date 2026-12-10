package lock

import "go.uber.org/fx"

// Module provides one [*Locker] over the store [Config.Mode] selects from those registered with [ProvideStore], and
// registers [Local] as the local store. It takes [Config] from the graph, and fails startup with [ErrUnknownMode] or
// [ErrDuplicateStore] for a mode that selects no single store, opening nothing. The selected store opens when the app
// starts, once the [Locker] is injected.
var Module = fx.Module("lock",
	fx.Provide(
		fx.Annotate(selectStore, fx.ResultTags(selectedStore)),
		New,
	),
	fx.Invoke(fx.Annotate(func(Store) {}, fx.ParamTags(selectedStore))),
	ProvideStore(localMode, func() Store { return &Local{} }),
)
