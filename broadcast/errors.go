package broadcast

import (
	"errors"
	"fmt"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrNothingDeclared fails startup when no backend is registered, whatever [Config.Backend] says, such as an app that
	// doesn't list [ProvideLocal]. The error names the module.
	ErrNothingDeclared = fxwiring.ErrNothingDeclared

	// ErrChoiceRequired fails startup when [Config.Backend] is unset and several backends are registered. The error names
	// the key, broadcast.backend, and the registered backends.
	ErrChoiceRequired = fxwiring.ErrChoiceRequired

	// ErrUndeclared fails startup when [Config.Backend] names no registered backend, and for a field of the app's backend
	// sections that names none, naming the key or the field and the registered backends. [Broadcaster.Broadcast] returns
	// it for a topic no subscriber in the app subscribes to, naming the topic.
	ErrUndeclared = fxwiring.ErrUndeclared

	// ErrInvalidBuild fails startup for a [ProvideBackend] constructor that doesn't return a factory of a [Backend], a
	// [ProvideConfig] constructor that doesn't return a [Config], and a field of the app's backend sections of another
	// type than its backend's section. The error names the types.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild

	// ErrDuplicateBackend fails startup when two backends are registered under one name. The error carries the
	// name.
	ErrDuplicateBackend = errors.New("duplicate backend name")

	// ErrInvalidName fails startup for a [ProvideBackend] given an empty name, or one with a character other than a
	// lowercase letter, a digit, "-" or "_". The error carries the name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidTopic is returned by Broadcaster.Broadcast, and fails startup for a subscriber, for a topic that is
	// empty or holds a character other than a letter, a digit, "-", "_" or ".". The error carries the topic.
	ErrInvalidTopic = errors.New("invalid topic")

	// ErrReservedTopic is returned by Broadcaster.Broadcast, and fails startup for a subscriber, for a topic starting
	// "broadcast.", which the module keeps for its own use, the heartbeat's among them. The error carries the topic.
	ErrReservedTopic = errors.New("reserved topic")

	// ErrUnreadableCodec fails startup when a codec in the broadcast codec chain writes a media type that no codec in
	// the chain claims, since no replica could decode its messages. The error carries the codec, named as written
	// rather than as the codec.Ordered wrapping it, and the media type.
	ErrUnreadableCodec = errors.New("codec writes a media type no codec reads")

	// ErrHeartbeatTimeout fails building a Receiver whose [Settings] resolve to a heartbeat timeout no longer than the
	// heartbeat interval, under Settings.HeartbeatTimeout. The error carries both.
	ErrHeartbeatTimeout = errors.New("heartbeat timeout not longer than heartbeat interval")

	// ErrNotStarted is returned by Broadcaster.Broadcast while the backend's publish half isn't open: before the
	// app has started, or once it has stopped.
	ErrNotStarted = errors.New("broadcaster not started")

	// ErrNotServing is returned by the Receiver's checks while its subscription isn't serving: the runner hasn't
	// started serving it, or has stopped.
	ErrNotServing = errors.New("receiver not serving")

	// ErrNoHeartbeat is returned by the heartbeat check when no heartbeat has arrived through the backend within the
	// heartbeat timeout. The error carries how long ago the last one arrived.
	ErrNoHeartbeat = errors.New("no heartbeat received")

	// ErrNoDecoder is a subscriber's failure when no codec in the broadcast codec chain decodes the message's media
	// type into the subscriber's type. It's logged and counted, never returned to the sender. The error carries the
	// media type and the type.
	ErrNoDecoder = errors.New("no codec decodes the message")

	// ErrInvalidJSON is a subscriber's failure when a message whose media type is application/json, or ends in +json,
	// fails to decode: broken JSON; through the standard JSON or protojson codec, a value followed by anything but
	// whitespace (codec.ErrTrailingData); or valid JSON the target can't take, such as the wrong shape or an error from
	// the type's own UnmarshalJSON. A +json codec decides its own strictness about what follows the value. It's logged
	// and counted, never returned to the sender. The error carries the codec's error.
	ErrInvalidJSON = errors.New("invalid json body")

	// ErrSubscriberPanic is a subscriber's failure when decoding its copy of a message, or its handler, panicked. The
	// panic is recovered, logged with its stack and counted like a returned error, never returned to the sender, and
	// the topic's other subscribers still run. The error carries the panic value.
	ErrSubscriberPanic = errors.New("subscriber panicked")

	// ErrEncodeFailed is returned by Broadcaster.Broadcast when the codec chosen for the value fails to encode it. It's
	// recorded as a failed send. The error carries the value's type and the codec's error.
	ErrEncodeFailed = errors.New("value not encodable")
)

// panicError is the failure a subscriber's recovered panic becomes. It matches ErrSubscriberPanic, and keeps the
// stack for the log record.
type panicError struct {
	value any
	stack []byte
}

// Error returns ErrSubscriberPanic's message followed by the panic's value.
func (e *panicError) Error() string {
	return fmt.Sprintf("%s: %v", ErrSubscriberPanic, e.value)
}

// Unwrap returns ErrSubscriberPanic.
func (*panicError) Unwrap() error {
	return ErrSubscriberPanic
}
