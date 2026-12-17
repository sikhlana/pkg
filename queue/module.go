package queue

import (
	"strings"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires queue's Module, backends, handlers and declared queues.
var wiring = fxwiring.For("queue")

// Module provides one *Producer, as itself and as Sender, and one *Worker, built with the [Settings] [WithSettings]
// or [AsSettings] give, or the defaults without them, both over the backend Config.Mode selects from those registered
// with ProvideBackend or ProvideLocal. It registers no backend itself. It takes Config from the graph, and fails
// startup with ErrNothingDeclared, ErrChoiceRequired, ErrUndeclared or ErrDuplicateBackend for a mode that selects no
// single backend, opening nothing; with ErrDuplicateHandler when two handlers are on one queue; and with ErrUndeclared
// for a key under Config.Queues naming no queue with a handler. Both checks run while the app is built, over the
// queues ProvideHandler registers, without building their handlers, and those of the handlers in HandlerGroup. Listing
// it opens nothing until the Producer is injected; receiving also needs ProvideRunner.
var Module = wiring.Singleton(newModuleWorker,
	fx.Decorate(resolveMode),
	fx.Provide(
		fx.Annotate(selectBackend, fx.ResultTags(selectedBackend)),
		fx.Annotate(NewProducer, fx.As(fx.Self()), fx.As(new(Sender))),
		fx.Annotate(directQueues, fx.ResultTags(`group:"queue:queue::sendable,flatten"`)),
	),
	fx.Invoke(checkHandled),
	fx.Invoke(fx.Annotate(func(Backend) {}, fx.ParamTags(selectedBackend))),
)

// nameList describes names, already sorted, for an error: "<state>: a, b", or "none <state>" when there are none.
func nameList(state string, names []string) string {
	if len(names) == 0 {
		return "none " + state
	}

	return state + ": " + strings.Join(names, ", ")
}
