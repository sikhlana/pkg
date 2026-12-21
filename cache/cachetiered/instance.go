package cachetiered

import (
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cache"
)

// DefaultMaxTTL caps how long L1 keeps a copy when [InstanceSettings.MaxTTL] is zero or less: 30s.
const DefaultMaxTTL = 30 * time.Second

// instanceGroup is the private group tag [ProvideInstance] supplies each tiered instance's settings in.
const instanceGroup = `group:"cachetiered:instance::provided"`

// InstanceSettings is a tiered instance's developer settings, which [ProvideInstance] declares it with. They set how
// stale a copy can get, so they're the same in every environment. The zero InstanceSettings has no instance beneath.
type InstanceSettings struct {
	// Under names the declared instance L1 sits in front of, its L2, such as a redis instance, matched exactly by
	// cache. Drops from other replicas match it ignoring case, so a drop from a replica on an earlier version, whose
	// names cache matched ignoring case, still lands. Unset, undeclared, or itself layered, it fails startup with
	// cache.ErrUndeclared or cache.ErrLayeredUnder once a cache uses the tiered instance.
	Under string

	// MaxTTL caps how long L1 keeps a copy, and so how long a copy whose drop was lost stays stale. A copy never
	// outlives the lifetime its value has left in L2 either. Zero or less means [DefaultMaxTTL].
	MaxTTL time.Duration
}

// maxTTL returns MaxTTL, or [DefaultMaxTTL] when it's zero or less.
func (s InstanceSettings) maxTTL() time.Duration {
	if s.MaxTTL <= 0 {
		return DefaultMaxTTL
	}

	return s.MaxTTL
}

// declared is a tiered instance [ProvideInstance] declares, with its settings.
type declared struct {
	name     string
	settings InstanceSettings
}

// ProvideInstance declares the cache instance name, pinned to the tiered store [Module] registers, with s as its
// settings, so a cache over it reads through its own L1 in front of the instance s.Under names. Its entry under the
// cache section needs no store key, and one naming any store but tiered fails startup with cache.ErrPinnedStore; its
// tiered section is [Config]. An invalid name fails startup with cache.ErrInvalidName, and a name declared twice, here
// or through cache.ProvideInstance, with cache.ErrDuplicateInstance. An instance pinned to the tiered store through
// cache.ProvideInstance instead has no settings, and fails startup with cache.ErrUndeclared.
func ProvideInstance(name string, s InstanceSettings) fx.Option {
	return fx.Options(
		cache.ProvideInstance(name, cache.PinStore(storeName)),
		fx.Supply(fx.Annotate(declared{name: name, settings: s}, fx.ResultTags(instanceGroup))),
	)
}
