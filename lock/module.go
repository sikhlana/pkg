package lock

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires lock's Module and stores.
var wiring = fxwiring.For("lock")

// Module provides one [*Locker] over the store [Config.Mode] selects from those registered with [ProvideStore] or
// [ProvideLocal], registering none itself. It takes [Config] from the graph. An unset mode selects the only registered
// store. Startup fails, opening nothing, with [ErrNothingDeclared] when no store is registered, [ErrChoiceRequired]
// when mode is unset among several, [ErrUndeclared] when it names none, and [ErrDuplicateStore] for a name
// registered twice. The selected store opens when the app starts, once the [Locker] is injected.
var Module = wiring.Module(
	fx.Provide(
		fx.Annotate(selectStore, fx.ResultTags(selectedStore)),
		New,
	),
	fx.Invoke(fx.Annotate(func(Store) {}, fx.ParamTags(selectedStore))),
)
