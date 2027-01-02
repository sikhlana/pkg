package queue

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/codec"
)

// sendableQueue is the group of the queues the app declares, by [ProvideHandler] or [DeclareQueue], each with its
// broker, which the brokers' producers send to. It's queue's own, apart from the group fxwiring keeps for a declared
// kind.
const sendableQueue = `group:"queue:queue::sendable"`

// Sender sends values to the named queues of one broker. [*Producer] implements it, and [Brokers.Sender] hands out each
// broker's, so a test can swap in a spy.
type Sender interface {
	// Send sends v to the queue name, as Producer.Send does.
	Send(ctx context.Context, name string, v any, opts ...SendOption) error
}

// SendOption sets an optional property of a sent message.
type SendOption func(*sendOptions)

// sendOptions are a send's optional properties.
type sendOptions struct {
	id string
}

// ProducerParams is [NewProducer]'s input, for an app that builds its [Producer] without fx; [Module] builds one for each
// broker something sends to.
type ProducerParams struct {
	// Lifecycle opens the backend's send half when the app starts and closes it when the app stops.
	Lifecycle fx.Lifecycle

	// Broker is the name of the broker the [Producer] sends to, which its spans, metrics and errors carry.
	Broker string

	// Backend is the broker's backend, whose name labels the spans and metrics.
	Backend NamedBackend

	// Queues are the queues the [Producer] sends to. A name given twice counts once.
	Queues []string

	// Codecs join the binary protobuf, protojson and standard JSON codecs in the chain that encodes messages.
	Codecs []codec.Codec

	// TracerProvider, MeterProvider and Propagator record a producer span per send, carrying its context in the
	// message's metadata, and count messages sent, when any is set. Each one absent is a no-op, never OpenTelemetry's
	// global.
	TracerProvider trace.TracerProvider
	MeterProvider  metric.MeterProvider
	Propagator     propagation.TextMapPropagator
}

// Producer sends values to the named queues of one broker. It's safe for concurrent use.
type Producer struct {
	broker  string
	backend Backend
	queues  map[string]struct{}

	// declared describes the declared queues for an undeclared send's error, built before the sends, since input may
	// drive those.
	declared string
	chain    codec.Chain
	instr    *instruments

	mu     sync.Mutex
	sender SendCloser

	// sends is the parent of every send's context while the send half is open, and cancelSends cuts the sends in
	// flight off when close gives up waiting for them. inflight counts them.
	sends       context.Context
	cancelSends context.CancelFunc
	inflight    sync.WaitGroup
}

// WithID sets the message's ID, which every attempt at it sees, in place of a fresh UUIDv7. A deterministic ID lets a
// broker with duplicate detection drop a re-send, and a handler key its idempotency on the producer's own identity
// for the work. Empty leaves the ID generated.
func WithID(id string) SendOption {
	return func(o *sendOptions) {
		o.id = id
	}
}

// DeclareQueue declares the queue name on broker for sending, so the broker's sender sends to it though no handler in the
// app is on it, as when another service consumes it. A queue with a handler needs no DeclareQueue, and declaring a name
// twice counts once. An invalid queue name fails startup with [ErrInvalidQueue], an invalid broker name with
// [ErrInvalidName], and a broker no [ProvideBroker] declares with [ErrUndeclared].
func DeclareQueue(broker, name string) fx.Option {
	if err := errors.Join(wiring.CheckName(broker), checkQueue(name)); err != nil {
		return fx.Error(fmt.Errorf("declaring queue: %w", err))
	}

	return declareQueue(broker, name)
}

// declareQueue adds the queue name, already checked, to those the broker's producer sends to.
func declareQueue(broker, name string) fx.Option {
	return fx.Supply(fx.Annotate(brokerQueue{broker: broker, queue: name}, fx.ResultTags(sendableQueue)))
}

