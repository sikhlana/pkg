package broadcast

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/codec"
)

// ReceiverParams is NewReceiver's input.
type ReceiverParams struct {
	fx.In

	// Config names the backend's mode, which labels the receiver's spans and metrics as it's given: Module resolves an
	// unset mode first, while a Receiver built by hand with an unset mode labels them with the empty mode. The receiver
	// needs no heartbeat when Backend is [Local] or the mode is local, as for a Local behind a wrapper.
	Config Config

	// Backend is the backend Config.Mode selects. Module selects it from the registered backends.
	Backend Backend `name:"broadcast:backend::selected"`

	// Subscribers are the handlers messages are handed to, by topic.
	Subscribers []Subscriber `group:"broadcast:subscriber"`

	// Codecs join the standard JSON codec in the chain that decodes messages for subscribers.
	Codecs []codec.Codec `group:"broadcast:codec"`

	// Logger receives dropped messages, subscribers' failures and heartbeat outages. Nil, or none in the graph,
	// discards them.
	Logger *slog.Logger `optional:"true"`

	// TracerProvider, MeterProvider and Propagator record a consumer span per subscriber call, parented on the
	// sender's context the frame carries, and count messages received, processed, failed and dropped and heartbeats
	// missed, when any is set. Each one absent is a no-op, never OpenTelemetry's global.
	TracerProvider trace.TracerProvider          `optional:"true"`
	MeterProvider  metric.MeterProvider          `optional:"true"`
	Propagator     propagation.TextMapPropagator `optional:"true"`
}

// Receiver hands each message the backend delivers to every subscriber of its topic. Building it opens nothing:
// Start opens the backend's subscribe half, Serve serves it and Stop closes it. ProvideRunner calls them, so a
// command without the runner subscribes to nothing and calls no subscriber, its own broadcasts' included; a Receiver
// built by hand calls them itself. Within a process, a topic's subscribers are called one message at a time, in the
// order the messages arrived, and each topic is handled apart from the others.
type Receiver struct {
	backend  Backend
	isLocal  bool
	chain    codec.Chain
	queues   map[string]*queue
	topics   []string
	logger   *slog.Logger
	instr    *instruments
	interval time.Duration
	timeout  time.Duration

	// origin is the process's own, and broadcaster the Broadcaster built over the Receiver, which sends its heartbeat.
	// NewBroadcaster sets both before the app starts.
	origin      string
	broadcaster *Broadcaster

	// elapsed is monotonic time since the Receiver was built, and tick paces the heartbeat. Tests replace them.
	elapsed func() time.Duration
	tick    func(d time.Duration) (<-chan time.Time, func())

	serving atomic.Bool

	// lastHeartbeat is elapsed's reading, in nanoseconds, when the last heartbeat arrived or serving started, so
	// heartbeat ages never depend on the wall clock.
	lastHeartbeat atomic.Int64

	// badFrames is set from the first undecodable frame until a frame decodes again, so only the first of a run logs.
	badFrames atomic.Bool

	mu  sync.Mutex
	sub Subscription
}

// queue holds one topic's messages awaiting its subscribers.
type queue struct {
	topic       string
	subscribers []Subscriber
	deliveries  chan delivery

	// takesOwn is set when a subscriber takes the process's own messages, so without one their local copies aren't
	// queued.
	takesOwn bool

	// dropping is set from the topic's first drop until it next queues a message, so only the first drop of an
	// episode logs.
	dropping atomic.Bool

	// failing marks, by index in subscribers, each subscriber whose last call failed, so only the first failure of an
	// episode logs. Only the topic's worker touches it.
	failing []bool
}

// drain empties the queue. Only Serve calls it, once the topic's worker has stopped.
func (q *queue) drain() {
	for {
		select {
		case <-q.deliveries:
		default:
			return
		}
	}
}

// delivery is a message in a topic's queue, marked when it's the process's own local copy.
type delivery struct {
	msg message
	own bool
}

