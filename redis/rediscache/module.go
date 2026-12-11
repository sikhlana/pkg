package rediscache

import (
	"fmt"
	"maps"
	"slices"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

// Module registers one redis store, built by [New], per entry of [Configs], under the entry's name, for cache's caches
// to use by name. It takes [Configs] and a [redisclient.Provider] from the graph, so the app lists [redisclient.Module]
// beside it. An instance no cache uses builds no client and reads no file. It fails startup with
// [ErrDuplicateKeyPrefix] when two instances share a non-empty key prefix.
var Module = fx.Module("rediscache",
	cache.ProvideStores(newStores),
)

// storesParams is the input of the constructor [Module] registers the stores through.
type storesParams struct {
	fx.In

	Configs  Configs
	Provider redisclient.Provider
}

// newStores returns a [Store] per entry of p.Configs, in name order, failing with [ErrDuplicateKeyPrefix] for the
// first non-empty prefix two entries share. An empty prefix is left to its instance's own check when it opens.
func newStores(p storesParams) ([]cache.NamedStore, error) {
	names := slices.Sorted(maps.Keys(p.Configs))
	owners := make(map[string]string, len(names))
	stores := make([]cache.NamedStore, 0, len(names))

	for _, name := range names {
		cfg := p.Configs[name]

		if owner, taken := owners[cfg.KeyPrefix]; taken && cfg.KeyPrefix != "" {
			return nil, fmt.Errorf("%w: %q in redis.%s and redis.%s", ErrDuplicateKeyPrefix, cfg.KeyPrefix, owner, name)
		}

		s, err := New(Params{Name: name, Config: cfg, Provider: p.Provider})
		if err != nil {
			return nil, err
		}

		owners[cfg.KeyPrefix] = name
		stores = append(stores, cache.NamedStore{Name: name, Store: s})
	}

	return stores, nil
}
