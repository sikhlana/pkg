package postgresclient

import (
	"cmp"
	"errors"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

const (
	// DefaultPort is the server's port when Port is zero.
	DefaultPort = 5432

	// DefaultMaxConns is the most connections a pool holds when PoolConfig.MaxConns is zero.
	DefaultMaxConns = 10
)

// Config is a pool's operator settings, as separate fields rather than a connection string, so a file-backed password
// can rotate. Its runtime parameters, timeout and connection lifetimes are the developer's, in the [Settings] beside it
// in a [Spec]. The tags check the host, user and port, and the TLS settings and the pool section are checked by their
// own Validate, so every problem is reported at once.
type Config struct {
	// Host is the server's host name or IP address. Required.
	Host string `mapstructure:"host" validate:"required"`

	// Port is the server's port. Zero means DefaultPort.
	Port int `mapstructure:"port" validate:"gte=0,lte=65535"`

	// Dialer names the one of the app's dialers that every connection the pool makes goes through. Host is then resolved
	// on the dialer's far side. Unset connects directly. The [Provider] checks that the app has it.
	Dialer string `mapstructure:"dialer"`

	// User is the role the pool connects as. Required, so the OS user is never the default.
	User string `mapstructure:"user" validate:"required"`

	// Password is the user's password, re-read for every new connection, so a rotated file is picked up without a
	// restart. Unset sends none, for trust or certificate authentication.
	Password configvalue.String `mapstructure:"password"`

	// Database is the database to connect to. Empty means the server's default, a database named after the user.
	Database string `mapstructure:"database"`

	// TLS sets the pool's TLS settings when enabled, re-reading the CA and key pair as they rotate. The server is
	// verified against Host unless server_name is set. A failed handshake fails the connection; it never falls back to
	// plaintext. Its problems are reported under tls.
	TLS tlsconfig.ClientConfig `mapstructure:"tls"`

	// Pool sets the pool's size limits.
	Pool PoolConfig `mapstructure:"pool"`
}

// PoolConfig is a pool's size limits. Its fields carry no validate tags, so its Validate always runs, reporting its
// problems alongside the rest of the Config's. The connections' lifetimes are the developer's, in [PoolSettings].
type PoolConfig struct {
	// MaxConns is the most connections the pool holds, in use and idle; an acquire over the limit waits. Zero means
	// DefaultMaxConns.
	MaxConns int32 `mapstructure:"max_conns"`

	// MinIdleConns is the fewest idle connections the pool keeps open, dialled in the background as soon as the pool
	// is built. Zero keeps none.
	MinIdleConns int32 `mapstructure:"min_idle_conns"`
}

// Validate returns every problem with the limits, joined, each under its key: a negative limit, as the gte tag reports
// it, and ErrMinIdleConnsAboveMaxConns.
func (c PoolConfig) Validate() error {
	var errs []error

	negative := &configvalidator.RuleError{Tag: "gte", Param: "0"}

	if c.MaxConns < 0 {
		errs = append(errs, &configvalidator.Error{Key: "max_conns", Err: negative})
	}

	if c.MinIdleConns < 0 {
		errs = append(errs, &configvalidator.Error{Key: "min_idle_conns", Err: negative})
	}

	if c.MaxConns >= 0 && c.MinIdleConns > c.maxConns() {
		errs = append(errs, &configvalidator.Error{Key: "min_idle_conns", Err: ErrMinIdleConnsAboveMaxConns})
	}

	return errors.Join(errs...)
}

func (c Config) port() int {
	return cmp.Or(c.Port, DefaultPort)
}

func (c PoolConfig) maxConns() int32 {
	return cmp.Or(c.MaxConns, DefaultMaxConns)
}
