package queue

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.uber.org/fx"
)

// BackendGroup is the fx group tag backends are registered in. ProvideBackend registers into it, under the name
// Config.Mode selects a backend by.
const BackendGroup = `group:"queue:backend"`

// builtBackend names a ProvideBackend constructor's result inside the private module that pairs it with its name,
// and selectedBackend names the backend Config.Mode selects, which the Producer and the Worker take.
const (
	builtBackend    = `name:"queue:backend::built"`
	selectedBackend = `name:"queue:backend::selected"`
)

// backendKind is the kind Config.Mode chooses among, in its errors.
const backendKind = "backend"

// localMode is the name ProvideLocal registers the local backend under.
const localMode = "local"

// Backend carries queue messages to and from a broker. Its two halves open separately: the send half when the
// Producer starts, and a receiving half per queue with a handler only when the Worker's runner starts, so a command
// that only sends never receives. Building a Backend opens nothing: clients are built and connections dialled when
// a half opens, so a backend the mode doesn't select costs nothing.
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

	// Close releases what OpenSender acquired. It must return when ctx ends, which is before the app's stop does, so
	// the stop hooks after it still run; it may finish in the background.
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

// registration is a member of BackendGroup: a backend with the name it was registered under.
type registration struct {
	name    string
	backend Backend
}

// registrationParams is the input of the adapter ProvideBackend registers to pair a built backend with its name.
type registrationParams struct {
	fx.In

	Backend Backend `name:"queue:backend::built"`
}

// backendsParams is the input of the mode resolution and the selection Module runs.
type backendsParams struct {
	fx.In

	Config   Config
	Backends []registration `group:"queue:backend"`
}

// ProvideBackend registers the backend constructor builds from the graph under name, for Config.Mode to select.
// constructor can take any parameters fx can supply, and returns any type that implements Backend, optionally
// followed by an error. Every registered backend is built when queue is, so a constructor only keeps its inputs;
// opening a half does the work. anns are applied to constructor after ProvideBackend's own fx.As and result tag,
// for its inputs and hooks: fx.ParamTags to take a tagged dependency, fx.From, fx.OnStart, fx.OnStop. One that repeats
// what ProvideBackend sets, by converting or tagging the result, fails startup with fx's error. An invalid name
// fails startup with ErrInvalidName, and a name registered twice with ErrDuplicateBackend.
func ProvideBackend(name string, constructor any, anns ...fx.Annotation) fx.Option {
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	return wiring.Module(
		fx.Provide(fx.Private, fx.Annotate(
			constructor,
			append([]fx.Annotation{fx.As(new(Backend)), fx.ResultTags(builtBackend)}, anns...)...,
		)),
		fx.Provide(fx.Annotate(func(p registrationParams) registration {
			return registration{name: name, backend: p.Backend}
		}, fx.ResultTags(BackendGroup))),
	)
}

// ProvideLocal registers [Local] as the local backend, for an app that runs its queues in memory, within the process.
// No backend is registered unless the app lists one.
func ProvideLocal() fx.Option {
	return ProvideBackend(localMode, func() Backend { return &Local{} })
}

// resolveMode returns p.Config with its Mode resolved among the registered backends: the one it names, or the only
// one when it's unset. It fails with ErrDuplicateBackend for the first name, in sorted order, registered twice, and
// with ErrNothingDeclared, ErrChoiceRequired or ErrUndeclared, naming the registered names, when the mode selects no
// single backend.
func resolveMode(p backendsParams) (Config, error) {
	names := make([]string, 0, len(p.Backends))

	for _, r := range p.Backends {
		names = append(names, r.name)
	}

	slices.Sort(names)

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return Config{}, fmt.Errorf("%w: %q", ErrDuplicateBackend, names[i])
		}
	}

	mode, err := wiring.Choose(backendKind, "mode", p.Config.Mode, names)
	if err != nil {
		return Config{}, err
	}

	cfg := p.Config
	cfg.Mode = mode

	return cfg, nil
}

// selectBackend returns the backend registered under p.Config.Mode, which resolveMode has resolved to a registered
// name.
func selectBackend(p backendsParams) Backend {
	i := slices.IndexFunc(p.Backends, func(r registration) bool { return r.name == p.Config.Mode })

	return p.Backends[i].backend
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
