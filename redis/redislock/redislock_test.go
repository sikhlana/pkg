package redislock_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/lock"
	"go.saifmahmud.name/pkg/redis/redisclient"
	"go.saifmahmud.name/pkg/redis/redislock"
)

func TestAHungRedisIsntTakenForABusyName(t *testing.T) {
	t.Parallel()

	srv := startServer(t)
	lc := fxtest.NewLifecycle(t)

	l, err := lock.New(lock.Params{
		Lifecycle: lc,
		Connector: redislock.New(redislock.Params{
			Config:   srv.config("hung"),
			Provider: redisclient.NewProvider(redisclient.ProviderParams{}),
		}),
	})
	require.NoError(t, err)

	lc.RequireStart()
	t.Cleanup(func() { lc.RequireStop() })

	pauseWrites(t, srv.raw(t))

	// The wait's deadline ends the store's call while Redis holds it. The one-second TTL bounds the release lock makes
	// for the unknown outcome, which the pause holds too.
	err = l.Lock("nightly", time.Second).Acquire(t.Context(), 300*time.Millisecond)

	require.ErrorIs(t, err, lock.ErrNotAcquired)
	require.ErrorIs(t, err, redislock.ErrNoAnswer, "the error carries Redis's failure, not a bare busy name")
	assert.NotErrorIs(t, err, context.DeadlineExceeded)
}
