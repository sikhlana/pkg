package queue

import (
	"errors"
	"fmt"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrInvalidName fails startup for a broker's or a backend's name that's empty or holds a character other than a
	// lowercase letter, a digit, "-" or "_", and is what [Brokers.Sender] returns for one. The error carries the name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrUndeclared fails startup for a name nothing declares: a broker no [ProvideBroker] does, named by a key under the
	// queue section, a handler, a [DeclareQueue] or a [ProvideRunner]; a backend the app doesn't list, named by a broker's
	// backend key or by a field of the app's backend sections; or a queue with no handler on the broker, named by a key
	// under [BrokerConfig.Queues]. [NewWorker] returns it for a handler on another broker, [Brokers.Sender] for a broker
	// nothing declares, and [Producer.Send] for a queue the app declares on the broker neither by a handler nor by
	// DeclareQueue. The error names the name and the declared ones.
	ErrUndeclared = fxwiring.ErrUndeclared

	// ErrChoiceRequired fails startup when a broker's backend key is unset and several backends are registered. The error
	// names the key, such as queue.main.backend, and the backends.
	ErrChoiceRequired = fxwiring.ErrChoiceRequired

	// ErrNothingDeclared fails startup when a broker is declared and no backend is registered: the app lists
	// [ProvideMemory] or a backend module. The error names the broker's backend key.
	ErrNothingDeclared = fxwiring.ErrNothingDeclared

	// ErrInvalidBuild fails startup for a [ProvideBackend] constructor that doesn't return a factory of a broker's
	// [Backend], a [ProvideConfig] constructor that doesn't return a [Config], and a field of the app's backend sections of
	// another type than its backend's section. The error names the types.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild

	// ErrStarted is what [Brokers.Sender] returns while the app runs for a broker that isn't open for sending, which would
	// never open. The error carries the broker.
	ErrStarted = errors.New("broker asked for after start")

	// ErrDuplicateBackend fails startup when two backends are registered under one name. The error carries the
	// name.
	ErrDuplicateBackend = errors.New("duplicate backend name")

	// ErrInvalidQueue is returned by [Producer.Send], and fails startup for a handler or a [DeclareQueue], for a queue
	// name that is empty or holds a character other than a lowercase letter, a digit, "-" or "_", the names an entry in
	// [BrokerConfig.Queues] can reach. A backend returns it from [Backend.OpenReceiver] for a name its broker can't take.
	// The error carries the name.
	ErrInvalidQueue = errors.New("invalid queue name")

	// ErrDuplicateHandler fails startup when two handlers are registered on one queue of one broker, since they would
	// compete for its messages rather than each getting every one. The error carries the broker and the queue.
	ErrDuplicateHandler = errors.New("duplicate handler")

	// ErrNoRoute is what a backend's send fails with, wrapped, when its broker has no destination for the queue, so
	// the message would be discarded, and the backend can tell; one that can't says so. The memory backend returns
	// it for a queue no receiver has open.
	ErrNoRoute = errors.New("no route to queue")

	// ErrPolicyUnsupported is what a backend's OpenReceiver fails with, wrapped, when its broker can't carry out the
	// queue's policy: hold a message for its handler timeout, or reach its max attempts before the broker dead-letters
	// it natively. Starting the runner then fails, naming the queue.
	ErrPolicyUnsupported = errors.New("queue policy unsupported by the broker")

	// ErrLeaseLost is what a backend's settlement or renewal fails with, wrapped, when the delivery is no longer
	// this consumer's, so the broker has handed it back or to another. The worker cancels the attempt with it as the
	// context's cause and settles nothing.
	ErrLeaseLost = errors.New("delivery lease lost")

	// ErrHandlerTimeout is an attempt's context's cause when it outlasts its handler timeout. The message is retried.
	ErrHandlerTimeout = errors.New("handler timed out")

	// ErrHandlerPanic is an attempt's failure when decoding the message or its handler panicked. The panic is
	// recovered, logged with its stack, and the message retried. The error carries the panic value.
	ErrHandlerPanic = errors.New("handler panicked")

	// ErrDrop is what a handler returns, wrapped or not, to discard a message: it's acknowledged, logged and counted
	// as dropped.
	ErrDrop = errors.New("message dropped")

	// ErrDeadLetter is what a handler returns, wrapped or not, to dead-letter a message on this attempt.
	ErrDeadLetter = errors.New("message dead-lettered")

	// ErrNoDecoder is an attempt's failure when no codec in the queue codec chain decodes the message's media type
	// into the handler's type. The handler isn't called and the message is dead-lettered. The error carries the media
	// type and the type.
	ErrNoDecoder = errors.New("no codec decodes the message")

	// ErrInvalidJSON is an attempt's failure when a message whose media type is application/json, or ends in +json,
	// fails to decode: broken JSON; through the standard JSON or protojson codec, a value followed by anything but
	// whitespace (codec.ErrTrailingData); or valid JSON the target can't take, such as the wrong shape or an error from
	// the type's own UnmarshalJSON. A +json codec decides its own strictness about what follows the value. The handler
	// isn't called and the message is dead-lettered. The error carries the codec's error.
	ErrInvalidJSON = errors.New("invalid json body")

	// ErrUnreadableCodec fails startup when a codec in the queue codec chain writes a media type that no codec in the
	// chain claims, since no consumer could decode its messages. The error carries the codec, named as written rather
	// than as the codec.Ordered wrapping it, and the media type.
	ErrUnreadableCodec = errors.New("codec writes a media type no codec reads")

	// ErrEncodeFailed is returned by Producer.Send when the codec chosen for the value fails to encode it. The error
	// carries the value's type and the codec's error.
	ErrEncodeFailed = errors.New("value not encodable")

	// ErrNotStarted is returned by Producer.Send while the backend's send half isn't open, before the app has
	// started or once it has stopped.
	ErrNotStarted = errors.New("producer not started")

	// ErrNotServing is returned by the Worker's check while it isn't receiving every queue with a handler, before the
	// runner serves or once it has stopped, and by Worker.Serve before Worker.Start has opened every queue.
	ErrNotServing = errors.New("worker not serving")
)

// panicError is the failure a recovered panic becomes. It matches ErrHandlerPanic, and keeps the stack for the log
// record.
type panicError struct {
	value any
	stack []byte
}

// Error returns ErrHandlerPanic's message followed by the panic's value.
func (e *panicError) Error() string {
	return fmt.Sprintf("%s: %v", ErrHandlerPanic, e.value)
}

// Unwrap returns ErrHandlerPanic.
func (*panicError) Unwrap() error {
	return ErrHandlerPanic
}
