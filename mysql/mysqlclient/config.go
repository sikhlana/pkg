package mysqlclient

import (
	"cmp"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

const (
	// DefaultPort is the server's port when Port is zero.
	DefaultPort = 3306

	// DefaultMaxConns is the most open connections a pool holds when PoolConfig.MaxConns is zero.
	DefaultMaxConns = 10

	// DefaultMaxIdleConns is the most idle connections a pool keeps when PoolConfig.MaxIdleConns is zero.
	DefaultMaxIdleConns = 10
)

// Config is a pool's operator settings, as separate fields rather than a DSN, so a file-backed password can rotate.
// Its session variables, timeouts and connection lifetimes are the developer's, in the [Settings] beside it in a
// [Spec]. A negative limit fails its validate tag, and the TLS settings are checked by their own Validate, so every
// problem is reported at once.
type Config struct {
	// Host is the server's host name or IP address. Required.
	Host string `mapstructure:"host" validate:"required"`

	// Port is the server's port. Zero means DefaultPort.
	Port int `mapstructure:"port" validate:"gte=0,lte=65535"`

	// Dialer names the one of the app's dialers that every connection the pool makes goes through. Host is then resolved
	// on the dialer's far side. Unset connects directly. The [Provider] checks that the app has it.
	Dialer string `mapstructure:"dialer"`

	// User is the account the pool connects as.
	User string `mapstructure:"user"`

	// Password is the user's password, re-read for every new connection, so a rotated file is picked up without a
	// restart. Unset sends none.
	Password configvalue.String `mapstructure:"password"`

	// Database is the default database of every connection. Empty selects none.
	Database string `mapstructure:"database"`

	// TLS sets the pool's TLS settings when enabled, re-reading the CA and key pair as they rotate. The server is
	// verified against Host unless server_name is set. Its problems are reported under tls.
	TLS tlsconfig.ClientConfig `mapstructure:"tls"`

	// Pool sets the pool's size limits.
	Pool PoolConfig `mapstructure:"pool"`
}

// PoolConfig is a pool's size limits. The connections' lifetimes are the developer's, in [PoolSettings].
type PoolConfig struct {
	// MaxConns is the most open connections the pool holds, in use and idle; a query over the limit waits. Zero means
	// DefaultMaxConns.
	MaxConns int `mapstructure:"max_conns" validate:"gte=0"`

	// MaxIdleConns is the most idle connections the pool keeps, never more than MaxConns. Zero means
	// DefaultMaxIdleConns.
	MaxIdleConns int `mapstructure:"max_idle_conns" validate:"gte=0"`
}

func (c Config) port() int {
	return cmp.Or(c.Port, DefaultPort)
}

func (c PoolConfig) maxConns() int {
	return cmp.Or(c.MaxConns, DefaultMaxConns)
}

func (c PoolConfig) maxIdleConns() int {
	return cmp.Or(c.MaxIdleConns, DefaultMaxIdleConns)
}
