package queue

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/faults"
)

// HandlerGroup is the fx group tag of handlers provided directly, such as one [NewHandler] builds, annotated into it.
// Each counts as a queue the app handles, so the Producer sends to it and the operator may give it an entry under
// Config.Queues; reading their queues builds them, so they're built in every command that lists Module, not only with
// the Worker, and a malformed queue name among them fails building the app with ErrInvalidQueue. One that takes the
// Producer or Sender builds that in every command too, which opens the backend's send half. ProvideHandler's handlers
// aren't in it, and are built only with the Worker.
const HandlerGroup = `group:"queue:handler"`

// builtHandler names a ProvideHandler constructor's result inside the private module that pairs it with its queue;
// providedHandler is the group of handlers ProvideHandler builds, which only the Worker reads; and registeredHandler
// is the group of queue names ProvideHandler registers, which Module checks without building any handler.
const (
	builtHandler      = `name:"queue:handler::built"`
	providedHandler   = `group:"queue:handler::provided"`
	registeredHandler = `group:"queue:handler::registered"`
)

// Reasons a message is dead-lettered or dropped, as queue.reason on queue.dead_lettered.messages and
// queue.dropped.messages.
const (
	reasonRequested   = "requested"
	reasonUndecodable = "undecodable"
	reasonPermanent   = "permanent"
	reasonExhausted   = "exhausted"
)

// Handler handles one queue's messages, decoding each into its own type. NewHandler builds one, and ProvideHandler
// registers one from the graph. A queue has at most one handler in a process.
type Handler struct {
	queue   string
	policy  Policy
	prepare func() (target any, call func(ctx context.Context) error)
}

// HandlerOption sets an optional behaviour of a handler.
type HandlerOption func(*Handler)

// DeliveryInfo describes the delivery an attempt is handling.
type DeliveryInfo struct {
	// ID identifies the message, the same on every attempt: a key for making the handler idempotent.
	ID string

	// Queue is the queue the message was received from.
	Queue string

	// Attempt is the attempt this is, 1 on the first.
	Attempt int

	// Metadata is the context carried beside the message's body.
	Metadata map[string]string
}

// deliveryKey is the context key DeliveryFrom reads.
type deliveryKey struct{}

// handlerParams is the input of the adapter ProvideHandler registers to pair a built handler with its queue.
type handlerParams[T any] struct {
	fx.In

	Handler func(ctx context.Context, msg T) error `name:"queue:handler::built"`
}

// handledParams is the input of the checks Module runs on the queues the app handles: those ProvideHandler registers,
// by name, and those of the handlers in HandlerGroup.
type handledParams struct {
	fx.In

	Config     Config
	Registered []handlerQueue `group:"queue:handler::registered"`
	Direct     []Handler      `group:"queue:handler"`

	DirectQueues *directQueues
}

// directQueues carries the queues of the handlers in HandlerGroup from checkHandled to the Producer, whichever comes
// first. It depends on nothing, so a handler in the group can take the Producer: a Producer that took the group itself
// would depend on the handler in turn.
type directQueues struct {
	names    []string
	producer *Producer
}

// handlerQueue is a queue name ProvideHandler registered a handler on.
type handlerQueue string

// retryError is the failure Retry returns.
type retryError struct {
	after time.Duration
}

// settlement is how an attempt ends.
type settlement int

const (
	// settleNone settles nothing: the lease was lost, so the broker has the message back.
	settleNone settlement = iota
	settleAck
	settleRetry
	settleRelease
	settleDeadLetter
)

// result is what an attempt came to, before it's settled.
type result struct {
	// err is the handler's error, or decoding's.
	err error

	// leaseLost is set when the attempt was cancelled because its lease was lost.
	leaseLost bool

	// stopped is set when Worker.Stop cut the attempt off.
	stopped bool

	// undecodable is set when the body couldn't be decoded, so the handler never ran.
	undecodable bool
}

// outcome is the settlement an attempt's result decides.
type outcome struct {
	settlement settlement

	// after is a retry's delay.
	after time.Duration

	// dropped is set, to its reason, for an acknowledgement that discards a failed message, and deadLetter to its
	// reason for a dead letter.
	dropped    string
	deadLetter string
}

