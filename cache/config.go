package cache

import "go.saifmahmud.name/pkg/config/configsize"

// DefaultMaxSize is the byte budget of a memory store when [MemoryConfig.MaxSize] is zero: 64 MiB.
const DefaultMaxSize = 64 * configsize.MiB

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
	// MaxSize bounds the keys and values the store keeps, a size such as 64MiB or 67108864, excluding the store's
	// overhead per entry, roughly 100 bytes, so small entries use more memory than it says. Zero means
	// [DefaultMaxSize].
	MaxSize configsize.Bytes `mapstructure:"max_size" validate:"gte=0"`
}

// maxSize returns the byte budget, [DefaultMaxSize] when MaxSize is zero, or negative in a section no one checked.
func (c MemoryConfig) maxSize() configsize.Bytes {
	if c.MaxSize <= 0 {
		return DefaultMaxSize
	}

	return c.MaxSize
}
