package broadcast

import "go.uber.org/fx"

// Module provides one *Broadcaster, as itself and as Sender, and one *Receiver, both over the backend Config.Mode
// selects from those registered with ProvideBackend, and registers Local as the local backend. It takes Config from the
// graph. Listing it opens nothing until the Broadcaster is injected; receiving also needs ProvideRunner.
var Module = fx.Module("broadcast",
	fx.Provide(
		fx.Annotate(selectBackend, fx.ResultTags(selectedBackend)),
		fx.Annotate(NewBroadcaster, fx.As(fx.Self()), fx.As(new(Sender))),
		NewReceiver,
	),
	ProvideBackend(localMode, func() Backend { return Local{} }),
)