// NewProducer returns a Producer that sends to p.Queues and opens p.Backend's send half when the app starts and
// closes it when the app stops. It fails when the codec chain can't be built (ErrUnreadableCodec, or codec.NewChain's
// errors).
func NewProducer(p ProducerParams) (*Producer, error) {
	pr, err := newProducer(p)
	if err != nil {
		return nil, err
	}

	p.Lifecycle.Append(fx.StartStopHook(pr.open, pr.close))

	return pr, nil
}

// newProducer is [NewProducer] without the hooks, which it leaves to its caller.
func newProducer(p ProducerParams) (*Producer, error) {
	chain, err := newChain(p.Codecs)
	if err != nil {
		return nil, err
	}

	instr, err := newInstruments(p.Broker, p.Backend.Name, p.TracerProvider, p.MeterProvider, p.Propagator)
	if err != nil {
		return nil, err
	}

	pr := &Producer{
		broker:  p.Broker,
		backend: p.Backend.Backend,
		queues:  make(map[string]struct{}, len(p.Queues)),
		chain:   chain,
		instr:   instr,
	}

	pr.declare(p.Queues)

	return pr, nil
}

// declare adds names to the queues p sends to. It isn't safe beside a send, so it's called only while the app is built.
func (p *Producer) declare(names []string) {
	for _, name := range names {
		p.queues[name] = struct{}{}
	}

	p.declared = nameList("declared", slices.Sorted(maps.Keys(p.queues)))
}

// Send encodes v through the first codec in the chain that can encode it, a proto message as binary protobuf and any
// other value as JSON, and sends it to the queue name, returning once the backend reports the broker has it. The
// message carries a fresh UUIDv7 as its ID unless WithID sets one. Every send is traced and counted, a failed one with
// its error's type. It fails with ErrInvalidQueue for an invalid name, ErrEncodeFailed when the codec can't encode v,
// ErrUndeclared for a queue the app doesn't declare, reaching no backend, ErrNotStarted while the send half isn't
// open, and the backend's error, which wraps ErrNoRoute when the broker has no such queue and the backend can tell. A
// nil option is skipped.
func (p *Producer) Send(ctx context.Context, name string, v any, opts ...SendOption) error {
	var o sendOptions

	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}

	m := Message{ID: o.id, Metadata: map[string]string{}}

	// An invalid or undeclared name, perhaps built from input, is traced and counted under a fixed destination, so it
	// can't inflate the span names and the metric's cardinality.
	if err := p.check(name); err != nil {
		return p.instr.send(ctx, invalidDestination, m.Metadata, func(context.Context) error { return err })
	}

	return p.instr.send(ctx, name, m.Metadata, func(ctx context.Context) error {
		if m.ID == "" {
			id, err := uuid.NewV7()
			if err != nil {
				return fmt.Errorf("generating message id: %w", err)
			}

			m.ID = id.String()
		}

		trace.SpanFromContext(ctx).SetAttributes(semconv.MessagingMessageID(m.ID))

		ct, body, err := encode(p.chain, v)
		if err != nil {
			return err
		}

		m.ContentType, m.Body = ct, body

		return p.send(ctx, name, m)
	})
}

// check returns ErrInvalidQueue for an invalid queue name, and ErrUndeclared, naming the declared queues, for one
// the Producer doesn't send to.
func (p *Producer) check(name string) error {
	if err := checkQueue(name); err != nil {
		return err
	}

	if _, ok := p.queues[name]; !ok {
		return fmt.Errorf("%w: queue %q on broker %q, %s", ErrUndeclared, name, p.broker, p.declared)
	}

	return nil
}

// send hands m to the send half, on a context close cancels once it gives up waiting for sends in flight.
func (p *Producer) send(ctx context.Context, name string, m Message) error {
	p.mu.Lock()

	s, sends := p.sender, p.sends

	if s == nil {
		p.mu.Unlock()

		return ErrNotStarted
	}

	p.inflight.Add(1)
	p.mu.Unlock()

	defer p.inflight.Done()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	stop := context.AfterFunc(sends, cancel)
	defer stop()

	if err := s.Send(ctx, name, m); err != nil {
		return fmt.Errorf("sending: %w", err)
	}

	return nil
}

