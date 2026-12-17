package postgresclient

import (
	"cmp"
	"time"
)

const (
	// DefaultConnectTimeout bounds opening a connection, the TLS handshake and authentication included, when
	// Settings.ConnectTimeout is zero.
	DefaultConnectTimeout = 10 * time.Second

	// DefaultConnMaxLifetime is how long a connection is kept after it opens when PoolSettings.ConnMaxLifetime is zero.
	DefaultConnMaxLifetime = 30 * time.Minute

	// DefaultConnMaxIdleTime is how long an idle connection is kept when PoolSettings.ConnMaxIdleTime is zero.
	DefaultConnMaxIdleTime = 5 * time.Minute

	// DefaultHealthCheckPeriod is the interval between checks of idle connections when PoolSettings.HealthCheckPeriod
	// is zero.
	DefaultHealthCheckPeriod = time.Minute
)

// Spec is what a pool is built from: the operator's [Config] and the developer's [Settings]. [ProvideClient]'s
// constructor returns it, and a [Provider] takes it.
type Spec struct {
	// Config is the pool's operator settings, which configloader validates when it loads them.
	Config Config

	Settings
}

// Settings is a pool's developer settings: its runtime parameters, its connect timeout, its connections' lifetimes
// and how often it checks its rotating files, the same in every environment. Each zero means its default. A
// [Provider] checks them, reporting each problem under its field path, such as Settings.Pool.HealthCheckPeriod.
type Settings struct {
	// Params are runtime parameters sent when each connection opens, such as application_name or search_path. Nil
	// sends none.
	Params map[string]string

	// ConnectTimeout bounds opening a connection, the TLS handshake and authentication included. Zero means
	// [DefaultConnectTimeout].
	ConnectTimeout time.Duration `validate:"gte=0"`

	// Pool sets how long the pool keeps its connections and how often it checks idle ones.
	Pool PoolSettings

	// ReloadInterval is the least time between checks of the pool's rotating files, its password and TLS material
	// alike. Zero means configvalue's default of 30s.
	ReloadInterval time.Duration `validate:"gte=0"`
}

// PoolSettings is how long a pool keeps its connections and how often it checks idle ones. Each zero means its
// default; there's no way to turn any of them off, so set a long duration instead.
type PoolSettings struct {
	// ConnMaxLifetime is how long a connection is kept after it opens. Zero means [DefaultConnMaxLifetime].
	ConnMaxLifetime time.Duration `validate:"gte=0"`

	// ConnMaxIdleTime is how long an idle connection is kept. Zero means [DefaultConnMaxIdleTime].
	ConnMaxIdleTime time.Duration `validate:"gte=0"`

	// HealthCheckPeriod is the interval between checks of idle connections. Zero means [DefaultHealthCheckPeriod].
	HealthCheckPeriod time.Duration `validate:"gte=0"`
}

func (s Settings) connectTimeout() time.Duration {
	return cmp.Or(s.ConnectTimeout, DefaultConnectTimeout)
}

func (s PoolSettings) connMaxLifetime() time.Duration {
	return cmp.Or(s.ConnMaxLifetime, DefaultConnMaxLifetime)
}

func (s PoolSettings) connMaxIdleTime() time.Duration {
	return cmp.Or(s.ConnMaxIdleTime, DefaultConnMaxIdleTime)
}

func (s PoolSettings) healthCheckPeriod() time.Duration {
	return cmp.Or(s.HealthCheckPeriod, DefaultHealthCheckPeriod)
}
