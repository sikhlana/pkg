package mysqlclient

import (
	"cmp"
	"time"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

const (
	// DefaultPort is the server's port when Port is zero.
	DefaultPort = 3306

	// DefaultConnectTimeout bounds dialling a connection when ConnectTimeout is zero.
	DefaultConnectTimeout = 10 * time.Second

	// DefaultMaxConns is the most open connections a pool holds when PoolConfig.MaxConns is zero.
	DefaultMaxConns = 10

	// DefaultMaxIdleConns is the most idle connections a pool keeps when PoolConfig.MaxIdleConns is zero.
	DefaultMaxIdleConns = 10

	// DefaultConnMaxLifetime is how long a connection is kept after it opens when PoolConfig.ConnMaxLifetime is zero.
	DefaultConnMaxLifetime = 30 * time.Minute

	// DefaultConnMaxIdleTime is how long an idle connection is kept when PoolConfig.ConnMaxIdleTime is zero.
	DefaultConnMaxIdleTime = 5 * time.Minute
)

// Config is a pool's operator settings, as separate fields rather than a DSN, so a file-backed password can rotate. A
// negative timeout or limit fails its validate tag, and the TLS settings are checked by their own Validate, so every
// problem is reported at once.
type Config struct {
	// Host is the server's host name or IP address. Required.
	Host string `mapstructure:"host" validate:"required"`

	// Port is the server's port. Zero means DefaultPort.
	Port int `mapstructure:"port" validate:"gte=0,lte=65535"`

	// User is the account the pool connects as.
	User string `mapstructure:"user"`

	// Password is the user's password, re-read for every new connection, so a rotated file is picked up without a
	// restart. Unset sends none.
	Password configvalue.String `mapstructure:"password"`

	// Database is the default database of every connection. Empty selects none.
	Database string `mapstructure:"database"`

	// Params are session variables set when each connection opens, such as time_zone or sql_mode, with their values
	// as MySQL's SET takes them: a string value quoted, such as "'+00:00'". time_zone defaults to '+00:00', so
	// TIMESTAMP columns scan as the instants they hold whatever the server's own zone.
	Params map[string]string `mapstructure:"params"`

	// TLS sets the pool's TLS settings when enabled, re-reading the CA and key pair as they rotate. The server is
	// verified against Host unless server_name is set. Its problems are reported under tls.
	TLS tlsconfig.ClientConfig `mapstructure:"tls"`

	// ConnectTimeout bounds dialling a connection. Zero means DefaultConnectTimeout.
	ConnectTimeout time.Duration `mapstructure:"connect_timeout" validate:"gte=0"`

	// ReadTimeout bounds each read from a connection. Zero means none, so a query is bounded by its context alone.
	ReadTimeout time.Duration `mapstructure:"read_timeout" validate:"gte=0"`

	// WriteTimeout bounds each write to a connection. Zero means none, so a query is bounded by its context alone.
	WriteTimeout time.Duration `mapstructure:"write_timeout" validate:"gte=0"`

	// Pool sets the pool's limits.
	Pool PoolConfig `mapstructure:"pool"`
}

// PoolConfig is a pool's limits.
type PoolConfig struct {
	// MaxConns is the most open connections the pool holds, in use and idle; a query over the limit waits. Zero means
	// DefaultMaxConns.
	MaxConns int `mapstructure:"max_conns" validate:"gte=0"`

	// MaxIdleConns is the most idle connections the pool keeps, never more than MaxConns. Zero means
	// DefaultMaxIdleConns.
	MaxIdleConns int `mapstructure:"max_idle_conns" validate:"gte=0"`

	// ConnMaxLifetime is how long a connection is kept after it opens. Zero means DefaultConnMaxLifetime.
	ConnMaxLifetime time.Duration `mapstructure:"conn_max_lifetime" validate:"gte=0"`

	// ConnMaxIdleTime is how long an idle connection is kept. Zero means DefaultConnMaxIdleTime.
	ConnMaxIdleTime time.Duration `mapstructure:"conn_max_idle_time" validate:"gte=0"`
}

func (c Config) port() int {
	return cmp.Or(c.Port, DefaultPort)
}

func (c Config) connectTimeout() time.Duration {
	return cmp.Or(c.ConnectTimeout, DefaultConnectTimeout)
}

func (c PoolConfig) maxConns() int {
	return cmp.Or(c.MaxConns, DefaultMaxConns)
}

func (c PoolConfig) maxIdleConns() int {
	return cmp.Or(c.MaxIdleConns, DefaultMaxIdleConns)
}

func (c PoolConfig) connMaxLifetime() time.Duration {
	return cmp.Or(c.ConnMaxLifetime, DefaultConnMaxLifetime)
}

func (c PoolConfig) connMaxIdleTime() time.Duration {
	return cmp.Or(c.ConnMaxIdleTime, DefaultConnMaxIdleTime)
}