// open opens the backend's send half.
func (p *Producer) open(ctx context.Context) error {
	s, err := p.backend.OpenSender(ctx)
	if err != nil {
		return fmt.Errorf("opening sender for broker %q: %w", p.broker, err)
	}

	sends, cancelSends := context.WithCancel(context.Background())

	p.mu.Lock()
	p.sender, p.sends, p.cancelSends = s, sends, cancelSends
	p.mu.Unlock()

	return nil
}

// close closes the backend's send half, if it's open, and returns once it has closed or been given up on, as
// [Producer.startClosing] says.
func (p *Producer) close(ctx context.Context) error {
	return <-p.startClosing(ctx)
}

// startClosing starts closing the backend's send half, if it's open, and returns the channel the result arrives on.
// Sends fail with [ErrNotStarted] from when it returns; the rest goes on in the background, as [Producer.finish] says.
func (p *Producer) startClosing(ctx context.Context) <-chan error {
	p.mu.Lock()
	s, cancelSends := p.sender, p.cancelSends
	p.sender, p.sends, p.cancelSends = nil, nil, nil
	p.mu.Unlock()

	closed := make(chan error, 1)

	if s == nil {
		closed <- nil

		return closed
	}

	go p.finish(ctx, s, cancelSends, closed)

	return closed
}

// finish waits for the sends in flight until [stopReserve] before ctx's deadline, or halfway to it when less than twice
// that is left, as a [Worker] stopping first can leave, then cancels their contexts through cancelSends, gives them
// half the reserve to return, closes s, the send half, on [closeContext]'s context and sends how that went on closed.
// Every step ends short of ctx because fx skips the stop hooks still to run once it has ended. Without a deadline, the
// sends are cancelled when ctx ends.
func (p *Producer) finish(ctx context.Context, s SendCloser, cancelSends context.CancelFunc, closed chan<- error) {
	defer cancelSends()

	done := make(chan struct{})

	go func() {
		p.inflight.Wait()
		close(done)
	}()

	var reserve time.Duration

	if deadline, ok := ctx.Deadline(); ok {
		reserve = min(stopReserve, time.Until(deadline)/2)
	}

	if !waitUntilBefore(ctx, reserve, done) {
		cancelSends()
		waitUntilBefore(ctx, reserve/2, done)
	}

	closeCtx, cancel := closeContext(ctx)
	defer cancel()

	err := s.Close(closeCtx)
	if err != nil {
		err = fmt.Errorf("closing sender for broker %q: %w", p.broker, err)
	}

	closed <- err
}

// closeTimeout bounds closing a backend's half. A broker that answers does so within milliseconds, and one that hasn't
// by then is down, so waiting longer would only take the time from the app's later stop steps.
const closeTimeout = 5 * time.Second

// closeContext returns the context a stop given ctx closes a backend's half on: closeTimeout long, or shorter so it ends
// stopReserve before ctx's deadline, or halfway to it when less than twice that is left, and the later stop steps still
// run. When ctx has no deadline, it's closeTimeout long whether or not ctx has ended.
func closeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()

	if !ok {
		return context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	}

	left := time.Until(deadline)

	return context.WithTimeout(ctx, min(closeTimeout, left-min(stopReserve, left/2)))
}

// waitUntilBefore waits for done until d before ctx's deadline, or until ctx ends, reporting whether done came first.
func waitUntilBefore(ctx context.Context, d time.Duration, done <-chan struct{}) bool {
	ctx, cancel := endingBefore(ctx, d)
	defer cancel()

	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// endingBefore returns a copy of ctx that ends d before ctx's deadline, or with ctx when it has none.
func endingBefore(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()

	if !ok {
		return context.WithCancel(ctx)
	}

	return context.WithDeadline(ctx, deadline.Add(-d))
}