// NewReceiver returns a Receiver for p.Subscribers, its topic queues sized and its heartbeat paced by s. It checks s,
// failing with an error naming the field path of each problem, such as Settings.QueueSize, ErrHeartbeatTimeout among
// them when the resolved heartbeat timeout isn't longer than the resolved interval. It fails with ErrInvalidTopic or
// ErrReservedTopic for a subscriber's topic, and when the codec chain can't be built (ErrUnreadableCodec, or
// codec.NewChain's errors).
func NewReceiver(s Settings, p ReceiverParams) (*Receiver, error) {
	if err := s.check(); err != nil {
		return nil, fmt.Errorf("validating settings: %w", err)
	}

	interval, timeout, size := s.heartbeatInterval(), s.heartbeatTimeout(), s.queueSize()

	queues := map[string]*queue{}

	for _, sub := range p.Subscribers {
		if err := checkTopic(sub.topic); err != nil {
			return nil, fmt.Errorf("registering subscriber: %w", err)
		}

		q := queues[sub.topic]

		if q == nil {
			q = &queue{topic: sub.topic, deliveries: make(chan delivery, size)}
			queues[sub.topic] = q
		}

		q.subscribers = append(q.subscribers, sub)
		q.failing = append(q.failing, false)
		q.takesOwn = q.takesOwn || !sub.skipSelf
	}

	chain, err := newChain(p.Codecs)
	if err != nil {
		return nil, err
	}

	instr, err := newInstruments(p.Config.Mode, p.TracerProvider, p.MeterProvider, p.Propagator)
	if err != nil {
		return nil, err
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	base := time.Now()

	return &Receiver{
		backend:  p.Backend,
		isLocal:  isLocal(p.Backend) || p.Config.Mode == localName,
		chain:    chain,
		queues:   queues,
		topics:   append(slices.Sorted(maps.Keys(queues)), heartbeatTopic),
		logger:   logger,
		instr:    instr,
		interval: interval,
		timeout:  timeout,
		elapsed:  func() time.Duration { return time.Since(base) },
		tick: func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTicker(d)

			return t.C, t.Stop
		},
	}, nil
}

// subscribed reports whether a subscriber of r subscribes to topic. A nil Receiver has no subscribers.
func (r *Receiver) subscribed(topic string) bool {
	return r != nil && r.queues[topic] != nil
}

// Check returns a check that fails with ErrNotServing until the runner serves the receiver's subscription, and
// whenever it stops serving. An app can add it to its readiness.
func (r *Receiver) Check() func(ctx context.Context) error {
	return func(context.Context) error {
		if !r.serving.Load() {
			return ErrNotServing
		}

		return nil
	}
}

// Start opens the backend's subscribe half for every subscribed topic and the heartbeat's, returning once it can
// serve. ProvideRunner calls it while the app starts; a Receiver built by hand calls it before Serve.
func (r *Receiver) Start(ctx context.Context) error {
	sub, err := r.backend.OpenSubscriber(ctx, slices.Clone(r.topics))
	if err != nil {
		return fmt.Errorf("opening subscriber: %w", err)
	}

	r.mu.Lock()
	r.sub = sub
	r.mu.Unlock()

	return nil
}

// Serve starts a worker per topic and, unless the backend is local, the heartbeat, then serves the subscription
// Start opened until ctx ends, returning nil or ctx's error, or the subscription's own failure. The workers stop with
// it, finishing the message in hand; queued messages are dropped, so a later Serve starts with empty queues. The heartbeat goes through the Broadcaster built
// over the Receiver; one no Broadcaster was built over sends none, though it still counts its peers'. It fails with
// ErrNotServing when Start hasn't opened the subscription.
func (r *Receiver) Serve(ctx context.Context) error {
	r.mu.Lock()
	sub := r.sub
	r.mu.Unlock()

	if sub == nil {
		return ErrNotServing
	}

	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup

	for _, q := range r.queues {
		wg.Go(func() { r.work(workCtx, q) })
	}

	r.lastHeartbeat.Store(int64(r.elapsed()))
	r.serving.Store(true)

	if !r.isLocal && r.broadcaster != nil {
		wg.Go(func() { r.beat(workCtx, r.broadcaster) })
	}

	err := sub.Serve(ctx, r.deliver)

	r.serving.Store(false)
	cancel()
	wg.Wait()

	for _, q := range r.queues {
		q.drain()
	}

	if err != nil {
		return fmt.Errorf("serving subscription: %w", err)
	}

	return nil
}

// Stop closes the backend's subscribe half, if Start opened it. ProvideRunner calls it when the app stops; a
// Receiver built by hand calls it once Serve has returned.
func (r *Receiver) Stop(ctx context.Context) error {
	r.mu.Lock()
	sub := r.sub
	r.sub = nil
	r.mu.Unlock()

	if sub == nil {
		return nil
	}

	if err := sub.Close(ctx); err != nil {
		return fmt.Errorf("closing subscriber: %w", err)
	}

	return nil
}

