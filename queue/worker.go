package queue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"go.saifmahmud.name/pkg/codec"
)

// Receive failures are retried after a backoff starting at receiveRetryDelay and doubling up to receiveRetryMaxDelay;
// a lease renewal that fails without losing the lease is retried after renewRetryDelay, while the lease lasts.
const (
	receiveRetryDelay    = 100 * time.Millisecond
	receiveRetryMaxDelay = 10 * time.Second
	renewRetryDelay      = time.Second
)

// SettleTimeout is the time the worker gives attempts to wind down and settle: Worker.Stop cuts attempts off that long
// before its deadline, so they can wind down and their messages be handed back; a lease is renewed that long past its
// handler's timeout or the cut-off; and every settlement is bounded by it. The app's later stop steps are guaranteed
// only about half a second of the stop context, half of stopReserve, whatever handlers do, and half of that when the
// broker doesn't answer the close either.
const SettleTimeout = 5 * time.Second

// stopReserve is how much of Stop's context it keeps for the app's later stop steps: settlements still running that
// long before its deadline are cancelled, and half that long before it Stop returns, whatever attempts still run. The
// Producer cuts off its sends in flight by the same reserve.
const stopReserve = time.Second

// WorkerNameTag returns the name tag [ProvideBroker] provides the broker's [*Worker] under, for what reads its
// [Worker.Check].
func WorkerNameTag(broker string) string {
	return wiring.NameTag("worker", broker)
}

// WorkerParams is [NewWorker]'s input, for an app that builds its [Worker] without fx; [Module] builds one for each
// broker whose worker something asks for.
type WorkerParams struct {
	// Broker is the name of the broker the [Worker] receives from, which its spans, metrics, log records and errors carry.
	Broker string

	// Backend is the broker's backend, whose name labels the spans and metrics.
	Backend NamedBackend

	// Concurrency is how many attempts at a queue's messages run at once, for every queue [WorkerParams.Queues] doesn't
	// override. Zero means [DefaultConcurrency].
	Concurrency int

	// Queues overrides [WorkerParams.Concurrency] per queue, by name.
	Queues map[string]Limits

	// Handlers are the queues' handlers, one per queue, all of them on [WorkerParams.Broker].
	Handlers []Handler

	// Codecs join the binary protobuf, protojson and standard JSON codecs in the chain that decodes messages.
	Codecs []codec.Codec

	// Logger receives failed attempts, dead letters, drops, lost leases and receive failures, each record carrying the
	// broker's name as broker. Nil discards them.
	Logger *slog.Logger

	// TracerProvider, MeterProvider and Propagator record a consumer span per attempt, parented on the sender's
	// context the message carries, and count messages received, processed, retried, dead-lettered and dropped and
	// leases lost, when any is set. Each one absent is a no-op, never OpenTelemetry's global.
	TracerProvider trace.TracerProvider
	MeterProvider  metric.MeterProvider
	Propagator     propagation.TextMapPropagator
}

// Worker pulls the messages of each queue with a handler on one broker and runs the handler on them, settling each
// attempt by the queue's policy. Building it opens nothing: [Worker.Start] opens the backend's receiving halves,
// [Worker.Serve] runs the queues' workers and [Worker.Stop] drains them and closes the halves. [ProvideRunner] does the
// same through its hooks, so a command without the runner receives nothing and calls no handler; a Worker built by hand
// calls them itself.
type Worker struct {
	broker    string
	backend   Backend
	chain     codec.Chain
	consumers []*consumer
	logger    *slog.Logger
	instr     *instruments
	clock     clock

	serving atomic.Bool

	// active counts the goroutines Serve started, which run attempts in flight after Serve returns, until Stop.
	active sync.WaitGroup

	mu sync.Mutex

	// attempts is the parent of every attempt's context, and cancel cuts them off. settling ends every settlement and
	// lease renewal still running when Stop gives up on them, through stopSettling.
	attempts     context.Context
	cancel       context.CancelFunc
	settling     context.Context
	stopSettling context.CancelFunc

	// running holds the attempts in flight, so Stop can name those it leaves behind.
	running map[*runningAttempt]struct{}
}

