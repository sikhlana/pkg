package queue

import "go.uber.org/fx"

// Module provides one *Producer, as itself and as Sender, and one *Worker, both over the backend Config.Mode selects
// from those registered with ProvideBackend, and registers Local as the local backend. It takes Config from the
// graph, and fails startup with ErrUnknownMode or ErrDuplicateBackend for a mode that selects no single backend,
// opening nothing, and with ErrDuplicateHandler when two handlers are registered on one queue, without building any.
// Listing it opens nothing until the Producer is injected; receiving also needs ProvideRunner.
var Module = fx.Module("queue",
	fx.Provide(
		fx.Annotate(selectBackend, fx.ResultTags(selectedBackend)),
		fx.Annotate(NewProducer, fx.As(fx.Self()), fx.As(new(Sender))),
		NewWorker,
	),
	fx.Invoke(checkRegistered),
	fx.Invoke(fx.Annotate(func(Backend) {}, fx.ParamTags(selectedBackend))),
	ProvideBackend(localMode, func() Backend { return &Local{} }),
)
