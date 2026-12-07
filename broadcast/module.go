package broadcast

import "go.uber.org/fx"

// Module provides one *Broadcaster, as itself and as Sender, and one *Receiver, both over the connector Config.Mode
// selects from those registered with ProvideConnector, and registers Local as the local connector. It takes Config from the
// graph. Listing it opens nothing until the Broadcaster is injected; receiving also needs ProvideRunner.
var Module = fx.Module("broadcast",
	fx.Provide(
		fx.Annotate(selectConnector, fx.ResultTags(selectedConnector)),
		fx.Annotate(NewBroadcaster, fx.As(fx.Self()), fx.As(new(Sender))),
		NewReceiver,
	),
	ProvideConnector(localMode, func() Connector { return Local{} }),
)
