package lock

import "go.uber.org/fx"

// Module provides one [*Locker] over the connector [Config.Mode] selects from those registered with [ProvideConnector],
// and registers [Local] as the local connector. It takes [Config] from the graph, and fails startup with
// [ErrUnknownMode] or [ErrDuplicateConnector] for a mode that selects no single connector, opening nothing. The
// selected connector opens when the app starts, once the [Locker] is injected.
var Module = fx.Module("lock",
	fx.Provide(
		fx.Annotate(selectConnector, fx.ResultTags(selectedConnector)),
		New,
	),
	fx.Invoke(fx.Annotate(func(Connector) {}, fx.ParamTags(selectedConnector))),
	ProvideConnector(localMode, func() Connector { return &Local{} }),
)
