package queue

import (
	"context"
	"sync"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/kernelrun"
)

// runnerGroup is the private group tag [ProvideRunner] adds the names of its brokers to, which [Module] checks.
const runnerGroup = `group:"queue:runner::registered"`

// ProvideRunner opts the command it's listed in in to receiving from broker, as the kernelrun runner "queue:<broker>".
// While the app starts, it opens the broker for sending, then the backend's receiving half for each queue with a handler
// on it, so a failure to open, [ErrPolicyUnsupported] among them, fails startup; the runner serves them until its context
// ends; and when the app stops, the worker drains its attempts in flight, hands back what's unfinished shortly before the
// stop deadline, and closes the halves, at the same time as every other broker's worker the command runs. A command
// without it still sends to the broker, but receives nothing from it. An invalid name fails startup with
// [ErrInvalidName], and a broker no [ProvideBroker] declares with [ErrUndeclared].
func ProvideRunner(broker string) fx.Option {
	if err := wiring.CheckName(broker); err != nil {
		return fx.Error(err)
	}

	return fx.Options(
		fx.Supply(fx.Annotate(broker, fx.ResultTags(runnerGroup))),
		// The [Producer] comes first so its hooks come before the runner's: the send half opens before any receiving half and
		// closes after them, since a backend may settle deliveries through it.
		kernelrun.ProvideRunner(
			"queue:"+broker,
			func(lc fx.Lifecycle, r *registry, _ *Producer, w *Worker) kernelrun.Func {
				w.appendHooks(lc, &r.stops)

				return w.Serve
			},
			fx.ParamTags("", "", builtProducer(broker), WorkerNameTag(broker)),
		),
	)
}

// workerStops has the workers a command runs stop together. fx runs stop hooks one after the other, so workers stopped in
// turn would each get only what the ones before it left of the stop, and one beside a broker that's down could be left
// too little to hand its messages back.
type workerStops struct {
	// mu guards running, which holds the workers whose start has finished, each with nil until its stop begins, and then
	// with the channel the stop's result arrives on.
	mu      sync.Mutex
	running map[*Worker]chan error
}

// join adds w, whose start has finished, or has it stop again after a restart.
func (s *workerStops) join(w *Worker) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.running == nil {
		s.running = map[*Worker]chan error{}
	}

	s.running[w] = nil
}

// stop stops w, which has joined, and returns once it has stopped, with its error. The first call for any worker begins
// the stop of them all, on its ctx, which is the one fx gives every stop hook. Each worker's own call then waits for that
// worker alone, so what was hooked before a worker, its broker's producer included, still stops after it.
func (s *workerStops) stop(ctx context.Context, w *Worker) error {
	s.mu.Lock()

	for other, stopped := range s.running {
		if stopped == nil {
			result := make(chan error, 1)
			s.running[other] = result

			go func() { result <- other.Stop(ctx) }()
		}
	}

	stopped := s.running[w]
	s.mu.Unlock()

	return <-stopped
}

// appendHooks adds to lc what opens w's receiving halves as the app starts, and drains w and closes them as it stops,
// together with the others in stops.
func (w *Worker) appendHooks(lc fx.Lifecycle, stops *workerStops) {
	lc.Append(fx.StartHook(w.prepare))

	// Stop closes the halves together, so these hooks close one only when a start fails before every half has opened.
	for _, c := range w.consumers {
		lc.Append(fx.StartStopHook(
			func(ctx context.Context) error { return w.open(ctx, c) },
			func(ctx context.Context) error {
				ctx, cancel := closeContext(ctx)
				defer cancel()

				return w.closeConsumer(ctx, c)
			},
		))
	}

	// This one comes last, so a worker whose start fails part-way never joins the others.
	lc.Append(fx.StartStopHook(
		func() { stops.join(w) },
		func(ctx context.Context) error { return stops.stop(ctx, w) },
	))
}
