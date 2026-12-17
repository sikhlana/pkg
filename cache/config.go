package cache

import "go.saifmahmud.name/pkg/config/configsize"

// DefaultMaxSize is the byte budget of a memory store when [MemoryConfig.MaxSize] is zero: 64 MiB.
const DefaultMaxSize = 64 * configsize.MiB

// Config is cache's operator config: each declared instance's [InstanceConfig], by instance name, the keys under the
// app's cache section. S is the app's struct of store sections, one field per store the app lists besides memory,
// tagged with the store's name and marked validate:"-", so a section an instance doesn't choose is never checked. A key
// naming no declared instance fails startup with [ErrUndeclared]; a declared instance with no entry behaves as one
// whose entry is empty. [ProvideConfig] hands it to cache.
type Config[S any] map[string]InstanceConfig[S]

// InstanceConfig is one instance's entry under the cache section: the store it uses, cache's own memory section, and
// the app's store sections, squashed beside them so each sits under its store's name.
type InstanceConfig[S any] struct {
	// Store names the store the instance uses, among those the developer listed: unset, the only one; with several,
	// it's required. An instance pinned to a store takes only that store's name, or none.
	Store string `mapstructure:"store"`

	// Memory is the instance's section for the memory store, checked when the instance opens if it resolves to memory.
	Memory MemoryConfig `mapstructure:"memory" validate:"-"`

	// Stores holds the app's store sections, each checked by its store when the instance resolves to it and opens.
	Stores S `mapstructure:",squash"`
}

// MemoryConfig is an instance's section for the memory store, [Memory].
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
