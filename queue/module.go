package queue

import "go.uber.org/fx"

// Module provides one *Producer, as itself and as Sender, and one *Worker, both over the connector Config.Mode selects
// from those registered with ProvideConnector, and registers Local as the local connector. It takes Config from the
// graph, and fails startup with ErrUnknownMode or ErrDuplicateConnector for a mode that selects no single connector,
// opening nothing, and with ErrDuplicateHandler when two handlers are registered on one queue, without building any.
// Listing it opens nothing until the Producer is injected; receiving also needs ProvideRunner.
var Module = fx.Module("queue",
	fx.Provide(
		fx.Annotate(selectConnector, fx.ResultTags(selectedConnector)),
		fx.Annotate(NewProducer, fx.As(fx.Self()), fx.As(new(Sender))),
		NewWorker,
	),
	fx.Invoke(checkRegistered),
	fx.Invoke(fx.Annotate(func(Connector) {}, fx.ParamTags(selectedConnector))),
	ProvideConnector(localMode, func() Connector { return &Local{} }),
)
