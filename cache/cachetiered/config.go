package cachetiered

import "go.saifmahmud.name/pkg/config/configsize"

// Config is one tiered instance's section of the app's cache config, under the key tiered in the instance's entry,
// cache.<name>.tiered. max_size is its only key: the instance beneath and the cap on a copy's lifetime are the
// developer's, in the [InstanceSettings] [ProvideInstance] takes.
type Config struct {
	// MaxSize bounds the keys and values L1 keeps, a size such as 32MiB or 33554432, as cache's memory section does.
	// Zero or less means [cache.DefaultMaxSize].
	MaxSize configsize.Bytes `mapstructure:"max_size"`
}