// runningAttempt is an attempt in flight.
type runningAttempt struct {
	queue string
	id    string
}

// consumer is one queue's handler, policy, concurrency and receiving half.
type consumer struct {
	name        string
	handler     Handler
	policy      Policy
	concurrency int

	mu       sync.Mutex
	receiver Receiver

	// failing is set from the first failed Receive of an outage, by any of the queue's workers, until one succeeds,
	// so the queue logs once per outage whatever its concurrency.
	failing atomic.Bool
}

// clock is the time the worker paces lease renewals and receive retries by. Tests replace it. Waits are for a time,
// not a duration, so a renewal falls due when it should however late the wait is registered.
type clock struct {
	now   func() time.Time
	until func(t time.Time) <-chan time.Time
}

// after returns a channel that receives once d has passed on c.
func (c clock) after(d time.Duration) <-chan time.Time {
	return c.until(c.now().Add(d))
}

// NewWorker returns a [Worker] for p.Handlers, each queue's policy resolved from its handler's own, then s, then the
// defaults, and its concurrency from p.Queues, then p.Concurrency. It checks s and each handler's policy, failing with
// an error naming the field path of each problem, such as Settings.Policy.MaxAttempts. It fails with [ErrInvalidQueue]
// for a handler's queue name, [ErrUndeclared] for a handler on another broker than p.Broker, naming both, or a key
// under p.Queues naming no queue with a handler, [ErrDuplicateHandler] for two handlers on one queue, and when the
// codec chain can't be built ([ErrUnreadableCodec], or [codec.NewChain]'s errors).
func NewWorker(s Settings, p WorkerParams) (*Worker, error) {
	if err := s.check(); err != nil {
		return nil, fmt.Errorf("validating settings: %w", err)
	}

	names := make([]string, 0, len(p.Handlers))

	for _, h := range p.Handlers {
		if err := checkQueue(h.queue); err != nil {
			return nil, fmt.Errorf("registering handler: %w", err)
		}

		if h.broker != p.Broker {
			return nil, fmt.Errorf(
				"%w: queue: the handler of queue %q is on broker %q, and the worker on %q",
				ErrUndeclared,
				h.queue,
				h.broker,
				p.Broker,
			)
		}

		if err := h.policy.check(); err != nil {
			return nil, fmt.Errorf("validating policy of queue %q: %w", h.queue, err)
		}

		names = append(names, h.queue)
	}

	if err := checkHandlerQueues(p.Broker, names); err != nil {
		return nil, err
	}

	if err := checkEntries(p.Broker, p.Queues, names); err != nil {
		return nil, err
	}

	chain, err := newChain(p.Codecs)
	if err != nil {
		return nil, err
	}

	instr, err := newInstruments(p.Broker, p.Backend.Name, p.TracerProvider, p.MeterProvider, p.Propagator)
	if err != nil {
		return nil, err
	}

	logger := p.Logger

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	logger = logger.With(slog.String("broker", p.Broker))
	consumers := make([]*consumer, 0, len(p.Handlers))

	for _, h := range p.Handlers {
		consumers = append(consumers, &consumer{
			name:        h.queue,
			handler:     h,
			policy:      s.resolve(h.policy),
			concurrency: cmp.Or(p.Queues[h.queue].Concurrency, p.Concurrency, DefaultConcurrency),
		})
	}

	slices.SortFunc(consumers, func(a, b *consumer) int { return strings.Compare(a.name, b.name) })

	attempts, cancel := context.WithCancel(context.Background())
	settling, stopSettling := context.WithCancel(context.Background())

	return &Worker{
		broker:    p.Broker,
		backend:   p.Backend.Backend,
		chain:     chain,
		consumers: consumers,
		logger:    logger,
		instr:     instr,
		clock: clock{
			now:   time.Now,
			until: func(t time.Time) <-chan time.Time { return time.After(time.Until(t)) },
		},
		attempts:     attempts,
		cancel:       cancel,
		settling:     settling,
		stopSettling: stopSettling,
		running:      map[*runningAttempt]struct{}{},
	}, nil
}

