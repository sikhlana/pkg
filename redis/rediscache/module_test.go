package rediscache_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/redis/rediscache"
	"go.saifmahmud.name/pkg/redis/redisclient"
)

func TestSelectingRedisKeepsValuesInRedis(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	c := started(t, "redis", srv.config("billing"), newRecorder())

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
	c := started(t, "redis", srv.config("billing"), newRecorder())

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
	c := started(t, "redis", srv.config("billing"), newRecorder())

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

func TestUnselectedConnectorBuildsNoClient(t *testing.T) {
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
	assert.Zero(t, rec.builds.Load(), "an unselected connector builds no client and checks no section")
}
