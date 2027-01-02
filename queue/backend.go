package queue

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

// backendKind is the kind a broker's backend is chosen among, in errors.
const backendKind = "backend"

// backends registers the backends brokers are on, in the group group:"queue:backend::registered".
var backends = fxwiring.FactoriesOf[Backend](wiring, backendKind, ErrDuplicateBackend)

// Backend carries queue messages to and from one broker. Its two halves open separately: the send half when the
// broker's [Producer] starts, and a receiving half per queue with a handler only when its [Worker]'s runner starts, so
// a command that only sends never receives. Building a Backend opens nothing: clients are built and connections dialled
// when a half opens.
type Backend interface {
	// OpenSender opens the send half. An error fails startup.
	OpenSender(ctx context.Context) (SendCloser, error)

	// OpenReceiver opens receiving for the queue name, returning once it's ready to receive. It fails, wrapping
	// ErrPolicyUnsupported, when the broker can't carry out opts: hold a message for opts.HandlerTimeout, or reach
	// opts.MaxAttempts before it dead-letters natively; and wrapping ErrInvalidQueue for a name the broker can't take.
	// An error fails startup.
	OpenReceiver(ctx context.Context, name string, opts ReceiveOptions) (Receiver, error)
}

// ReceiveOptions is a queue's resolved policy, as far as a backend needs it to receive.
type ReceiveOptions struct {
	// HandlerTimeout is how long the worker holds a delivered message when its handler honours its timeout: the
	// queue's handler timeout plus SettleTimeout, for which the worker keeps renewing a winding-down attempt's lease.
	// Winding down and settling can add up to SettleTimeout more, so a backend sizing a broker-side timeout from it
	// adds its own margin, as amqpqueue's extra minute does. A broker that can't hold a message this long fails
	// OpenReceiver with ErrPolicyUnsupported.
	HandlerTimeout time.Duration

	// Concurrency is how many goroutines call Receive at once. A backend fetches no more messages ahead than this,
	// since a fetched message's lock runs while it waits.
	Concurrency int

	// MaxAttempts is how many attempts the worker gives a message before it dead-letters or drops it: the broker
	// must not dead-letter it natively first.
	MaxAttempts int
}

// Message is a queue message as it travels: a backend maps its fields onto its broker's own properties, or carries
// it in a frame through [Message.MarshalFrame] when the broker has none.
type Message struct {
	// ID identifies the message, the same on every attempt.
	ID string

	// ContentType is the media type Body was encoded as, parameters included.
	ContentType string

	// Metadata is context carried beside the body, such as the sender's trace context.
	Metadata map[string]string

	// Body is the encoded value.
	Body []byte
}

// SendCloser is a backend's open send half.
type SendCloser interface {
	// Send hands m to the broker for the queue name, returning once the broker has it. It fails, wrapping ErrNoRoute,
	// when the broker has no destination for the queue and the backend can tell. It must return when ctx ends:
	// stopping the Producer waits for sends in flight until shortly before its stop context ends, then cancels their
	// contexts and calls Close, which may then run beside a Send still returning.
	Send(ctx context.Context, name string, m Message) error

	// Close releases what [Backend.OpenSender] acquired. It must return when ctx ends, which is before the app's stop
	// does, so the stop hooks after it still run; it may finish in the background. An app closes its brokers' send halves
	// together.
	Close(ctx context.Context) error
}

// Receiver is a backend's open receiving half for one queue.
type Receiver interface {
	// Receive returns the queue's next delivery, waiting for one until ctx ends, when it returns ctx's error. The
	// worker calls it from ReceiveOptions.Concurrency goroutines at once.
	Receive(ctx context.Context) (Delivery, error)

	// Close releases what OpenReceiver acquired. The worker calls it once no Receive is running and, normally, every
	// delivery is settled; but a handler that ignores its context may still hold one when Stop gives up on it, and a
	// later settlement of that delivery must fail cleanly, not panic. The worker closes its queues' receivers together.
	// Close must return when ctx ends, as SendCloser's must.
	Close(ctx context.Context) error
}

// Delivery is one delivered attempt at a message. The worker settles each delivery exactly once, through Ack, Retry,
// Release or DeadLetter; each fails, wrapping ErrLeaseLost, when the delivery is no longer this consumer's. A delivery
// whose broker locks it for a while also implements Lease.
type Delivery interface {
	// Message returns the delivered message.
	Message() Message

	// Attempt returns the attempt this delivery is, 1 on the first.
	Attempt() int

	// Ack removes the message from the queue.
	Ack(ctx context.Context) error

	// Retry delivers the message again, not before after has passed, though later is allowed, as the next attempt.
	Retry(ctx context.Context, after time.Duration) error

	// Release hands the message back to the queue at once, without counting this attempt, so the next delivery
	// reports the same attempt number. The worker releases attempts it cut off itself while stopping.
	Release(ctx context.Context) error

	// DeadLetter moves the message to the queue's dead letters, giving reason.
	DeadLetter(ctx context.Context, reason string) error
}

// Lease is implemented by a Delivery whose broker locks the message for a while. The worker renews the lock while an
// attempt runs.
type Lease interface {
	// Expiry returns when the lock lapses.
	Expiry() time.Time

	// Renew extends the lock, returning when it now lapses. It fails, wrapping ErrLeaseLost, when the delivery is
	// no longer this consumer's.
	Renew(ctx context.Context) (time.Time, error)
}

// NamedBackend is a [Backend] and the name it's registered under, which a [Producer] and a [Worker] take.
type NamedBackend struct {
	// Name labels spans and metrics, as queue.<name>.
	Name string

	// Backend is the backend itself, built and not opened.
	Backend Backend
}

// ProvideBackend registers the backend name, which a broker's backend key may then choose. constructor can take anything
// fx can supply, and returns a factory, optionally followed by an error: a func taking a broker's name and the section
// its entry holds under name, of the backend's own section type, and returning the broker's backend, any type
// implementing [Backend], optionally followed by an error. The factory checks its section, and runs once for each broker
// in use that's on the backend, given a zero section when the app's [Config] names none for it; a broker is in use once
// something asks for its sender or its worker. A problem it returns fails startup under the section's key, so it returns
// configvalidator's errors as they are. It opens nothing, which the backend's halves do.
//
// constructor hooks what the backend's brokers share, such as a client, into the lifecycle, so that it stops after every
// broker's halves have closed. A hook the factory adds may run while they close.
//
// anns are applied to constructor after ProvideBackend's own, and are for its inputs: [fx.ParamTags] to take a tagged
// dependency, or [fx.From]; one that tags the result fails startup with fx's error. An invalid name fails startup with
// [ErrInvalidName], a name registered twice with [ErrDuplicateBackend], and a constructor of another shape with
// [ErrInvalidBuild].
func ProvideBackend(name string, constructor any, anns ...fx.Annotation) fx.Option {
	return backends.Provide(name, constructor, anns...)
}

// checkQueue returns [ErrInvalidQueue] for a queue name that is empty or holds anything but lowercase ASCII letters,
// digits, "-" and "_". configloader lowercases map keys and reads a dot as nesting, so a queue named otherwise could
// never be reached by its entry in [BrokerConfig.Queues].
func checkQueue(name string) error {
	if name == "" {
		return fmt.Errorf("%w: %q", ErrInvalidQueue, name)
	}

	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return fmt.Errorf("%w: %q", ErrInvalidQueue, name)
		}
	}

	return nil
}