// Check returns a check that fails with ErrNotServing until Serve is receiving every queue with a handler, and once
// it stops. An app can add it to its readiness. It covers the runner's lifecycle, not the broker's health: it keeps
// passing while Receive fails, so a broker outage doesn't take every replica out of readiness at once. The queue's
// "queue receive failing" warning and the connection's own check report the broker.
func (w *Worker) Check() func(ctx context.Context) error {
	return func(context.Context) error {
		if !w.serving.Load() {
			return ErrNotServing
		}

		return nil
	}
}

// Start opens the backend's receiving half for every queue with a handler, returning once each can receive. It
// fails with the backend's error, which wraps ErrPolicyUnsupported when its broker can't carry out a queue's policy,
// naming the queue; the halves it opened are closed again. A Worker built by hand calls it before Serve.
func (w *Worker) Start(ctx context.Context) error {
	w.prepare()

	for i, c := range w.consumers {
		if err := w.open(ctx, c); err != nil {
			for _, opened := range w.consumers[:i] {
				_ = w.closeConsumer(ctx, opened)
			}

			return err
		}
	}

	return nil
}

// Serve runs each queue's workers, as many as its concurrency, until ctx ends, then returns nil. Each worker takes a
// delivery from its queue, decodes it, runs the handler under the queue's timeout, renewing a delivery's lease while
// it runs, and settles it by the queue's policy. A failing Receive is logged once per run of failures and retried
// with backoff. When ctx ends, the workers take no more deliveries, but attempts in flight carry on until Stop. It
// fails with ErrNotServing when Start hasn't opened every queue.
func (w *Worker) Serve(ctx context.Context) error {
	receivers := make([]Receiver, len(w.consumers))

	for i, c := range w.consumers {
		c.mu.Lock()
		receivers[i] = c.receiver
		c.mu.Unlock()

		if receivers[i] == nil {
			return fmt.Errorf("%w: queue %q on broker %q not open", ErrNotServing, c.name, w.broker)
		}
	}

	for i, c := range w.consumers {
		for range c.concurrency {
			w.active.Go(func() { w.consume(ctx, c, receivers[i]) })
		}
	}

	w.serving.Store(true)

	<-ctx.Done()

	w.serving.Store(false)

	return nil
}

// Stop waits for the attempts in flight once Serve has returned, until SettleTimeout before ctx's deadline, or
// until ctx ends when it has none, then cancels the rest and hands each one's message back to its queue, so another
// consumer takes it at once and the cut-off attempt doesn't count; then it closes the receiving halves, together and
// for no longer than closeTimeout. An attempt whose handler returns nil once cancelled is acknowledged. Every
// settlement is bounded by SettleTimeout, and those still running stopReserve before ctx's deadline are cancelled.
// Both keep some of ctx for the app's later stop steps. A Worker built by hand calls it once Serve has returned.
func (w *Worker) Stop(ctx context.Context) error {
	w.drain(ctx)

	closeCtx, cancel := closeContext(ctx)
	defer cancel()

	errs := make([]error, len(w.consumers))

	var closing sync.WaitGroup

	for i, c := range w.consumers {
		closing.Go(func() { errs[i] = w.closeConsumer(closeCtx, c) })
	}

	closing.Wait()

	return errors.Join(errs...)
}

// prepare readies the worker to run attempts again after a Stop.
func (w *Worker) prepare() {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.attempts.Err() != nil {
		w.attempts, w.cancel = context.WithCancel(context.Background())
	}

	if w.settling.Err() != nil {
		w.settling, w.stopSettling = context.WithCancel(context.Background())
	}
}

// checkEntries returns [ErrUndeclared], joined, for each key under the broker's queues, in sorted order, that names
// none of the queues with a handler on it.
func checkEntries(broker string, queues map[string]Limits, handled []string) error {
	var errs []error

	for _, name := range slices.Sorted(maps.Keys(queues)) {
		if !slices.Contains(handled, name) {
			errs = append(errs, fmt.Errorf("%w: %s.%s.queues.%s names no queue with a handler; %s", ErrUndeclared,
				queueSection, broker, name, nameList("handled", slices.Sorted(slices.Values(handled)))))
		}
	}

	return errors.Join(errs...)
}

