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

// HandlerGroup is the fx group tag of handlers provided directly, such as one [NewHandler] builds, annotated into it,
// whichever broker each is on. Each counts as a queue the app handles on its broker, so the broker's sender sends to it
// and the operator may give it an entry under [BrokerConfig.Queues]; reading what they name builds them, so they're built
// in every command that lists [Module], not only with a [Worker], and one that names a malformed queue fails building the
// app with [ErrInvalidQueue], and a broker nobody declares with [ErrUndeclared]. One that takes
// [*Brokers] has the codecs and telemetry built in every command too, and one that asks it for a sender as it's built has
// that broker opened for sending. [ProvideHandler]'s handlers aren't in it, and are built only with their broker's Worker.
const HandlerGroup = `group:"queue:handler"`

// builtHandler names a [ProvideHandler] constructor's result inside the private module that pairs it with its queue,
// and registeredHandler is the group of the queues ProvideHandler registers handlers on, which [Module] checks without
// building any handler.
const (
	builtHandler      = `name:"queue:handler::built"`
	registeredHandler = `group:"queue:handler::registered"`
)

// providedHandlers returns the group tag of the handlers [ProvideHandler] builds on the broker, which only the broker's
// [Worker] reads.
func providedHandlers(broker string) string {
	return fmt.Sprintf(`group:"queue:handler::provided:%s"`, broker)
}

// Reasons a message is dead-lettered or dropped, as queue.reason on queue.dead_lettered.messages and
// queue.dropped.messages.
const (
	reasonRequested   = "requested"
	reasonUndecodable = "undecodable"
	reasonPermanent   = "permanent"
	reasonExhausted   = "exhausted"
)

// Handler handles the messages of one queue on one broker, decoding each into its own type. [NewHandler] builds one,
// and [ProvideHandler] registers one from the graph. A queue on a broker has at most one handler in a process.
type Handler struct {
	broker  string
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

	// Broker is the broker the message was received from, which tells apart the queues of a handler function that serves
	// one name on several.
	Broker string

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

// NewHandler returns a [Handler] for the queue name on broker that decodes each message into a new T through the queue
// codec chain and calls handle with it. When T is a pointer type, such as a generated proto message, it decodes into a
// new value of the type it points to. What handle returns decides how the message is settled: nil acknowledges it, an
// error wrapping [ErrDrop] discards it, one wrapping [ErrDeadLetter] or classified by faults as permanent dead-letters
// it, [Retry] asks for a retry after a set delay, and any other error, a panic or the timeout retries it after the
// backoff. The names are checked when the [Worker] is built, which takes its own broker's handlers alone. A nil option
// is skipped.
func NewHandler[T any](
	broker, name string,
	handle func(ctx context.Context, msg T) error,
	opts ...HandlerOption,
) Handler {
	h := Handler{
		broker: broker,
		queue:  name,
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

// ProvideHandler registers the handler constructor builds from the graph on the queue name on broker, as [NewHandler]
// describes, and declares the queue, so the broker's sender sends to it and the operator may give it an entry under
// [BrokerConfig.Queues]. constructor can take any parameters fx can supply, [*Brokers] among them, and returns a
// func(context.Context, T) error, optionally followed by an error; it's built only when the broker's [Worker] is, so a
// command that only sends never builds it. An invalid queue name fails startup with [ErrInvalidQueue], an invalid broker
// name with [ErrInvalidName], a broker no [ProvideBroker] declares with [ErrUndeclared], and a second handler on one queue
// of one broker with [ErrDuplicateHandler].
func ProvideHandler[T any](broker, name string, constructor any, opts ...HandlerOption) fx.Option {
	if err := errors.Join(wiring.CheckName(broker), checkQueue(name)); err != nil {
		return fx.Error(fmt.Errorf("registering handler: %w", err))
	}

	return wiring.Module(
		fx.Provide(fx.Private, fx.Annotate(constructor, fx.ResultTags(builtHandler))),
		fx.Provide(fx.Annotate(func(p handlerParams[T]) Handler {
			return NewHandler(broker, name, p.Handler, opts...)
		}, fx.ResultTags(providedHandlers(broker)))),
		fx.Supply(fx.Annotate(brokerQueue{broker: broker, queue: name}, fx.ResultTags(registeredHandler))),
		declareQueue(broker, name),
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

// handlersOn returns those of handlers on the broker name.
func handlersOn(name string, handlers []Handler) []Handler {
	return slices.DeleteFunc(slices.Clone(handlers), func(h Handler) bool { return h.broker != name })
}

// checkHandlerQueues returns [ErrDuplicateHandler] for the first of the queues on broker, in sorted order, registered
// twice.
func checkHandlerQueues(broker string, names []string) error {
	names = slices.Sorted(slices.Values(names))

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return fmt.Errorf("%w: queue %q on broker %q", ErrDuplicateHandler, names[i], broker)
		}
	}

	return nil
}

// decide returns how an attempt with result r at attempt number attempt of a queue with policy p is settled, taking
// the first rule that applies: a lost lease settles nothing; success acknowledges; ErrDrop acknowledges and counts a
// drop; ErrDeadLetter dead-letters; Retry retries after its delay; an undecodable body, or a failure faults classifies
// as permanent, dead-letters; any other failure, a panic or a timeout of an attempt Stop cut off is released, without
// counting it, whatever form the handler's client reports the cancellation in; and of any other attempt retries after
// the backoff. A retry on the last attempt dead-letters, or drops when the policy says so.
func (p Policy) decide(attempt int, r result) outcome {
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
		return p.retry(attempt, re.after)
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

	return p.retry(attempt, p.backoff(attempt))
}

// retry returns a retry after the delay, or, on the policy's last attempt, a dead letter or a drop.
func (p Policy) retry(attempt int, after time.Duration) outcome {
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
func (p Policy) backoff(attempt int) time.Duration {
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