// WithPolicy sets the handler's own policy, which wins over the global one in [Settings] field by field: a field p
// leaves zero falls back to the global field, then to its default. The Worker checks p when it's built, failing for a
// negative field or an unknown OnExhausted.
func WithPolicy(p Policy) HandlerOption {
	return func(h *Handler) {
		h.policy = p
	}
}

// NewHandler returns a Handler for the queue name that decodes each message into a new T through the queue codec
// chain and calls handle with it. When T is a pointer type, such as a generated proto message, it decodes into a new
// value of the type it points to. What handle returns decides how the message is settled: nil acknowledges it, an
// error wrapping ErrDrop discards it, one wrapping ErrDeadLetter or classified by faults as permanent dead-letters
// it, Retry asks for a retry after a set delay, and any other error, a panic or the timeout retries it after the
// backoff. The name is checked when the Worker is built. A nil option is skipped.
func NewHandler[T any](name string, handle func(ctx context.Context, msg T) error, opts ...HandlerOption) Handler {
	h := Handler{
		queue: name,
		prepare: func() (any, func(context.Context) error) {
			var v T

			target := any(&v)

			if rt := reflect.TypeFor[T](); rt.Kind() == reflect.Pointer {
				v, _ = reflect.TypeAssert[T](reflect.New(rt.Elem()))
				target = v
			}

			return target, func(ctx context.Context) error { return handle(ctx, v) }
		},
	}

	for _, opt := range opts {
		if opt != nil {
			opt(&h)
		}
	}

	return h
}

// ProvideHandler registers the handler constructor builds from the graph on the queue name, as NewHandler describes,
// and declares the queue, so the Producer sends to it and the operator may give it an entry under Config.Queues.
// constructor can take any parameters fx can supply, and returns a func(context.Context, T) error, optionally
// followed by an error; it's built only when the Worker is, so a command that only sends never builds it. An invalid
// name fails startup with ErrInvalidQueue, and a second handler on one queue with ErrDuplicateHandler.
func ProvideHandler[T any](name string, constructor any, opts ...HandlerOption) fx.Option {
	if err := checkQueue(name); err != nil {
		return fx.Error(fmt.Errorf("registering handler: %w", err))
	}

	return wiring.Module(
		fx.Provide(fx.Private, fx.Annotate(constructor, fx.ResultTags(builtHandler))),
		fx.Provide(fx.Annotate(func(p handlerParams[T]) Handler {
			return NewHandler(name, p.Handler, opts...)
		}, fx.ResultTags(providedHandler))),
		fx.Supply(fx.Annotate(handlerQueue(name), fx.ResultTags(registeredHandler))),
		declareQueue(name),
	)
}

// DeliveryFrom returns the delivery the attempt running under ctx is handling, and false outside a handler.
func DeliveryFrom(ctx context.Context) (DeliveryInfo, bool) {
	info, ok := ctx.Value(deliveryKey{}).(DeliveryInfo)

	return info, ok
}

// Retry returns an error a handler returns to have its message retried after exactly after, rather than the policy's
// backoff, such as an upstream's Retry-After. The retry counts toward the policy's MaxAttempts like any other.
func Retry(after time.Duration) error {
	return &retryError{after: max(after, 0)}
}

// Error names the retry and its delay.
func (e *retryError) Error() string {
	return "retry requested after " + e.after.String()
}

// checkHandlerQueues returns ErrDuplicateHandler for the first queue, in sorted order, registered twice.
func checkHandlerQueues(names []string) error {
	names = slices.Sorted(slices.Values(names))

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return fmt.Errorf("%w: queue %q", ErrDuplicateHandler, names[i])
		}
	}

	return nil
}

