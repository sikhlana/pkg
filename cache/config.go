package cache

// DefaultMaxBytes is the byte budget of a memory store when [MemoryConfig.MaxBytes] is zero: 64 MiB.
const DefaultMaxBytes int64 = 64 << 20

// Config is cache's operator config. An app's cache section embeds it, squashed, beside the instances of each store
// driver the app registers, each a map by instance name it marks validate:"-", so an instance no cache uses is never
// checked.
type Config struct {
	// Default names the instance the app's default cache uses: memory, discard, or one declared under a driver's
	// section. It has no default, so a config that forgets it fails startup rather than caching within one process on a
	// deployment with several replicas.
	Default string `mapstructure:"default" validate:"required"`

	// Memory declares memory instances by name, beside the built-in memory, each with its own budget. Each one's section
	// is checked when it opens.
	Memory map[string]MemoryConfig `mapstructure:"memory" validate:"-"`
}

// MemoryConfig is the section of a memory store, [Memory].
type MemoryConfig struct {
	// MaxBytes bounds the keys and values the store keeps, in bytes, excluding the store's overhead per entry,
	// roughly 100 bytes, so small entries use more memory than it says. Zero means [DefaultMaxBytes].
	MaxBytes int64 `mapstructure:"max_bytes" validate:"gte=0"`
}

// maxBytes returns the byte budget, [DefaultMaxBytes] when MaxBytes is zero, or negative in a section no one checked.
func (c MemoryConfig) maxBytes() int64 {
	if c.MaxBytes <= 0 {
		return DefaultMaxBytes
	}

	return c.MaxBytes
}
