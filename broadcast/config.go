package broadcast

import "time"

const (
	// DefaultQueueSize is how many messages each topic queues awaiting its subscribers when Config.QueueSize is zero.
	DefaultQueueSize = 100

	// DefaultHeartbeatInterval is how often the heartbeat is sent when Config.HeartbeatInterval is zero.
	DefaultHeartbeatInterval = 10 * time.Second

	// DefaultHeartbeatTimeoutIntervals is how many heartbeat intervals pass without a heartbeat before the heartbeat
	// check fails, when Config.HeartbeatTimeout is zero.
	DefaultHeartbeatTimeoutIntervals = 3
)

// Config is broadcast's operator config. An app's broadcast section embeds it, squashed, beside each connector's
// section, which it marks validate:"-" so a connector the mode doesn't select is never checked.
type Config struct {
	// Mode names the connector that carries broadcasts. It has no default, so a config that forgets it fails startup
	// rather than broadcasting to nobody.
	Mode string `mapstructure:"mode" validate:"required"`

	// QueueSize is how many messages each topic queues awaiting its subscribers; a message arriving at a full queue is
	// dropped. Zero means DefaultQueueSize.
	QueueSize int `mapstructure:"queue_size" validate:"gte=0"`

	// HeartbeatInterval is how often the receiver sends its heartbeat. Zero means DefaultHeartbeatInterval.
	HeartbeatInterval time.Duration `mapstructure:"heartbeat_interval" validate:"gte=0"`

	// HeartbeatTimeout is how long the heartbeat check waits for a heartbeat before it fails. It must be longer than
	// the interval. Zero means DefaultHeartbeatTimeoutIntervals intervals.
	HeartbeatTimeout time.Duration `mapstructure:"heartbeat_timeout" validate:"gte=0"`
}

// queueSize returns QueueSize, or DefaultQueueSize when it's zero.
func (c Config) queueSize() int {
	if c.QueueSize == 0 {
		return DefaultQueueSize
	}

	return c.QueueSize
}

// heartbeatInterval returns HeartbeatInterval, or DefaultHeartbeatInterval when it's zero.
func (c Config) heartbeatInterval() time.Duration {
	if c.HeartbeatInterval == 0 {
		return DefaultHeartbeatInterval
	}

	return c.HeartbeatInterval
}

// heartbeatTimeout returns HeartbeatTimeout, or DefaultHeartbeatTimeoutIntervals resolved intervals when it's zero.
func (c Config) heartbeatTimeout() time.Duration {
	if c.HeartbeatTimeout == 0 {
		return DefaultHeartbeatTimeoutIntervals * c.heartbeatInterval()
	}

	return c.HeartbeatTimeout
}
