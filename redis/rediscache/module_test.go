package rediscache_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/redis/rediscache"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

func TestARedisDefaultKeepsValuesInRedis(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	c := started(t, instance, onRedis(srv.config("billing")), newRecorder())

	require.NoError(t, c.Put(t.Context(), "greeting", "hello", time.Minute))

	assert.JSONEq(t, `"hello"`, srv.raw(t).Get(t.Context(), "billing/cache/greeting").Val(),
		"the value is a Redis key under the prefix's cache namespace")

	got, ok, err := cache.Get[string](t.Context(), c, "greeting")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "hello", got)
}

func TestACounterCreatedThroughTheCacheIncrementsOnRedis(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	c := started(t, instance, onRedis(srv.config("billing")), newRecorder())

	n, err := c.IncrementOrAdd(t.Context(), "hits", 1, time.Minute)
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)

	n, ok, err := c.Increment(t.Context(), "hits", 1)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(2), n)

	got, ok, err := cache.Get[int64](t.Context(), c, "hits")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(2), got)
}

func TestAnIncrementedCounterKeepsItsExpiry(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	c := started(t, instance, onRedis(srv.config("billing")), newRecorder())

	_, err := c.IncrementOrAdd(t.Context(), "hits", 1, 200*time.Millisecond)
	require.NoError(t, err)

	_, ok, err := c.Increment(t.Context(), "hits", 1)
	require.NoError(t, err)
	require.True(t, ok)

	time.Sleep(300 * time.Millisecond)

	_, ok, err = cache.Get[int64](t.Context(), c, "hits")
	require.NoError(t, err)
	assert.False(t, ok, "the counter expired with its first lifetime")
}

func TestUnusedInstanceBuildsNoClient(t *testing.T) {
	t.Parallel()

	rec := newRecorder()

	// A password file that doesn't exist fails any build of the client, so start succeeding proves nothing read it.
	cfg := rediscache.Config{
		KeyPrefix: "billing",
		Client: redisclient.Config{
			Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:6379"}},
			Password: missingFile(t),
		},
	}
	c := started(t, "plain", map[string]cache.InstanceConfig[sections]{
		instance: redisEntry("redis", cfg),
		"plain":  {Store: "memory"},
	}, rec, cache.ProvideMemory())

	require.NoError(t, c.Put(t.Context(), "greeting", "hello", time.Minute))
	assert.Zero(t, rec.builds.Load(), "an unused instance builds no client and checks no section")
}

func TestAnInstanceChoosingAnotherStoreBuildsNothingHere(t *testing.T) {
	t.Parallel()

	rec := newRecorder()

	// The redis section is incomplete, with no key_prefix and no addrs, so checking it would fail startup.
	c := started(t, instance, map[string]cache.InstanceConfig[sections]{
		instance: redisEntry("memory", rediscache.Config{Client: redisclient.Config{Password: missingFile(t)}}),
	}, rec, cache.ProvideMemory())

	require.NoError(t, c.Put(t.Context(), "greeting", "hello", time.Minute))

	got, ok, err := cache.Get[string](t.Context(), c, "greeting")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "hello", got, "kept in memory")
	assert.Zero(t, rec.builds.Load(), "no redis store, and no client, is built for an instance on memory")
}

func TestEachInstanceKeepsValuesOnItsOwnServer(t *testing.T) {
	t.Parallel()

	shared, limits := startServer(t), startServer(t)

	var (
		app    *cache.Cache
		caches *cache.Caches
	)

	a := fxtest.New(t,
		fx.NopLogger,
		cache.Module,
		rediscache.Module,
		fx.Supply(newRecorder().provider()),
		cache.WithSettings(cache.Settings{Default: "shared"}),
		declared(map[string]cache.InstanceConfig[sections]{
			"shared":  redisEntry("", shared.config("orders")),
			"limiter": redisEntry("", limits.config("orders-limits")),
		}),
		fx.Populate(&app, &caches),
	)

	limiter, err := caches.Cache("limiter")
	require.NoError(t, err)

	a.RequireStart()
	t.Cleanup(a.RequireStop)

	require.NoError(t, app.Put(t.Context(), "k", "app", time.Minute))
	require.NoError(t, limiter.Put(t.Context(), "k", "limiter", time.Minute))

	assert.JSONEq(t, `"app"`, shared.raw(t).Get(t.Context(), "orders/cache/k").Val())
	assert.JSONEq(t, `"limiter"`, limits.raw(t).Get(t.Context(), "orders-limits/cache/k").Val())
	assert.Zero(t, shared.raw(t).Exists(t.Context(), "orders-limits/cache/k").Val(), "nothing of limiter's on shared")
	assert.Zero(t, limits.raw(t).Exists(t.Context(), "orders/cache/k").Val(), "nothing of shared's on limiter's server")
}

func TestARepeatedPrefixFailsStartup(t *testing.T) {
	t.Parallel()

	client := redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:6379"}}}
	rec := newRecorder()

	err := fx.New(fx.NopLogger,
		cache.Module,
		rediscache.Module,
		fx.Supply(rec.provider()),
		cache.WithSettings(cache.Settings{Default: "other"}),
		declared(map[string]cache.InstanceConfig[sections]{
			"shared":  redisEntry("", rediscache.Config{KeyPrefix: "orders", Client: client}),
			"limiter": redisEntry("", rediscache.Config{KeyPrefix: "orders", Client: client}),
			"other":   redisEntry("", rediscache.Config{KeyPrefix: "billing", Client: client}),
		}),
	).Err()

	require.ErrorIs(t, err, rediscache.ErrDuplicateKeyPrefix, "checked though no cache uses either")
	assert.Contains(t, err.Error(), `"orders" in cache.limiter.redis and cache.shared.redis`)
	assert.Zero(t, rec.builds.Load(), "no client is built")
}

func TestAnUnchosenSectionIsntCompared(t *testing.T) {
	t.Parallel()

	client := redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:6379"}}}

	err := fx.New(fx.NopLogger,
		cache.Module,
		cache.ProvideMemory(),
		rediscache.Module,
		fx.Supply(newRecorder().provider()),
		cache.WithSettings(cache.Settings{Default: "shared"}),
		declared(map[string]cache.InstanceConfig[sections]{
			"shared":  redisEntry("redis", rediscache.Config{KeyPrefix: "orders", Client: client}),
			"limiter": redisEntry("memory", rediscache.Config{KeyPrefix: "orders", Client: client}),
		}),
	).Err()

	require.NoError(t, err, "limiter's redis section is left out, since limiter resolves to memory")
}

func TestMissingPrefixesArentDuplicates(t *testing.T) {
	t.Parallel()

	client := redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:6379"}}}
	rec := newRecorder()

	a := fx.New(fx.NopLogger,
		cache.Module,
		rediscache.Module,
		fx.Supply(rec.provider()),
		cache.WithSettings(cache.Settings{Default: "shared"}),
		declared(map[string]cache.InstanceConfig[sections]{
			"shared":  redisEntry("", rediscache.Config{Client: client}),
			"limiter": redisEntry("", rediscache.Config{Client: client}),
		}),
		fx.Invoke(func(*cache.Cache) {}),
	)
	require.NoError(t, a.Err())

	err := a.Start(t.Context())

	require.Error(t, err)
	require.NotErrorIs(t, err, rediscache.ErrDuplicateKeyPrefix)
	assert.Contains(t, err.Error(), "cache.shared.redis.key_prefix: fails required")
	assert.NotContains(t, err.Error(), "cache.limiter")
}
