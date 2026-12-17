package redisclient

import (
	"errors"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrMinIdleConnsAboveMaxConns fails validation, under pool.min_idle_conns, for more idle connections to keep than
	// max_conns, or its default, allows, which would keep every connection open.
	ErrMinIdleConnsAboveMaxConns = errors.New("min_idle_conns above max_conns")

	// ErrMinIdleConnsAboveMaxIdleConns fails validation, under pool.min_idle_conns, for more idle connections to keep
	// than max_idle_conns, or its default, lets the pool keep: go-redis would close each connection returned past the
	// limit and dial again to refill, over and over.
	ErrMinIdleConnsAboveMaxIdleConns = errors.New("min_idle_conns above max_idle_conns")

	// ErrInvalidName fails startup for a ProvideClient given an empty name, or one with a character other than a
	// lowercase letter, a digit, "-" or "_". The error names the module and the name. It's fxwiring's ErrInvalidName.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrInvalidBuild fails startup for a ProvideClient constructor that isn't a func returning a [Spec], optionally
	// followed by an error, such as one returning the Config alone. The error names the client and the types. It's
	// fxwiring's ErrInvalidBuild.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild

	// ErrInvalidAddress fails validation, under addrs[i], for an address that isn't a non-empty host, a host name or an
	// IP address with an IPv6 one in brackets, followed by a colon and a port from 1 to 65535.
	ErrInvalidAddress = errors.New("invalid address")

	// ErrDatabaseInCluster fails validation, under database, for a database other than 0 on a cluster, whether chosen
	// by several addresses or by the cluster flag: a cluster has only database 0.
	ErrDatabaseInCluster = errors.New("database other than 0 on a cluster")

	// ErrClusterWithMasterName fails validation, under cluster, for the cluster flag together with a master name, which
	// go-redis would otherwise resolve by quietly choosing Sentinel.
	ErrClusterWithMasterName = errors.New("cluster with a master name")

	// ErrSentinelWithoutMasterName fails validation, under sentinel_user or sentinel_password, for Sentinel credentials
	// without a master name, where they'd be ignored.
	ErrSentinelWithoutMasterName = errors.New("sentinel credentials without a master name")
)
