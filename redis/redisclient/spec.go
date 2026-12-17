package redisclient

import (
	"cmp"
	"time"
)

const (
	// DefaultConnectTimeout bounds opening a connection when Settings.ConnectTimeout is zero.
	DefaultConnectTimeout = 10 * time.Second

	// DefaultTopologyTimeout bounds each read from and write to a connection of a cluster or Sentinel client when
	// Settings.ReadTimeout or Settings.WriteTimeout is zero. go-redis runs work of its own on those topologies, such as
	// reloading the cluster's slots or asking the Sentinels for the primary, with no context deadline, so without a
	// socket timeout a half-open connection could hang it for good. A single node has no such work, and no timeout by
	// default.
	DefaultTopologyTimeout = 30 * time.Second

	// DefaultConnMaxLifetime is how long a connection is kept after it opens when PoolSettings.ConnMaxLifetime is zero.
	DefaultConnMaxLifetime = 30 * time.Minute

	// DefaultConnMaxIdleTime is how long an idle connection is kept when PoolSettings.ConnMaxIdleTime is zero.
	DefaultConnMaxIdleTime = 5 * time.Minute
)

// Spec is what a client is built from: the operator's [Config] and the developer's [Settings]. [ProvideClient]'s
// constructor returns it, and a [Provider] takes it.
type Spec struct {
	// Config is the client's operator settings, which configloader validates when it loads them.
	Config Config

	Settings
}

// Settings is a client's developer settings: its timeouts, its connections' lifetimes and how often it checks its
// rotating files, the same in every environment. Each zero means its default. A [Provider] checks them, reporting
// each problem under its field path, such as Settings.Pool.ConnMaxLifetime.
type Settings struct {
	// ConnectTimeout bounds opening a connection: the client dials once, rather than go-redis's five attempts. Zero
	// means [DefaultConnectTimeout].
	ConnectTimeout time.Duration `validate:"gte=0"`

	// ReadTimeout bounds each read from a connection. Zero means none for a single node, so a command is bounded by its
	// context's deadline alone, and [DefaultTopologyTimeout] for a cluster or a Sentinel-managed primary.
	ReadTimeout time.Duration `validate:"gte=0"`

	// WriteTimeout bounds each write to a connection. Zero means none for a single node, so a command is bounded by its
	// context's deadline alone, and [DefaultTopologyTimeout] for a cluster or a Sentinel-managed primary.
	WriteTimeout time.Duration `validate:"gte=0"`

	// Pool sets how long the pool keeps its connections.
	Pool PoolSettings

	// ReloadInterval is the least time between checks of the client's rotating files, its password and TLS material
	// alike. Zero means configvalue's default of 30s.
	ReloadInterval time.Duration `validate:"gte=0"`
}

// PoolSettings is how long a client's pool keeps its connections, per node. Each zero means its default; there's no
// way to turn either off, so set a long duration instead.
type PoolSettings struct {
	// ConnMaxLifetime is how long a connection is kept after it opens. Zero means [DefaultConnMaxLifetime].
	ConnMaxLifetime time.Duration `validate:"gte=0"`

	// ConnMaxIdleTime is how long an idle connection is kept. Zero means [DefaultConnMaxIdleTime].
	ConnMaxIdleTime time.Duration `validate:"gte=0"`
}

func (s Settings) connectTimeout() time.Duration {
	return cmp.Or(s.ConnectTimeout, DefaultConnectTimeout)
}

func (s Spec) readTimeout() time.Duration {
	return cmp.Or(s.ReadTimeout, s.Config.Topology.defaultTimeout())
}

func (s Spec) writeTimeout() time.Duration {
	return cmp.Or(s.WriteTimeout, s.Config.Topology.defaultTimeout())
}

func (s PoolSettings) connMaxLifetime() time.Duration {
	return cmp.Or(s.ConnMaxLifetime, DefaultConnMaxLifetime)
}

func (s PoolSettings) connMaxIdleTime() time.Duration {
	return cmp.Or(s.ConnMaxIdleTime, DefaultConnMaxIdleTime)
}
