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

// HandlerGroup is the fx group tag handlers are registered in. ProvideHandler registers into it.
const HandlerGroup = `group:"queue:handler"`

// builtHandler names a ProvideHandler constructor's result inside the private module that pairs it with its queue,
// and registeredHandler is the group of queue names ProvideHandler registers, which Module checks for duplicates
// without building any handler.
const (
	builtHandler      = `name:"queue:handler::built"`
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
	timeout time.Duration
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

// registeredParams is the input of the duplicate check Module runs.
type registeredParams struct {
	fx.In

	Queues []handlerQueue `group:"queue:handler::registered"`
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

// WithTimeout sets how long the handler's attempts run before their context is cancelled, unless the operator sets
// the queue's handler_timeout. It wins over the global handler_timeout. Zero or less leaves it unset.
func WithTimeout(d time.Duration) HandlerOption {
	return func(h *Handler) {
		h.timeout = max(d, 0)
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

// ProvideHandler registers the handler constructor builds from the graph on the queue name, as NewHandler describes.
// constructor can take any parameters fx can supply, and returns a func(context.Context, T) error, optionally
// followed by an error; it's built only when the Worker is, so a command that only sends never builds it. An invalid
// name fails startup with ErrInvalidQueue, and a second handler on one queue with ErrDuplicateHandler.
func ProvideHandler[T any](name string, constructor any, opts ...HandlerOption) fx.Option {
	if err := checkQueue(name); err != nil {
		return fx.Error(fmt.Errorf("registering handler: %w", err))
	}

	return fx.Module(
		"queue",
		fx.Provide(fx.Private, fx.Annotate(constructor, fx.ResultTags(builtHandler))),
		fx.Provide(fx.Annotate(func(p handlerParams[T]) Handler {
			return NewHandler(name, p.Handler, opts...)
		}, fx.ResultTags(HandlerGroup))),
		fx.Supply(fx.Annotate(handlerQueue(name), fx.ResultTags(registeredHandler))),
	)
}

// DeliveryFrom returns the delivery the attempt running under ctx is handling, and false outside a handler.
func DeliveryFrom(ctx context.Context) (DeliveryInfo, bool) {
	info, ok := ctx.Value(deliveryKey{}).(DeliveryInfo)

	return info, ok
}

// Retry returns an error a handler returns to have its message retried after exactly after, rather than the policy's
// backoff, such as an upstream's Retry-After. The retry counts toward max_attempts like any other.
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

// checkRegistered checks the queue names ProvideHandler registered for duplicates, without building any handler.
func checkRegistered(p registeredParams) error {
	names := make([]string, 0, len(p.Queues))

	for _, q := range p.Queues {
		names = append(names, string(q))
	}

	return checkHandlerQueues(names)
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

	if p.OnExhausted == onExhaustedDrop {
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
