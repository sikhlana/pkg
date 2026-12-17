package redislock_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/lock"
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

func TestUnselectedStoreBuildsNoClient(t *testing.T) {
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
	l := started(t, "local", cfg, rec, lock.ProvideLocal())

	ok, err := l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Zero(t, rec.builds.Load(), "an unselected store builds no client and checks no section")
}

func TestTheOnlyStoreIsSelectedWithModeUnset(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	l := started(t, "", srv.config("billing"), newRecorder())

	k := l.Lock("nightly", time.Minute)

	ok, err := k.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	assert.NotEmpty(t, srv.raw(t).Get(t.Context(), "billing:nightly").Val(), "the lease is in Redis")
}

func TestClientRunsAtRedisclientDefaults(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	rec := newRecorder()

	started(t, "redis", srv.config("billing"), rec)

	rec.mu.Lock()
	defer rec.mu.Unlock()

	require.Len(t, rec.specs, 1)
	assert.Equal(t, []string{srv.addr()}, rec.specs[0].Config.Topology.Addrs)
	assert.Zero(t, rec.specs[0].Settings, "the client runs at redisclient's default timeouts and connection lifetimes")
}
