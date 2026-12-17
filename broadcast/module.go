package broadcast

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires broadcast's Module and backends.
var wiring = fxwiring.For("broadcast")

// Module provides one *Broadcaster, as itself and as Sender, and one *Receiver, built with the [Settings]
// [WithSettings] or [AsSettings] give, or the defaults without them, both over the backend [Config.Mode] selects
// from those registered with [ProvideBackend] or [ProvideLocal], registering none itself. It takes Config from the
// graph. An unset mode selects the only registered backend, and the Broadcaster and Receiver see the mode resolved.
// While the app is built, whether or not anything injects the Broadcaster or Receiver, startup fails with
// [ErrNothingDeclared] when no backend is registered, [ErrChoiceRequired] when mode is unset among several,
// [ErrUndeclared] when it names none, and [ErrDuplicateBackend] for a name registered twice. Listing it opens nothing
// until the Broadcaster is injected; receiving also needs ProvideRunner.
var Module = wiring.Singleton(NewReceiver,
	fx.Decorate(resolveMode),
	fx.Provide(
		fx.Annotate(selectBackend, fx.ResultTags(selectedBackend)),
		fx.Annotate(NewBroadcaster, fx.As(fx.Self()), fx.As(new(Sender))),
	),
	fx.Invoke(fx.Annotate(func(Backend) {}, fx.ParamTags(selectedBackend))),
)
