package queue

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.uber.org/fx"
)

// ConnectorGroup is the fx group tag connectors are registered in. ProvideConnector registers into it, under the name
// Config.Mode selects a connector by.
const ConnectorGroup = `group:"queue:connector"`

// builtConnector names a ProvideConnector constructor's result inside the private module that pairs it with its name,
// and selectedConnector names the connector Config.Mode selects, which the Producer and the Worker take.
const (
	builtConnector    = `name:"queue:connector::built"`
	selectedConnector = `name:"queue:connector::selected"`
)

// localMode is the name the local connector is registered under.
const localMode = "local"

// Connector carries queue messages to and from a broker. Its two halves open separately: the send half when the
// Producer starts, and a receiving half per queue with a handler only when the Worker's runner starts, so a command
// that only sends never receives. Building a Connector opens nothing: clients are built and connections dialled when
// a half opens, so a connector the mode doesn't select costs nothing.
type Connector interface {
	// OpenSender opens the send half. An error fails startup.
	OpenSender(ctx context.Context) (SendCloser, error)

	// OpenReceiver opens receiving for the queue name, returning once it's ready to receive. It fails, wrapping
	// ErrPolicyUnsupported, when the broker can't carry out opts: hold a message for opts.HandlerTimeout, or reach
	// opts.MaxAttempts before it dead-letters natively; and wrapping ErrInvalidQueue for a name the broker can't take.
	// An error fails startup.
	OpenReceiver(ctx context.Context, name string, opts ReceiveOptions) (Receiver, error)
}

// ReceiveOptions is a queue's resolved policy, as far as a connector needs it to receive.
type ReceiveOptions struct {
	// HandlerTimeout is how long the worker holds a delivered message when its handler honours its timeout: the
	// queue's handler timeout plus SettleTimeout, for which the worker keeps renewing a winding-down attempt's lease.
	// Winding down and settling can add up to SettleTimeout more, so a connector sizing a broker-side timeout from it
	// adds its own margin, as amqpqueue's extra minute does. A broker that can't hold a message this long fails
	// OpenReceiver with ErrPolicyUnsupported.
	HandlerTimeout time.Duration

	// Concurrency is how many goroutines call Receive at once. A connector fetches no more messages ahead than this,
	// since a fetched message's lock runs while it waits.
	Concurrency int

	// MaxAttempts is how many attempts the worker gives a message before it dead-letters or drops it: the broker
	// must not dead-letter it natively first.
	MaxAttempts int
}

// Message is a queue message as it travels: a connector maps its fields onto its broker's own properties, or carries
// it in a frame through MarshalFrame when the broker has none.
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

// SendCloser is a connector's open send half.
type SendCloser interface {
	// Send hands m to the broker for the queue name, returning once the broker has it. It fails, wrapping ErrNoRoute,
	// when the broker has no destination for the queue and the connector can tell. It must return when ctx ends:
	// stopping the Producer waits for sends in flight until its stop context ends, then cancels their contexts and
	// calls Close, which may then run beside a Send still returning.
	Send(ctx context.Context, name string, m Message) error

	// Close releases what OpenSender acquired.
	Close(ctx context.Context) error
}

// Receiver is a connector's open receiving half for one queue.
type Receiver interface {
	// Receive returns the queue's next delivery, waiting for one until ctx ends, when it returns ctx's error. The
	// worker calls it from ReceiveOptions.Concurrency goroutines at once.
	Receive(ctx context.Context) (Delivery, error)

	// Close releases what OpenReceiver acquired. The worker calls it once no Receive is running and, normally, every
	// delivery is settled; but a handler that ignores its context may still hold one when Stop gives up on it, and a
	// later settlement of that delivery must fail cleanly, not panic.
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

// registration is a member of ConnectorGroup: a connector with the name it was registered under.
type registration struct {
	name      string
	connector Connector
}

// registrationParams is the input of the adapter ProvideConnector registers to pair a built connector with its name.
type registrationParams struct {
	fx.In

	Connector Connector `name:"queue:connector::built"`
}

// selectParams is the input of the selection Module runs.
type selectParams struct {
	fx.In

	Config     Config
	Connectors []registration `group:"queue:connector"`
}

// ProvideConnector registers the connector constructor builds from the graph under name, for Config.Mode to select.
// constructor can take any parameters fx can supply, and returns any type that implements Connector, optionally
// followed by an error. Every registered connector is built when queue is, so a constructor only keeps its inputs;
// opening a half does the work. anns are applied to constructor after ProvideConnector's own fx.As and result tag,
// for its inputs and hooks: fx.ParamTags to take a tagged dependency, fx.From, fx.OnStart, fx.OnStop. One that repeats
// what ProvideConnector sets, by converting or tagging the result, fails startup with fx's error. An invalid name
// fails startup with ErrInvalidName, and a name registered twice with ErrDuplicateConnector.
func ProvideConnector(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if !plain(name) {
		return fx.Error(fmt.Errorf("%w: %q", ErrInvalidName, name))
	}

	return fx.Module(
		"queue",
		fx.Provide(fx.Private, fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(Connector)), fx.ResultTags(builtConnector)}, anns...)...,
		)),
		fx.Provide(fx.Annotate(func(p registrationParams) registration {
			return registration{name: name, connector: p.Connector}
		}, fx.ResultTags(ConnectorGroup))),
	)
}

// selectConnector returns the connector registered under p.Config.Mode. It fails with ErrDuplicateConnector for the
// first name, in sorted order, registered twice, and with ErrUnknownMode when no connector has the mode's name.
func selectConnector(p selectParams) (Connector, error) {
	names := make([]string, 0, len(p.Connectors))

	for _, r := range p.Connectors {
		names = append(names, r.name)
	}

	slices.Sort(names)

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateConnector, names[i])
		}
	}

	for _, r := range p.Connectors {
		if r.name == p.Config.Mode {
			return r.connector, nil
		}
	}

	return nil, fmt.Errorf("%w: %q, registered: %s", ErrUnknownMode, p.Config.Mode, strings.Join(names, ", "))
}

// checkQueue returns ErrInvalidQueue for a queue name that is empty or holds anything but lowercase ASCII letters,
// digits, "-" and "_". configloader lowercases map keys and reads a dot as nesting, so a queue named otherwise could
// never be reached by its entry in Config.Queues.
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

// plain reports whether s is non-empty and holds only ASCII letters, digits, "-", "_" and ".".
func plain(s string) bool {
	if s == "" {
		return false
	}

	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}

	return true
}