// deliver unframes a frame the backend received and queues it for its topic's subscribers. It records a heartbeat,
// its own echo included, drops any other frame the process sent itself, and discards one on a topic nothing
// subscribes to. A frame that doesn't decode is dropped and counted.
func (r *Receiver) deliver(ctx context.Context, f []byte) {
	m, err := unframe(f)
	if err != nil {
		r.instr.drop(ctx, "", reasonBadFrame)

		if r.badFrames.CompareAndSwap(false, true) {
			r.logger.WarnContext(ctx, "dropping broadcast frames", slog.String("error", err.Error()))
		}

		return
	}

	r.badFrames.Store(false)

	if m.topic == heartbeatTopic {
		r.lastHeartbeat.Store(int64(r.elapsed()))

		return
	}

	if m.origin == r.origin {
		return
	}

	if q := r.queues[m.topic]; q != nil {
		r.enqueue(ctx, q, delivery{msg: m})
	}
}

// enqueueOwn queues the local copy of a message the process broadcast for its topic's subscribers, unless they all skip
// it. While the receiver doesn't serve, the copy is dropped and counted.
func (r *Receiver) enqueueOwn(ctx context.Context, m message) {
	q := r.queues[m.topic]

	if q == nil || !q.takesOwn {
		return
	}

	if !r.serving.Load() {
		r.instr.drop(ctx, m.topic, reasonNotServing)

		return
	}

	r.enqueue(ctx, q, delivery{msg: m, own: true})
}

// enqueue queues d for q's subscribers, dropping it when the queue is full. Every drop is counted; only the first of an
// episode, which ends when the topic next queues a message, logs.
func (r *Receiver) enqueue(ctx context.Context, q *queue, d delivery) {
	select {
	case q.deliveries <- d:
		q.dropping.Store(false)
		r.instr.received(ctx, q.topic)
	default:
		r.instr.drop(ctx, q.topic, reasonQueueFull)

		if q.dropping.CompareAndSwap(false, true) {
			r.logger.WarnContext(ctx, "dropping broadcast messages: topic queue full", slog.String("topic", q.topic))
		}
	}
}

// work hands q's messages to its subscribers, one message at a time, until ctx ends. A message taken once ctx has
// ended is dropped, so no subscriber runs after the receiver stops. Every failure is counted; only the first of each
// subscriber's episode, which ends when it next succeeds, logs.
func (r *Receiver) work(ctx context.Context, q *queue) {
	for {
		var d delivery

		select {
		case <-ctx.Done():
			return
		case d = <-q.deliveries:
		}

		if ctx.Err() != nil {
			return
		}

		for i, s := range q.subscribers {
			if d.own && s.skipSelf {
				continue
			}

			err := r.call(ctx, q.topic, s, d.msg)

			if err != nil && !q.failing[i] {
				r.logFailure(ctx, q.topic, s, err)
			}

			q.failing[i] = err != nil
		}
	}
}

// logFailure logs the first failure of an episode of s on topic, naming s by the type it decodes into, which stays the
// same across starts and replicas, and adding the stack of a recovered panic.
func (r *Receiver) logFailure(ctx context.Context, topic string, s Subscriber, err error) {
	attrs := []slog.Attr{
		slog.String("topic", topic),
		slog.String("type", s.typeName),
		slog.String("error", err.Error()),
	}

	if p, ok := errors.AsType[*panicError](err); ok {
		attrs = append(attrs, slog.String("stack", string(p.stack)))
	}

	r.logger.LogAttrs(ctx, slog.LevelWarn, "broadcast subscriber failing", attrs...)
}

// call decodes m for s and calls it, counting a failure and returning it. A panic while decoding or in the handler is
// recovered as the subscriber's failure, ErrSubscriberPanic, so the topic's other subscribers still run and the
// process keeps serving: every replica gets the same message, and a panic it causes would otherwise take every replica
// down at once.
func (r *Receiver) call(ctx context.Context, topic string, s Subscriber, m message) error {
	target, invoke := s.prepare()

	return r.instr.process(ctx, topic, m.metadata, func(ctx context.Context) error {
		var err error

		func() {
			defer func() {
				if v := recover(); v != nil {
					err = &panicError{value: v, stack: debug.Stack()}
				}
			}()

			if err = decode(r.chain, m.contentType, m.body, target); err == nil {
				err = invoke(ctx)
			}
		}()

		return err
	})
}

// isLocal reports whether b is the local backend, whose messages never leave the process, so the receiver needs no
// heartbeat whatever mode selected it. A Receiver also skips heartbeats under the mode local, for a Local behind a
// wrapper.
func isLocal(b Backend) bool {
	switch b.(type) {
	case Local, *Local:
		return true
	default:
		return false
	}
}