// open opens c's receiving half.
func (w *Worker) open(ctx context.Context, c *consumer) error {
	r, err := w.backend.OpenReceiver(ctx, c.name, ReceiveOptions{
		HandlerTimeout: c.policy.HandlerTimeout + SettleTimeout,
		Concurrency:    c.concurrency,
		MaxAttempts:    c.policy.MaxAttempts,
	})
	if err != nil {
		return fmt.Errorf("opening receiver for queue %q on broker %q: %w", c.name, w.broker, err)
	}

	c.mu.Lock()
	c.receiver = r
	c.mu.Unlock()

	return nil
}

// closeConsumer closes c's receiving half, if it's open.
func (w *Worker) closeConsumer(ctx context.Context, c *consumer) error {
	c.mu.Lock()
	r := c.receiver
	c.receiver = nil
	c.mu.Unlock()

	if r == nil {
		return nil
	}

	if err := r.Close(ctx); err != nil {
		return fmt.Errorf("closing receiver for queue %q on broker %q: %w", c.name, w.broker, err)
	}

	return nil
}

// drain waits for the goroutines Serve started until SettleTimeout before ctx's deadline, or until ctx ends
// when it has none, then cuts their attempts off and waits for them to settle until stopReserve before the deadline,
// or for SettleTimeout without one. Settlements and lease renewals still running then are cancelled, and half
// of stopReserve later it returns whatever attempts still run, so the app's later stop steps keep the rest of ctx.
func (w *Worker) drain(ctx context.Context) {
	done := make(chan struct{})

	go func() {
		w.active.Wait()
		close(done)
	}()

	deadline, hasDeadline := ctx.Deadline()

	if hasDeadline {
		if waitFor(done, deadline.Add(-SettleTimeout)) {
			return
		}
	} else {
		select {
		case <-done:
			return
		case <-ctx.Done():
		}
	}

	w.mu.Lock()
	cancel, stopSettling := w.cancel, w.stopSettling
	w.mu.Unlock()

	cancel()

	// Without a deadline ctx has already ended, so the cut-off attempts get SettleTimeout of their own.
	settleBy := time.Now().Add(SettleTimeout)

	if hasDeadline {
		settleBy = deadline.Add(-stopReserve)
	}

	if waitFor(done, settleBy) {
		return
	}

	stopSettling()

	if waitFor(done, settleBy.Add(stopReserve/2)) {
		return
	}

	// A handler that ignores its context can't be stopped; it's left behind so the app's later stop steps run.
	w.mu.Lock()
	stuck := slices.Collect(maps.Keys(w.running))
	w.mu.Unlock()

	for _, r := range stuck {
		w.logger.LogAttrs(ctx, slog.LevelError, "queue attempt still running after stop",
			slog.String("queue", r.queue), slog.String("id", r.id))
	}
}

// waitFor waits for done until at, reporting whether done closed.
func waitFor(done <-chan struct{}, at time.Time) bool {
	t := time.NewTimer(time.Until(at))
	defer t.Stop()

	select {
	case <-done:
		return true
	case <-t.C:
		return false
	}
}

// consume takes deliveries from r and runs an attempt at each, one at a time, until ctx ends. A delivery taken as ctx
// ends is handed straight back.
func (w *Worker) consume(ctx context.Context, c *consumer, r Receiver) {
	delay := receiveRetryDelay

	for {
		d, err := r.Receive(ctx)

		if ctx.Err() != nil {
			if err == nil {
				w.release(ctx, c, d)
			}

			return
		}

		if err != nil {
			if c.failing.CompareAndSwap(false, true) {
				w.logger.LogAttrs(ctx, slog.LevelWarn, "queue receive failing",
					slog.String("queue", c.name), slog.String("error", err.Error()))
			}

			select {
			case <-ctx.Done():
				return
			case <-w.clock.after(delay):
			}

			delay = min(delay*2, receiveRetryMaxDelay)

			continue
		}

		c.failing.Store(false)

		delay = receiveRetryDelay

		w.attempt(c, d)
	}
}

