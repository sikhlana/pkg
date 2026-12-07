package postgresclient

import (
	"cmp"
	"errors"
	"time"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

const (
	// DefaultPort is the server's port when Port is zero.
	DefaultPort = 5432

	// DefaultConnectTimeout bounds opening a connection, the TLS handshake and authentication included, when
	// ConnectTimeout is zero.
	DefaultConnectTimeout = 10 * time.Second

	// DefaultMaxConns is the most connections a pool holds when PoolConfig.MaxConns is zero.
	DefaultMaxConns = 10

	// DefaultConnMaxLifetime is how long a connection is kept after it opens when PoolConfig.ConnMaxLifetime is zero.
	DefaultConnMaxLifetime = 30 * time.Minute

	// DefaultConnMaxIdleTime is how long an idle connection is kept when PoolConfig.ConnMaxIdleTime is zero.
	DefaultConnMaxIdleTime = 5 * time.Minute

	// DefaultHealthCheckPeriod is the interval between checks of idle connections when PoolConfig.HealthCheckPeriod is
	// zero.
	DefaultHealthCheckPeriod = time.Minute
)

// Config is a pool's operator settings, as separate fields rather than a connection string, so a file-backed password
// can rotate. A negative timeout fails its validate tag, and the TLS settings and the pool section are checked by their
// own Validate, so every problem is reported at once.
type Config struct {
	// Host is the server's host name or IP address. Required.
	Host string `mapstructure:"host" validate:"required"`

	// Port is the server's port. Zero means DefaultPort.
	Port int `mapstructure:"port" validate:"gte=0,lte=65535"`

	// User is the role the pool connects as. Required, so the OS user is never the default.
	User string `mapstructure:"user" validate:"required"`

	// Password is the user's password, re-read for every new connection, so a rotated file is picked up without a
	// restart. Unset sends none, for trust or certificate authentication.
	Password configvalue.String `mapstructure:"password"`

	// Database is the database to connect to. Empty means the server's default, a database named after the user.
	Database string `mapstructure:"database"`

	// Params are runtime parameters sent when each connection opens, such as application_name or search_path.
	Params map[string]string `mapstructure:"params"`

	// TLS sets the pool's TLS settings when enabled, re-reading the CA and key pair as they rotate. The server is
	// verified against Host unless server_name is set. A failed handshake fails the connection; it never falls back to
	// plaintext. Its problems are reported under tls.
	TLS tlsconfig.ClientConfig `mapstructure:"tls"`

	// ConnectTimeout bounds opening a connection, the TLS handshake and authentication included. Zero means
	// DefaultConnectTimeout.
	ConnectTimeout time.Duration `mapstructure:"connect_timeout" validate:"gte=0"`

	// Pool sets the pool's limits.
	Pool PoolConfig `mapstructure:"pool"`
}

// PoolConfig is a pool's limits. Its fields carry no validate tags, so its Validate always runs, reporting its problems
// alongside the rest of the Config's.
type PoolConfig struct {
	// MaxConns is the most connections the pool holds, in use and idle; an acquire over the limit waits. Zero means
	// DefaultMaxConns.
	MaxConns int32 `mapstructure:"max_conns"`

	// MinIdleConns is the fewest idle connections the pool keeps open, dialled in the background as soon as the pool
	// is built. Zero keeps none.
	MinIdleConns int32 `mapstructure:"min_idle_conns"`

	// ConnMaxLifetime is how long a connection is kept after it opens. Zero means DefaultConnMaxLifetime.
	ConnMaxLifetime time.Duration `mapstructure:"conn_max_lifetime"`

	// ConnMaxIdleTime is how long an idle connection is kept. Zero means DefaultConnMaxIdleTime.
	ConnMaxIdleTime time.Duration `mapstructure:"conn_max_idle_time"`

	// HealthCheckPeriod is the interval between checks of idle connections. Zero means DefaultHealthCheckPeriod.
	HealthCheckPeriod time.Duration `mapstructure:"health_check_period"`
}

// Validate returns every problem with the limits, joined, each under its key: a negative limit or duration, as the
// gte tag reports it, and ErrMinIdleConnsAboveMaxConns.
func (c PoolConfig) Validate() error {
	var errs []error

	negative := &configvalidator.RuleError{Tag: "gte", Param: "0"}

	if c.MaxConns < 0 {
		errs = append(errs, &configvalidator.Error{Key: "max_conns", Err: negative})
	}

	if c.MinIdleConns < 0 {
		errs = append(errs, &configvalidator.Error{Key: "min_idle_conns", Err: negative})
	}

	if c.ConnMaxLifetime < 0 {
		errs = append(errs, &configvalidator.Error{Key: "conn_max_lifetime", Err: negative})
	}

	if c.ConnMaxIdleTime < 0 {
		errs = append(errs, &configvalidator.Error{Key: "conn_max_idle_time", Err: negative})
	}

	if c.HealthCheckPeriod < 0 {
		errs = append(errs, &configvalidator.Error{Key: "health_check_period", Err: negative})
	}

	if c.MaxConns >= 0 && c.MinIdleConns > c.maxConns() {
		errs = append(errs, &configvalidator.Error{Key: "min_idle_conns", Err: ErrMinIdleConnsAboveMaxConns})
	}

	return errors.Join(errs...)
}

func (c Config) port() int {
	return cmp.Or(c.Port, DefaultPort)
}

func (c Config) connectTimeout() time.Duration {
	return cmp.Or(c.ConnectTimeout, DefaultConnectTimeout)
}

func (c PoolConfig) maxConns() int32 {
	return cmp.Or(c.MaxConns, DefaultMaxConns)
}

func (c PoolConfig) connMaxLifetime() time.Duration {
	return cmp.Or(c.ConnMaxLifetime, DefaultConnMaxLifetime)
}

func (c PoolConfig) connMaxIdleTime() time.Duration {
	return cmp.Or(c.ConnMaxIdleTime, DefaultConnMaxIdleTime)
}

func (c PoolConfig) healthCheckPeriod() time.Duration {
	return cmp.Or(c.HealthCheckPeriod, DefaultHealthCheckPeriod)
}
