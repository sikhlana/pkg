package cache

import "go.uber.org/fx"

// Module provides one [*Cache] over the connector [Config.Mode] selects from those registered with [ProvideConnector],
// and registers a connector opening a new [Memory] as memory, and [Discard] as discard. It takes [Config] from the
// graph, and fails startup with [ErrUnknownMode], [ErrDuplicateConnector] or [ErrLayeredUnder] for a mode that selects
// no single connector, or a [Layered] one with no plain connector beneath it, opening nothing. The selected connector, and any beneath it, opens
// when the app starts, once the [Cache] is injected.
var Module = fx.Module("cache",
	fx.Provide(
		fx.Annotate(selectConnectors, fx.ResultTags(selectedConnector, underConnector)),
		New,
	),
	fx.Invoke(fx.Annotate(func(Connector) {}, fx.ParamTags(selectedConnector))),
	ProvideConnector(memoryMode, newMemoryConnector),
	ProvideConnector(discardMode, func() Connector { return Discard{} }),
)
