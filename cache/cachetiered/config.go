package cachetiered

import "time"

// DefaultMaxTTL caps how long L1 keeps a copy when [Config].MaxTTL is zero or less: 30s.
const DefaultMaxTTL = 30 * time.Second

// Config is the tiered connector's section of the app's cache config, under the key tiered, which the app's section
// marks validate:"-".
type Config struct {
	// Under names the mode of the registered store L1 sits in front of, its L2, such as redis. Unset, unknown, or
	// itself layered, it fails startup.
	Under string `mapstructure:"under"`

	// MaxBytes bounds the keys and values L1 keeps, in bytes, as cache's memory section does. Zero or less means
	// [cache.DefaultMaxBytes].
	MaxBytes int64 `mapstructure:"max_bytes"`

	// MaxTTL caps how long L1 keeps a copy, and so how long a copy whose drop was lost stays stale. A copy never
	// outlives the lifetime its value has left in L2 either. Zero or less means [DefaultMaxTTL].
	MaxTTL time.Duration `mapstructure:"max_ttl"`
}

// maxTTL returns MaxTTL, or [DefaultMaxTTL] when it's zero or less.
func (c Config) maxTTL() time.Duration {
	if c.MaxTTL <= 0 {
		return DefaultMaxTTL
	}

	return c.MaxTTL
}