// release hands back a delivery taken as the worker stopped receiving, before any attempt ran.
func (w *Worker) release(ctx context.Context, c *consumer, d Delivery) {
	ctx, cancel := w.settleContext(ctx)
	defer cancel()

	if err := d.Release(ctx); err != nil {
		w.logger.LogAttrs(ctx, slog.LevelWarn, "releasing queue message",
			slog.String("queue", c.name), slog.String("id", d.Message().ID), slog.String("error", err.Error()))
	}
}

// attempt runs one attempt at d: decodes its message, runs c's handler on it under the queue's timeout, renewing its
// lease meanwhile, and settles it as decide says.
func (w *Worker) attempt(c *consumer, d Delivery) {
	m, n := d.Message(), d.Attempt()

	r := &runningAttempt{queue: c.name, id: m.ID}

	w.mu.Lock()
	parent := w.attempts
	w.running[r] = struct{}{}
	w.mu.Unlock()

	defer func() {
		w.mu.Lock()
		delete(w.running, r)
		w.mu.Unlock()
	}()

	w.instr.received(parent, c.name)

	ctx := context.WithValue(parent, deliveryKey{}, DeliveryInfo{
		ID:       m.ID,
		Broker:   w.broker,
		Queue:    c.name,
		Attempt:  n,
		Metadata: m.Metadata,
	})

	w.instr.process(ctx, c.name, m, n, func(ctx context.Context) (settlement, error) {
		leaseCtx, cancelLease := context.WithCancelCause(ctx)
		defer cancelLease(nil)

		// lost records a lost lease where Stop's cancellation of the attempt, which may come first and fix leaseCtx's
		// cause, can't hide it.
		var lost atomic.Bool

		loseLease := func(err error) {
			lost.Store(true)
			cancelLease(err)
		}

		runCtx, cancel := context.WithTimeoutCause(leaseCtx, c.policy.HandlerTimeout, ErrHandlerTimeout)
		stopRenewing := w.renew(leaseCtx, runCtx, loseLease, c, d)
		undecodable, err := w.run(runCtx, c.handler, m)

		timedOut := errors.Is(context.Cause(runCtx), ErrHandlerTimeout)

		cancel()

		// Renewing stops before the lease is judged, so a loss reported after the handler returned, or after its
		// timeout fired, still counts.
		stopRenewing()

		if err != nil && timedOut && !errors.Is(err, ErrHandlerTimeout) {
			err = fmt.Errorf("%w: %w", ErrHandlerTimeout, err)
		}

		out := c.policy.decide(n, result{
			err:         err,
			leaseLost:   lost.Load(),
			stopped:     parent.Err() != nil,
			undecodable: undecodable,
		})

		if settleErr := w.settle(ctx, c, d, n, out, err); settleErr != nil {
			return settleNone, errors.Join(err, fmt.Errorf("settling: %w", settleErr))
		}

		return out.settlement, err
	})
}

// run decodes m into a new value of h's type and calls h with it, recovering a panic in either as ErrHandlerPanic,
// logged with its stack whatever the attempt's settlement turns out to be.
// It reports whether the body failed to decode, in which case h isn't called.
func (w *Worker) run(ctx context.Context, h Handler, m Message) (bool, error) {
	var (
		undecodable bool
		err         error
	)

	func() {
		defer func() {
			if v := recover(); v != nil {
				p := &panicError{value: v, stack: debug.Stack()}
				err = p

				w.logger.LogAttrs(ctx, slog.LevelError, "queue handler panicked",
					slog.String("queue", h.queue),
					slog.String("id", m.ID),
					slog.String("error", p.Error()),
					slog.String("stack", string(p.stack)))
			}
		}()

		target, call := h.prepare()

		if err = decode(w.chain, m.ContentType, m.Body, target); err != nil {
			undecodable = true

			return
		}

		err = call(ctx)
	}()

	return undecodable, err
}

