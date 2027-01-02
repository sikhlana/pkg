package broadcast

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// wiring wires broadcast's Module and backends.
var wiring = fxwiring.For("broadcast")

// Module provides one [*Broadcaster], as itself and as [Sender], and one [*Receiver], built with the [Settings]
// [WithSettings] or [AsSettings] give, or the defaults without them, both over the one backend the app's [Config] picks
// among those the app lists. It registers none itself: the app lists [ProvideLocal], a backend module or its own, and
// gives its Config through [ProvideConfig] when it has one. As the app is built, whether or not anything broadcasts or
// receives, it checks the app's backend sections against the listed backends and resolves the backend, failing with the
// sentinels each names. The backend is built from its section once something injects the Broadcaster or the Receiver, and
// opens for broadcasting when the app starts; receiving also needs [ProvideRunner].
var Module = wiring.Singleton(NewReceiver,
	fx.Provide(
		pickBackend,
		fx.Annotate(buildBackend, fx.ResultTags(pickedBackend)),
		fx.Annotate(NewBroadcaster, fx.As(fx.Self()), fx.As(new(Sender))),
	),
	fx.Invoke(func(backendBuild) {}),
)
