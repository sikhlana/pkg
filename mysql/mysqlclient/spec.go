package mysqlclient

import (
	"cmp"
	"time"
)

const (
	// DefaultConnectTimeout bounds opening a connection when Settings.ConnectTimeout is zero.
	DefaultConnectTimeout = 10 * time.Second

	// DefaultConnMaxLifetime is how long a connection is kept after it opens when PoolSettings.ConnMaxLifetime is zero.
	DefaultConnMaxLifetime = 30 * time.Minute

	// DefaultConnMaxIdleTime is how long an idle connection is kept when PoolSettings.ConnMaxIdleTime is zero.
	DefaultConnMaxIdleTime = 5 * time.Minute
)

// Spec is what a pool is built from: the operator's [Config] and the developer's [Settings]. [ProvideClient]'s
// constructor returns it, and a [Provider] takes it.
type Spec struct {
	// Config is the pool's operator settings, which configloader validates when it loads them.
	Config Config

	Settings
}

// Settings is a pool's developer settings: its session variables, its timeouts, its connections' lifetimes and how
// often it checks its rotating files, the same in every environment. Each zero means its default. A [Provider] checks
// them, reporting each problem under its field path, such as Settings.ReadTimeout.
type Settings struct {
	// Params are session variables set when each connection opens, such as time_zone or sql_mode, with their values
	// as MySQL's SET takes them: a string value quoted, such as "'+00:00'". time_zone defaults to '+00:00', so
	// TIMESTAMP columns scan as the instants they hold whatever the server's own zone.
	Params map[string]string

	// ConnectTimeout bounds opening a connection, from the dial to the last session variable. Zero means
	// [DefaultConnectTimeout].
	ConnectTimeout time.Duration `validate:"gte=0"`

	// ReadTimeout bounds each read from a connection. Zero means none, so a query is bounded by its context alone.
	ReadTimeout time.Duration `validate:"gte=0"`

	// WriteTimeout bounds each write to a connection. Zero means none, so a query is bounded by its context alone.
	WriteTimeout time.Duration `validate:"gte=0"`

	// Pool sets how long the pool keeps its connections.
	Pool PoolSettings

	// ReloadInterval is the least time between checks of the pool's rotating files, its password and TLS material
	// alike. Zero means configvalue's default of 30s.
	ReloadInterval time.Duration `validate:"gte=0"`
}

// PoolSettings is how long a pool keeps its connections. Each zero means its default; there's no way to turn either
// off, so set a long duration instead.
type PoolSettings struct {
	// ConnMaxLifetime is how long a connection is kept after it opens. Zero means [DefaultConnMaxLifetime].
	ConnMaxLifetime time.Duration `validate:"gte=0"`

	// ConnMaxIdleTime is how long an idle connection is kept. Zero means [DefaultConnMaxIdleTime].
	ConnMaxIdleTime time.Duration `validate:"gte=0"`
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
