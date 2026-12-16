package cachetiered

import (
	"time"

	"go.saifmahmud.name/pkg/config/configsize"
)

// DefaultMaxTTL caps how long L1 keeps a copy when [Config].MaxTTL is zero or less: 30s.
const DefaultMaxTTL = 30 * time.Second

// Config is one tiered instance's section of the app's cache config, under the key tiered.<name>.
type Config struct {
	// Under names the declared instance L1 sits in front of, its L2, such as a redis instance, matched ignoring case.
	// Unset, unknown, or itself layered, it fails startup with cache.ErrUnknownName or cache.ErrLayeredUnder once a cache
	// uses the tiered instance.
	Under string `mapstructure:"under"`

	// MaxSize bounds the keys and values L1 keeps, a size such as 32MiB or 33554432, as cache's memory section does.
	// Zero or less means [cache.DefaultMaxSize].
	MaxSize configsize.Bytes `mapstructure:"max_size"`

	// MaxTTL caps how long L1 keeps a copy, and so how long a copy whose drop was lost stays stale. A copy never
	// outlives the lifetime its value has left in L2 either. Zero or less means [DefaultMaxTTL].
	MaxTTL time.Duration `mapstructure:"max_ttl"`
}

// Configs is the app's tiered section: one [Config] per instance, by instance name. The app provides it from its cache
// config, under the key tiered, marked validate:"-".
type Configs map[string]Config

// maxTTL returns MaxTTL, or [DefaultMaxTTL] when it's zero or less.
func (c Config) maxTTL() time.Duration {
	if c.MaxTTL <= 0 {
		return DefaultMaxTTL
	}

	return c.MaxTTL
}
