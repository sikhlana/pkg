package rediscache

import (
	"fmt"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/fx/fxwiring"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

// wiring checks the instance names [New] is given, by cache's rule.
var wiring = fxwiring.For("rediscache")

// storeName is the name [Module] registers the redis store under, which an instance's store key names.
const storeName = "redis"

// Module registers the redis store with cache, building one [Store], by [New], per declared instance whose store
// resolves to redis, from the instance's redis section. It takes a [redisclient.Provider] from the graph, so the app
// lists [redisclient.Module] beside it, and the app's cache config names the redis section as a [Config]. An instance
// no cache uses builds no client and reads no file. It fails startup with [ErrDuplicateKeyPrefix] when two instances
// resolving to redis share a non-empty key prefix.
var Module = fx.Module("rediscache",
	cache.ProvideStore(storeName, newFactory),
)

// factoryParams is the input of the constructor [Module] registers the redis store through.
type factoryParams struct {
	fx.In

	Provider redisclient.Provider
}

// newFactory returns the factory cache builds each redis instance's [Store] with, from the instance's redis section.
// cache calls it once per instance resolving to redis, each in turn at startup, and it fails with
// [ErrDuplicateKeyPrefix] for an instance whose non-empty prefix an earlier one took. An empty prefix is left to its
// instance's own check when it opens.
func newFactory(p factoryParams) func(name string, cfg Config) (*Store, error) {
	owners := map[string]string{}

	return func(name string, cfg Config) (*Store, error) {
		if owner, taken := owners[cfg.KeyPrefix]; taken && cfg.KeyPrefix != "" {
			return nil, fmt.Errorf("%w: %q in cache.%s.redis and cache.%s.redis",
				ErrDuplicateKeyPrefix, cfg.KeyPrefix, owner, name)
		}

		s, err := New(Params{Name: name, Config: cfg, Provider: p.Provider})
		if err != nil {
			return nil, err
		}

		owners[cfg.KeyPrefix] = name

		return s, nil
	}
}
