package broadcast

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
)

// DefaultRunnerName is the kernelrun runner name ProvideRunner registers the receiver under.
const DefaultRunnerName = "broadcast"

// runnerParams is the input of the runner ProvideRunner registers.
type runnerParams struct {
	fx.In

	Lifecycle fx.Lifecycle

	// Broadcaster is taken so it's built before the runner's hooks: building it binds the Receiver's origin and
	// heartbeat, and its publish half opens before the subscribe half.
	Broadcaster *Broadcaster
	Receiver    *Receiver
}

// ProvideRunner opts the command it's listed in in to receiving, as the kernelrun runner DefaultRunnerName. The
// selected connector's subscribe half opens, for every subscribed topic and the heartbeat's, while the app starts, so
// a failure to open fails startup and a started app is subscribed; the runner serves it, handing messages to
// subscribers and sending the heartbeat, until its context ends; and the subscribe half closes when the app stops. A
// command without it still broadcasts, but receives nothing.
func ProvideRunner() fx.Option {
	return kernelrun.ProvideRunner(DefaultRunnerName, func(p runnerParams) kernelrun.Func {
		p.Lifecycle.Append(fx.Hook{OnStart: p.Receiver.Start, OnStop: p.Receiver.Stop})

		return p.Receiver.Serve
	})
}
