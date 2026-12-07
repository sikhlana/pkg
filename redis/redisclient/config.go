package redisclient

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/tls/tlsconfig"
)

const (
	// DefaultConnectTimeout bounds opening a connection when ConnectTimeout is zero.
	DefaultConnectTimeout = 10 * time.Second

	// DefaultTopologyTimeout bounds each read from and write to a connection of a cluster or Sentinel client when
	// ReadTimeout or WriteTimeout is zero. go-redis runs work of its own on those topologies, such as reloading the
	// cluster's slots or asking the Sentinels for the primary, with no context deadline, so without a socket timeout a
	// half-open connection could hang it for good. A single node has no such work, and no timeout by default.
	DefaultTopologyTimeout = 30 * time.Second

	// DefaultMaxConns is the most connections a client's pool holds, per node, when PoolConfig.MaxConns is zero.
	DefaultMaxConns = 10

	// DefaultMaxIdleConns is the most idle connections a client's pool keeps, per node, when PoolConfig.MaxIdleConns is
	// zero.
	DefaultMaxIdleConns = 10

	// DefaultConnMaxLifetime is how long a connection is kept after it opens when PoolConfig.ConnMaxLifetime is zero.
	DefaultConnMaxLifetime = 30 * time.Minute

	// DefaultConnMaxIdleTime is how long an idle connection is kept when PoolConfig.ConnMaxIdleTime is zero.
	DefaultConnMaxIdleTime = 5 * time.Minute
)

// minIdleConnsKey is the pool's min_idle_conns key, which several of PoolConfig.Validate's problems are reported under.
const minIdleConnsKey = "min_idle_conns"

// noTimeout is go-redis's value for no socket timeout; its zero means a 5s default.
const noTimeout = -1

// noPoolTimeout is the wait for a free connection go-redis is given, long enough that a command's context decides it.
// go-redis has no value for no limit: zero means 30s, or the read timeout and a second.
const noPoolTimeout = 100 * 365 * 24 * time.Hour

// Config is a client's operator settings, as separate fields rather than a URL, so a file-backed password can rotate.
// Every problem is reported at once, each under its key: the tags check the timeouts, the TLS settings and the pool
// check themselves, and Topology checks the addresses and how the topology fields combine.
type Config struct {
	// Topology says where the client connects: its addresses, a cluster or a Sentinel-managed primary, and the database.
	// Its keys sit at the top level of the Config.
	Topology Topology `mapstructure:",squash"`

	// User is the ACL user the client authenticates as. Empty is the default user. Set without Password, or with
	// an empty one, the client still authenticates as that user, with an empty password, as an ACL nopass user expects.
	User string `mapstructure:"user"`

	// Password is the user's password, re-read for every new connection, so a rotated file is picked up without a
	// restart. Unset sends none.
	Password configvalue.String `mapstructure:"password"`

	// TLS sets the client's TLS settings when enabled, re-reading the CA and key pair as they rotate. A single node is
	// verified against its address's host unless server_name is set; a cluster's or Sentinel's nodes against the host
	// each is dialled at. Its problems are reported under tls.
	TLS tlsconfig.ClientConfig `mapstructure:"tls"`

	// ConnectTimeout bounds opening a connection. Zero means DefaultConnectTimeout.
	ConnectTimeout time.Duration `mapstructure:"connect_timeout" validate:"gte=0"`

	// ReadTimeout bounds each read from a connection. Zero means none for a single node, so a command is bounded by its
	// context's deadline alone, and DefaultTopologyTimeout for a cluster or a Sentinel-managed primary.
	ReadTimeout time.Duration `mapstructure:"read_timeout" validate:"gte=0"`

	// WriteTimeout bounds each write to a connection. Zero means none for a single node, so a command is bounded by its
	// context's deadline alone, and DefaultTopologyTimeout for a cluster or a Sentinel-managed primary.
	WriteTimeout time.Duration `mapstructure:"write_timeout" validate:"gte=0"`

	// Pool sets the client's pool limits, per node.
	Pool PoolConfig `mapstructure:"pool"`
}

// Topology is where a client connects, following go-redis: one address gives a single node, several addresses or
// Cluster a cluster, and a MasterName a Sentinel-managed primary found through the addresses. Its fields carry no
// validate tags, so its Validate always runs, reporting its problems alongside the rest of the Config's.
type Topology struct {
	// Addrs are the host:port addresses, an IPv6 host in brackets: the node, the cluster's seed nodes, or the Sentinels.
	// Required.
	Addrs []string `mapstructure:"addrs"`

	// MasterName is the primary's name, as the Sentinels know it. Set, the client finds the primary through the
	// Sentinels at Addrs.
	MasterName string `mapstructure:"master_name"`

	// Cluster makes a single address a cluster, for a managed cluster behind one discovery endpoint. Several addresses
	// are a cluster without it.
	Cluster bool `mapstructure:"cluster"`

	// SentinelUser is the ACL user the client authenticates to the Sentinels as, with an empty password when
	// SentinelPassword is unset or empty. It needs MasterName.
	SentinelUser string `mapstructure:"sentinel_user"`

	// SentinelPassword is the password the client authenticates to the Sentinels with. It needs MasterName. go-redis
	// takes it as a fixed string, so it's read once, when the client is built, and doesn't rotate.
	SentinelPassword configvalue.String `mapstructure:"sentinel_password"`

	// Database is the database number, 0 or more. A cluster has only database 0.
	Database int `mapstructure:"database"`
}

