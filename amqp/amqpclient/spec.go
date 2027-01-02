package amqpclient

import (
	"cmp"
	"time"
)

const (
	// DefaultConnectTimeout bounds each attempt to connect to an address, the TLS and AMQP handshakes included, when
	// Settings.ConnectTimeout is zero.
	DefaultConnectTimeout = 10 * time.Second

	// DefaultHeartbeat is the heartbeat interval a connection asks the broker for when Settings.Heartbeat is zero.
	DefaultHeartbeat = 10 * time.Second

	// DefaultReconnectInterval is the wait before the first reconnect attempt when Settings.ReconnectInterval is zero. It's
	// short because everything sent meanwhile fails, and backing off up to 16 times it spares a broker that's down.
	DefaultReconnectInterval = time.Second
)

// Spec is what a connection is built from: the operator's [Config] and the developer's [Settings]. [ProvideClient]'s
// constructor returns it, and a [Provider] takes it.
type Spec struct {
	// Config is the connection's operator settings, which configloader validates when it loads them.
	Config Config

	Settings
}

// Settings is a connection's developer settings: its connect timeout, heartbeat, reconnect interval and how often it
// checks its rotating files, the same in every environment. Each zero means its default. A [Provider] checks them,
// reporting each problem under its field path, such as Settings.Heartbeat.
type Settings struct {
	// ConnectTimeout bounds each attempt to connect to an address, the TLS and AMQP handshakes included. Zero means
	// [DefaultConnectTimeout].
	ConnectTimeout time.Duration `validate:"gte=0"`

	// Heartbeat is the heartbeat interval the connection asks the broker for, 1s or more, since amqp091 negotiates in
	// whole seconds; the shorter of it and the broker's applies. Zero means [DefaultHeartbeat]. Heartbeats can't be
	// turned off.
	Heartbeat time.Duration `validate:"eq=0|min=1s"`

	// ReconnectInterval is the wait before the first reconnect attempt after the connection drops. Repeated failures
	// back off up to 16 times it, with jitter. Zero means [DefaultReconnectInterval].
	ReconnectInterval time.Duration `validate:"gte=0"`

	// ReloadInterval is the least time between checks of the connection's rotating files, its password and TLS
	// material alike. Zero means configvalue's default of 30s.
	ReloadInterval time.Duration `validate:"gte=0"`
}

func (s Settings) connectTimeout() time.Duration {
	return cmp.Or(s.ConnectTimeout, DefaultConnectTimeout)
}

func (s Settings) heartbeat() time.Duration {
	return cmp.Or(s.Heartbeat, DefaultHeartbeat)
}

func (s Settings) reconnectInterval() time.Duration {
	return cmp.Or(s.ReconnectInterval, DefaultReconnectInterval)
}
