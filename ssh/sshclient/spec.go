package sshclient

import (
	"cmp"
	"time"
)

const (
	// DefaultConnectTimeout bounds each attempt to connect to an address when Settings.ConnectTimeout is zero.
	DefaultConnectTimeout = 10 * time.Second

	// DefaultKeepAliveInterval is how often a client asks its server for a sign of life when Settings.KeepAliveInterval
	// is zero.
	DefaultKeepAliveInterval = 15 * time.Second
)

// Spec is what a client is built from: the operator's [Config] and the developer's [Settings]. A [Provider] takes it.
type Spec struct {
	// Config is the client's operator settings, which configloader validates when it loads them.
	Config Config

	Settings
}

// Settings is a client's developer settings, the same in every environment. Each zero means its default. A [Provider]
// checks them, reporting each problem under its field path, such as Settings.ConnectTimeout.
type Settings struct {
	// ConnectTimeout bounds each attempt to connect to an address as a whole: opening the connection, the SSH handshake,
	// and authentication with any wait for the agent. Zero means [DefaultConnectTimeout].
	ConnectTimeout time.Duration `validate:"gte=0"`

	// KeepAliveInterval is how often the client asks the server for a sign of life, and how long it waits for one before
	// it counts the connection as lost, so a dead connection is noticed within two. Zero means
	// [DefaultKeepAliveInterval]. Keepalives can't be turned off.
	KeepAliveInterval time.Duration `validate:"gte=0"`
}

func (s Settings) connectTimeout() time.Duration {
	return cmp.Or(s.ConnectTimeout, DefaultConnectTimeout)
}

func (s Settings) keepAliveInterval() time.Duration {
	return cmp.Or(s.KeepAliveInterval, DefaultKeepAliveInterval)
}
