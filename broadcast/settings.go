package broadcast

import (
	"fmt"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/fx/fxwiring"
)

const (
	// DefaultQueueSize is how many messages each topic queues awaiting its subscribers when [Settings.QueueSize] is
	// zero.
	DefaultQueueSize = 100

	// DefaultHeartbeatInterval is how often the heartbeat is sent when [Settings.HeartbeatInterval] is zero.
	DefaultHeartbeatInterval = 10 * time.Second

	// DefaultHeartbeatTimeoutIntervals is how many heartbeat intervals pass without a heartbeat before the heartbeat
	// check fails, when [Settings.HeartbeatTimeout] is zero.
	DefaultHeartbeatTimeoutIntervals = 3
)

// Settings is broadcast's developer settings: tuning that's the same in every environment. Each zero means its
// default. [NewReceiver] checks them.
type Settings struct {
	// QueueSize is how many messages each topic queues awaiting its subscribers; a message arriving at a full queue is
	// dropped. Zero means [DefaultQueueSize].
	QueueSize int `validate:"gte=0"`

	// HeartbeatInterval is how often the receiver sends its heartbeat, and how long each has to be sent before it's
	// abandoned. Zero means [DefaultHeartbeatInterval].
	HeartbeatInterval time.Duration `validate:"gte=0"`

	// HeartbeatTimeout is how long the heartbeat check waits for a heartbeat before it fails. It must be longer than
	// the interval; at two intervals or less, one abandoned heartbeat can count as an outage. Zero means
	// [DefaultHeartbeatTimeoutIntervals] intervals.
	HeartbeatTimeout time.Duration `validate:"gte=0"`
}

// WithSettings supplies s as the app's [Settings], which [Module]'s Receiver is built with.
func WithSettings(s Settings) fx.Option {
	return fxwiring.Settings(wiring, s)
}

// AsSettings annotates v, a [Settings] value for fx.Supply or a constructor returning one first for fx.Provide, to
// provide the app's Settings. It panics on anything else, such as a constructor returning a pointer to Settings.
func AsSettings(v any) any {
	return fxwiring.AsSettings[Settings](wiring, v)
}

// Validate returns [ErrHeartbeatTimeout], under HeartbeatTimeout, when the resolved heartbeat timeout isn't longer
// than the resolved interval.
func (s Settings) Validate() error {
	if interval, timeout := s.heartbeatInterval(), s.heartbeatTimeout(); timeout <= interval {
		return &configvalidator.Error{
			Key: "HeartbeatTimeout",
			Err: fmt.Errorf("%w: timeout %s, interval %s", ErrHeartbeatTimeout, timeout, interval),
		}
	}

	return nil
}

// check returns every problem with s, its validate tags' and [Settings.Validate]'s, each under its field path, such as
// Settings.QueueSize.
func (s Settings) check() error {
	return configvalidator.Validate(&struct{ Settings Settings }{s})
}

// queueSize returns QueueSize, or DefaultQueueSize when it's zero.
func (s Settings) queueSize() int {
	if s.QueueSize == 0 {
		return DefaultQueueSize
	}

	return s.QueueSize
}

// heartbeatInterval returns HeartbeatInterval, or DefaultHeartbeatInterval when it's zero.
func (s Settings) heartbeatInterval() time.Duration {
	if s.HeartbeatInterval == 0 {
		return DefaultHeartbeatInterval
	}

	return s.HeartbeatInterval
}

// heartbeatTimeout returns HeartbeatTimeout, or DefaultHeartbeatTimeoutIntervals resolved intervals when it's zero.
func (s Settings) heartbeatTimeout() time.Duration {
	if s.HeartbeatTimeout == 0 {
		return DefaultHeartbeatTimeoutIntervals * s.heartbeatInterval()
	}

	return s.HeartbeatTimeout
}
