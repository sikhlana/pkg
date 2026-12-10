package redislock_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/redis/redisclient"
	"go.saifmahmud.name/pkg/redis/redislock"
)

func TestSelectingRedisStoresLocksInRedis(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	l := started(t, "redis", srv.config("billing"), newRecorder())

	k := l.Lock("nightly", time.Minute)

	ok, err := k.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	raw := srv.raw(t)

	assert.NotEmpty(t, raw.Get(t.Context(), "billing:nightly").Val(), "the lease is a Redis key under the prefix")

	ok, err = k.Release(t.Context())
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Zero(t, raw.Exists(t.Context(), "billing:nightly").Val())
}

func TestUnselectedConnectorBuildsNoClient(t *testing.T) {
	t.Parallel()

	rec := newRecorder()

	// A password file that doesn't exist fails any build of the client, so start succeeding proves nothing read it.
	cfg := redislock.Config{
		KeyPrefix: "billing",
		Client: redisclient.Config{
			Topology: redisclient.Topology{Addrs: []string{"127.0.0.1:6379"}},
			Password: missingFile(t),
		},
	}
	l := started(t, "local", cfg, rec)

	ok, err := l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Zero(t, rec.builds.Load(), "an unselected connector builds no client and checks no section")
}