// PoolConfig is a client's pool limits, per node. Its fields carry no validate tags, so its Validate always runs,
// reporting its problems alongside the rest of the Config's.
type PoolConfig struct {
	// MaxConns is the most connections the pool holds for commands; a command over the limit waits. Zero means
	// DefaultMaxConns.
	MaxConns int `mapstructure:"max_conns"`

	// MinIdleConns is the fewest idle connections the pool keeps open, dialled in the background as soon as the client
	// is built. Zero keeps none.
	MinIdleConns int `mapstructure:"min_idle_conns"`

	// MaxIdleConns is the most idle connections the pool keeps. Zero means DefaultMaxIdleConns.
	MaxIdleConns int `mapstructure:"max_idle_conns"`

	// ConnMaxLifetime is how long a connection is kept after it opens. Zero means DefaultConnMaxLifetime.
	ConnMaxLifetime time.Duration `mapstructure:"conn_max_lifetime"`

	// ConnMaxIdleTime is how long an idle connection is kept. Zero means DefaultConnMaxIdleTime.
	ConnMaxIdleTime time.Duration `mapstructure:"conn_max_idle_time"`
}

// Validate returns every problem with the limits, joined, each under its key: a negative limit or duration, as the
// gte tag reports it, ErrMinIdleConnsAboveMaxConns and ErrMinIdleConnsAboveMaxIdleConns.
func (c PoolConfig) Validate() error {
	var errs []error

	negative := &configvalidator.RuleError{Tag: "gte", Param: "0"}

	if c.MaxConns < 0 {
		errs = append(errs, &configvalidator.Error{Key: "max_conns", Err: negative})
	}

	if c.MinIdleConns < 0 {
		errs = append(errs, &configvalidator.Error{Key: minIdleConnsKey, Err: negative})
	}

	if c.MaxIdleConns < 0 {
		errs = append(errs, &configvalidator.Error{Key: "max_idle_conns", Err: negative})
	}

	if c.ConnMaxLifetime < 0 {
		errs = append(errs, &configvalidator.Error{Key: "conn_max_lifetime", Err: negative})
	}

	if c.ConnMaxIdleTime < 0 {
		errs = append(errs, &configvalidator.Error{Key: "conn_max_idle_time", Err: negative})
	}

	if c.MaxConns >= 0 && c.MinIdleConns > c.maxConns() {
		errs = append(errs, &configvalidator.Error{Key: minIdleConnsKey, Err: ErrMinIdleConnsAboveMaxConns})
	}

	if c.MaxIdleConns >= 0 && c.MinIdleConns > c.maxIdleConns() {
		errs = append(errs, &configvalidator.Error{Key: minIdleConnsKey, Err: ErrMinIdleConnsAboveMaxIdleConns})
	}

	return errors.Join(errs...)
}

// Validate returns every problem, joined, each under its key: no addresses, as the required tag reports it; an
// invalid address with ErrInvalidAddress; a negative database, as the gte tag reports it; and the invalid combinations,
// ErrDatabaseInCluster, ErrClusterWithMasterName and ErrSentinelWithoutMasterName.
func (t Topology) Validate() error {
	var errs []error

	if len(t.Addrs) == 0 {
		errs = append(errs, &configvalidator.Error{Key: "addrs", Err: &configvalidator.RuleError{Tag: "required"}})
	}

	for i, addr := range t.Addrs {
		if !validAddress(addr) {
			errs = append(errs, &configvalidator.Error{Key: fmt.Sprintf("addrs[%d]", i), Err: ErrInvalidAddress})
		}
	}

	if t.Database < 0 {
		errs = append(errs, &configvalidator.Error{
			Key: "database",
			Err: &configvalidator.RuleError{Tag: "gte", Param: "0"},
		})
	}

	if t.Database > 0 && t.MasterName == "" && t.cluster() {
		errs = append(errs, &configvalidator.Error{Key: "database", Err: ErrDatabaseInCluster})
	}

	if t.Cluster && t.MasterName != "" {
		errs = append(errs, &configvalidator.Error{Key: "cluster", Err: ErrClusterWithMasterName})
	}

	if t.MasterName == "" {
		if t.SentinelUser != "" {
			errs = append(errs, &configvalidator.Error{Key: "sentinel_user", Err: ErrSentinelWithoutMasterName})
		}

		if t.SentinelPassword.IsSet() {
			errs = append(errs, &configvalidator.Error{Key: "sentinel_password", Err: ErrSentinelWithoutMasterName})
		}
	}

	return errors.Join(errs...)
}

// validAddress reports whether addr is a non-empty host and a port from 1 to 65535, as net.SplitHostPort splits it.
func validAddress(addr string) bool {
	host, port, err := net.SplitHostPort(addr)

	if err != nil || host == "" {
		return false
	}

	n, err := strconv.ParseUint(port, 10, 16)

	return err == nil && n > 0
}

// defaultTimeout returns the read and write timeout when the Config sets none: DefaultTopologyTimeout for a cluster or
// a Sentinel-managed primary, and none for a single node.
func (t Topology) defaultTimeout() time.Duration {
	if t.MasterName != "" || t.cluster() {
		return DefaultTopologyTimeout
	}

	return noTimeout
}

// cluster reports whether the topology, without a master name, makes a cluster.
func (t Topology) cluster() bool {
	return t.Cluster || len(t.Addrs) > 1
}

func (c Config) connectTimeout() time.Duration {
	return cmp.Or(c.ConnectTimeout, DefaultConnectTimeout)
}

func (c Config) readTimeout() time.Duration {
	return cmp.Or(c.ReadTimeout, c.Topology.defaultTimeout())
}

func (c Config) writeTimeout() time.Duration {
	return cmp.Or(c.WriteTimeout, c.Topology.defaultTimeout())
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
