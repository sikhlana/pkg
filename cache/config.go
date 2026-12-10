package cache

import "go.saifmahmud.name/pkg/config/configvalidator"

// DefaultMaxBytes is the byte budget of the memory store when [MemoryConfig.MaxBytes] is zero: 64 MiB.
const DefaultMaxBytes int64 = 64 << 20

// Config is cache's operator config. An app's cache section embeds it, squashed, beside the section of each connector
// the app registers, which it marks validate:"-" so a connector the mode doesn't select is never checked.
type Config struct {
	// Mode names the connector whose store keeps the values: memory, discard, or one registered with
	// [ProvideConnector]. It has no default, so a config that forgets it fails startup rather than caching within one
	// process on a deployment with several replicas.
	Mode string `mapstructure:"mode" validate:"required"`

	// Memory is the memory store's section, checked only when Mode is memory.
	Memory MemoryConfig `mapstructure:"memory" validate:"-"`
}

// Validate checks the memory section, reporting each problem under memory., only when Mode is memory, so a section the
// mode doesn't select is never checked.
func (c Config) Validate() error {
	if c.Mode != memoryMode {
		return nil
	}

	return configvalidator.ValidateField(&c, &c.Memory)
}

// MemoryConfig is the section of the memory store, [Memory].
type MemoryConfig struct {
	// MaxBytes bounds the keys and values the store keeps, in bytes, excluding the store's overhead per entry,
	// roughly 100 bytes, so small entries use more memory than it says. Zero means [DefaultMaxBytes].
	MaxBytes int64 `mapstructure:"max_bytes" validate:"gte=0"`
}

// maxBytes returns the byte budget, [DefaultMaxBytes] when MaxBytes is zero, or negative in a section [Config.Validate]
// doesn't check because the mode isn't memory.
func (c MemoryConfig) maxBytes() int64 {
	if c.MaxBytes <= 0 {
		return DefaultMaxBytes
	}

	return c.MaxBytes
}
