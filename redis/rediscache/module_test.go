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
	c := started(t, instance, srv.config("billing"), newRecorder())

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
	c := started(t, instance, srv.config("billing"), newRecorder())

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
	c := started(t, instance, srv.config("billing"), newRecorder())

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
	c := started(t, "memory", cfg, rec)

	require.NoError(t, c.Put(t.Context(), "greeting", "hello", time.Minute))
	assert.Zero(t, rec.builds.Load(), "an unused instance builds no client and checks no section")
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
		fx.Supply(
			cache.Config{Default: "shared"},
			rediscache.Configs{"shared": shared.config("orders"), "limiter": limits.config("orders-limits")},
			newRecorder().provider(),
		),
		rediscache.Module,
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

	err := fx.New(fx.NopLogger,
		cache.Module,
		fx.Supply(
			cache.Config{Default: "memory"},
			rediscache.Configs{
				"shared":  {KeyPrefix: "orders", Client: client},
				"limiter": {KeyPrefix: "orders", Client: client},
				"other":   {KeyPrefix: "billing", Client: client},
			},
			newRecorder().provider(),
		),
		rediscache.Module,
	).Err()

	require.ErrorIs(t, err, rediscache.ErrDuplicateKeyPrefix, "checked though no cache uses either")
	assert.Contains(t, err.Error(), `"orders" in redis.limiter and redis.shared`)
}

func TestMissingPrefixesArentDuplicates(t *testing.T) {
	t.Parallel()

	client := redisclient.Config{Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:6379"}}}
	rec := newRecorder()

	a := fx.New(fx.NopLogger,
		cache.Module,
		fx.Supply(
			cache.Config{Default: "shared"},
			rediscache.Configs{"shared": {Client: client}, "limiter": {Client: client}},
			rec.provider(),
		),
		rediscache.Module,
		fx.Invoke(func(*cache.Cache) {}),
	)
	require.NoError(t, a.Err())

	err := a.Start(t.Context())

	require.Error(t, err)
	require.NotErrorIs(t, err, rediscache.ErrDuplicateKeyPrefix)
	assert.Contains(t, err.Error(), "redis.shared.key_prefix: fails required")
	assert.NotContains(t, err.Error(), "redis.limiter")
}
