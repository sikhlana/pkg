package queue

import (
	"context"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
)

// DefaultRunnerName is the kernelrun runner name ProvideRunner registers the worker under.
const DefaultRunnerName = "queue"

// runnerParams is the input of the runner ProvideRunner registers.
type runnerParams struct {
	fx.In

	Lifecycle fx.Lifecycle

	// Producer is taken so its hooks come before the runner's: the send half opens before any receiving half and
	// closes after them, since a backend may settle deliveries through it.
	Producer *Producer
	Worker   *Worker
}

// ProvideRunner opts the command it's listed in in to receiving, as the kernelrun runner DefaultRunnerName. While the
// app starts, it opens the selected backend's receiving half for each queue with a handler, so a failure to open,
// ErrPolicyUnsupported among them, fails startup; the runner serves them until its context ends; and when the app
// stops, the worker drains its attempts in flight, hands back what's unfinished shortly before the stop deadline, and
// closes the halves. A command without it still sends, but receives nothing.
func ProvideRunner() fx.Option {
	return kernelrun.ProvideRunner(DefaultRunnerName, func(p runnerParams) kernelrun.Func {
		w := p.Worker

		p.Lifecycle.Append(fx.StartHook(w.prepare))

		// Stop closes the halves together, so these hooks close one only when a start fails before every half has opened.
		for _, c := range w.consumers {
			p.Lifecycle.Append(fx.StartStopHook(
				func(ctx context.Context) error { return w.open(ctx, c) },
				func(ctx context.Context) error {
					ctx, cancel := closeContext(ctx)
					defer cancel()

					return w.closeConsumer(ctx, c)
				},
			))
		}

		p.Lifecycle.Append(fx.StopHook(w.Stop))

		return w.Serve
	})
}