// checkHandled checks the queues the app handles, ProvideHandler's by name without building their handlers and
// HandlerGroup's: ErrInvalidQueue for a HandlerGroup handler's malformed queue name, which ProvideHandler checks
// itself, ErrDuplicateHandler for a queue handled twice, then ErrUndeclared for each key under Config.Queues naming
// none of them. It then declares HandlerGroup's queues to the Producer, without building one.
func checkHandled(p handledParams) error {
	direct := make([]string, 0, len(p.Direct))

	for _, h := range p.Direct {
		if err := checkQueue(h.queue); err != nil {
			return fmt.Errorf("registering handler: %w", err)
		}

		direct = append(direct, h.queue)
	}

	names := slices.Clone(direct)

	for _, q := range p.Registered {
		names = append(names, string(q))
	}

	if err := checkHandlerQueues(names); err != nil {
		return err
	}

	if err := checkEntries(p.Config, names); err != nil {
		return err
	}

	p.DirectQueues.declare(direct)

	return nil
}

// declare declares names to the Producer, once there is one.
func (d *directQueues) declare(names []string) {
	d.names = names

	if d.producer != nil {
		d.producer.declare(names)
	}
}

// attach declares the names already here to p, and has later ones declared to it.
func (d *directQueues) attach(p *Producer) {
	d.producer = p

	p.declare(d.names)
}

// decide returns how an attempt with result r at attempt number attempt of a queue with policy p is settled, taking
// the first rule that applies: a lost lease settles nothing; success acknowledges; ErrDrop acknowledges and counts a
// drop; ErrDeadLetter dead-letters; Retry retries after its delay; an undecodable body, or a failure faults classifies
// as permanent, dead-letters; any other failure, a panic or a timeout of an attempt Stop cut off is released, without
// counting it, whatever form the handler's client reports the cancellation in; and of any other attempt retries after
// the backoff. A retry on the last attempt dead-letters, or drops when the policy says so.
func decide(p Policy, attempt int, r result) outcome {
	switch {
	case r.leaseLost:
		return outcome{settlement: settleNone}
	case r.err == nil:
		return outcome{settlement: settleAck}
	case errors.Is(r.err, ErrDrop):
		return outcome{settlement: settleAck, dropped: reasonRequested}
	case errors.Is(r.err, ErrDeadLetter):
		return outcome{settlement: settleDeadLetter, deadLetter: reasonRequested}
	}

	if re, ok := errors.AsType[*retryError](r.err); ok {
		return retry(p, attempt, re.after)
	}

	if r.undecodable || errors.Is(r.err, ErrNoDecoder) || errors.Is(r.err, ErrInvalidJSON) {
		return outcome{settlement: settleDeadLetter, deadLetter: reasonUndecodable}
	}

	if c, ok := faults.CategoryOf(r.err); ok && c != faults.Unknown && !c.Transient() {
		return outcome{settlement: settleDeadLetter, deadLetter: reasonPermanent}
	}

	if r.stopped {
		return outcome{settlement: settleRelease}
	}

	return retry(p, attempt, backoff(p, attempt))
}

// retry returns a retry after the delay, or, on the policy's last attempt, a dead letter or a drop.
func retry(p Policy, attempt int, after time.Duration) outcome {
	if attempt < p.MaxAttempts {
		return outcome{settlement: settleRetry, after: after}
	}

	if p.OnExhausted == OnExhaustedDrop {
		return outcome{settlement: settleAck, dropped: reasonExhausted}
	}

	return outcome{settlement: settleDeadLetter, deadLetter: reasonExhausted}
}

// backoff returns the delay before the attempt after attempt: the policy's retry delay doubled for each attempt
// before it, capped at its max delay.
func backoff(p Policy, attempt int) time.Duration {
	d := p.RetryDelay

	for range attempt - 1 {
		if d >= p.RetryMaxDelay {
			break
		}

		d *= 2
	}

	return min(d, p.RetryMaxDelay)
}

// String returns the settlement's name, as queue.settlement on the attempt's span.
func (s settlement) String() string {
	switch s {
	case settleAck:
		return "ack"
	case settleRetry:
		return "retry"
	case settleRelease:
		return "release"
	case settleDeadLetter:
		return "dead_letter"
	case settleNone:
		return "none"
	default:
		return "none"
	}
}