// settle carries out out on d, then logs and counts what it settled, or logs a settlement that failed and returns its
// error. A settlement that fails with ErrLeaseLost is counted as a lost lease, and nothing else: the broker has the
// message back.
func (w *Worker) settle(ctx context.Context, c *consumer, d Delivery, attempt int, out outcome, cause error) error {
	if out.settlement == settleNone {
		return nil
	}

	sctx, cancel := w.settleContext(ctx)
	defer cancel()

	attrs := []slog.Attr{
		slog.String("queue", c.name),
		slog.String("id", d.Message().ID),
		slog.Int("attempt", attempt),
	}

	if cause != nil {
		attrs = append(attrs, slog.String("error", cause.Error()))
	}

	var err error

	switch out.settlement {
	case settleNone:
	case settleAck:
		err = d.Ack(sctx)
	case settleRetry:
		err = d.Retry(sctx, out.after)
	case settleRelease:
		err = d.Release(sctx)
	case settleDeadLetter:
		err = d.DeadLetter(sctx, out.deadLetter+": "+cause.Error())
	}

	if err == nil {
		w.settled(ctx, c, out, attrs)

		return nil
	}

	if errors.Is(err, ErrLeaseLost) {
		w.instr.loseLease(ctx, c.name)
	}

	w.logger.LogAttrs(ctx, slog.LevelWarn, "settling queue message",
		slog.String("queue", c.name),
		slog.String("id", d.Message().ID),
		slog.String("settlement", out.settlement.String()),
		slog.String("error", err.Error()))

	return err
}

// settled logs and counts a drop, a retry or a dead letter once its settlement has succeeded.
func (w *Worker) settled(ctx context.Context, c *consumer, out outcome, attrs []slog.Attr) {
	switch {
	case out.dropped != "":
		w.instr.drop(ctx, c.name, out.dropped)
		w.logger.LogAttrs(
			ctx,
			slog.LevelWarn,
			"queue message dropped",
			append(attrs, slog.String("reason", out.dropped))...)
	case out.settlement == settleRetry:
		w.instr.retry(ctx, c.name)
		w.logger.LogAttrs(
			ctx,
			slog.LevelWarn,
			"queue message retried",
			append(attrs, slog.Duration("after", out.after))...)
	case out.settlement == settleDeadLetter:
		w.instr.deadLetter(ctx, c.name, out.deadLetter)
		w.logger.LogAttrs(ctx, slog.LevelWarn, "queue message dead-lettered",
			append(attrs, slog.String("reason", out.deadLetter))...)
	}
}

// settleContext returns the context a settlement of an attempt under ctx runs on: ctx's values, without its
// cancellation, bounded by SettleTimeout and ended when Stop gives up on settlements.
func (w *Worker) settleContext(ctx context.Context) (context.Context, context.CancelFunc) {
	w.mu.Lock()
	settling := w.settling
	w.mu.Unlock()

	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), SettleTimeout)
	stop := context.AfterFunc(settling, cancel)

	return sctx, func() {
		stop()
		cancel()
	}
}

// renew renews d's lease, when it has one, at two-thirds of the time left before it lapses, until the returned
// function is called. Each renewal may take until the lease lapses. A renewal failing with ErrLeaseLost, or the lease
// lapsing first, cancels ctx with ErrLeaseLost as the cause, logged once and counted; any other failure is retried
// shortly. Renewing outlives run, the handler's own context, by SettleTimeout, so a handler winding down after
// its timeout or Stop's cut-off keeps its lock, but a stuck one lets it lapse, which counts as losing it. Renewing
// ends quietly when Stop gives up on settlements. The returned function stops renewing and waits for it to stop.
func (w *Worker) renew(
	ctx, run context.Context,
	lose func(err error),
	c *consumer,
	d Delivery,
) func() {
	lease, ok := d.(Lease)

	if !ok {
		return func() {}
	}

	w.mu.Lock()
	settling := w.settling
	w.mu.Unlock()

	renewCtx, cancelRenewals := context.WithCancel(context.WithoutCancel(ctx))
	stopOnSettling := context.AfterFunc(settling, cancelRenewals)
	done, stopped := make(chan struct{}), make(chan struct{})

	go func() {
		defer close(stopped)

		w.renewLoop(renewCtx, done, run.Done(), lease, func(err error) { w.loseLease(ctx, lose, c, d, err) })
	}()

	return func() {
		close(done)
		<-stopped
		stopOnSettling()
		cancelRenewals()
	}
}

// renewal is a Renew call's result.
type renewal struct {
	expiry time.Time
	err    error
}

// renewLoop renews lease as renew describes until done closes or renewCtx ends, calling lose when the lease is lost.
// runDone closes when the handler's context ends.
func (w *Worker) renewLoop(
	renewCtx context.Context,
	done <-chan struct{},
	runDone <-chan struct{},
	lease Lease,
	lose func(err error),
) {
	expiry := lease.Expiry()
	next := w.clock.now().Add(expiry.Sub(w.clock.now()) * 2 / 3)
	renewing := true

	var grace <-chan time.Time

	for {
		select {
		case <-done:
			return
		case <-renewCtx.Done():
			return
		case <-runDone:
			runDone, grace = nil, w.clock.after(SettleTimeout)

			continue
		case <-grace:
			grace, renewing, next = nil, false, expiry

			continue
		case <-w.clock.until(next):
		}

		now := w.clock.now()

		if !now.Before(expiry) {
			lose(ErrLeaseLost)

			return
		}

		if !renewing || now.Before(next) {
			continue
		}

		r, ended := w.renewOnce(renewCtx, done, lease, expiry)

		switch {
		case ended:
			return
		case r.err == nil:
			expiry = r.expiry
			now = w.clock.now()
			next = now.Add(expiry.Sub(now) * 2 / 3)
		case errors.Is(r.err, ErrLeaseLost):
			lose(r.err)

			return
		default:
			next = minTime(w.clock.now().Add(renewRetryDelay), expiry)
		}
	}
}

// renewOnce calls lease.Renew, giving up on it when the lease lapses at expiry, which it reports as ErrLeaseLost. When
// done closes, it cancels the call and waits for it until expiry, so a loss it reports, or the lease lapsing, as the
// attempt finishes still counts; otherwise it reports ended. When renewCtx ends, it abandons the call and reports
// ended.
func (w *Worker) renewOnce(
	renewCtx context.Context,
	done <-chan struct{},
	lease Lease,
	expiry time.Time,
) (renewal, bool) {
	callCtx, cancel := context.WithCancel(renewCtx)
	defer cancel()

	result := make(chan renewal, 1)

	go func() {
		next, err := lease.Renew(callCtx)

		result <- renewal{expiry: next, err: err}
	}()

	select {
	case r := <-result:
		return r, false
	case <-w.clock.until(expiry):
		return renewal{err: fmt.Errorf("%w: lease lapsed while renewing", ErrLeaseLost)}, false
	case <-done:
		cancel()

		select {
		case r := <-result:
			if errors.Is(r.err, ErrLeaseLost) {
				return r, false
			}
		case <-w.clock.until(expiry):
			return renewal{err: fmt.Errorf("%w: lease lapsed while renewing", ErrLeaseLost)}, false
		case <-renewCtx.Done():
		}

		return renewal{}, true
	case <-renewCtx.Done():
		return renewal{}, true
	}
}

// minTime returns the earlier of a and b.
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}

	return b
}

// loseLease cancels an attempt whose lease was lost with err, which wraps ErrLeaseLost, as its context's cause, and
// logs and counts it.
func (w *Worker) loseLease(ctx context.Context, lose func(err error), c *consumer, d Delivery, err error) {
	lose(err)
	w.instr.loseLease(ctx, c.name)
	w.logger.LogAttrs(ctx, slog.LevelWarn, "queue message lease lost",
		slog.String("queue", c.name),
		slog.String("id", d.Message().ID),
		slog.String("error", err.Error()))
}
