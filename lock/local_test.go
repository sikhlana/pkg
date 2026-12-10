package lock_test

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/lock"
)

// shortTTL is a lease short enough for a test to wait out.
const shortTTL = 50 * time.Millisecond

func TestLocalAcquiresFreeName(t *testing.T) {
	t.Parallel()

	var l lock.Local

	ok, err := l.Acquire(t.Context(), "job", "a", time.Minute)

	require.NoError(t, err)
	assert.True(t, ok)
}

func TestLocalSameOwnerReacquires(t *testing.T) {
	t.Parallel()

	var l lock.Local

	const ttl = 600 * time.Millisecond

	ok, err := l.Acquire(t.Context(), "job", "a", ttl)
	require.NoError(t, err)
	require.True(t, ok)

	time.Sleep(400 * time.Millisecond)

	ok, err = l.Acquire(t.Context(), "job", "a", ttl)
	require.NoError(t, err)
	require.True(t, ok)

	// Past the first lease's expiry, with 300ms of the reset one left for a slow runner.
	time.Sleep(300 * time.Millisecond)

	ok, err = l.Acquire(t.Context(), "job", "b", ttl)
	require.NoError(t, err)
	assert.False(t, ok, "re-acquiring reset the TTL")
}

func TestLocalHeldNameRefused(t *testing.T) {
	t.Parallel()

	var l lock.Local

	ok, err := l.Acquire(t.Context(), "job", "a", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)

	ok, err = l.Acquire(t.Context(), "job", "b", time.Minute)
	require.NoError(t, err)
	assert.False(t, ok)

	ok, err = l.Acquire(t.Context(), "other", "b", time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "names are independent")
}

func TestLocalExpiredLeaseTaken(t *testing.T) {
	t.Parallel()

	var l lock.Local

	ok, err := l.Acquire(t.Context(), "job", "a", shortTTL)
	require.NoError(t, err)
	require.True(t, ok)

	time.Sleep(2 * shortTTL) // Well past the TTL, so a slow runner still sees it expired.

	ok, err = l.Acquire(t.Context(), "job", "b", time.Minute)
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestLocalRefreshAndReleaseCheckOwner(t *testing.T) {
	t.Parallel()

	var l lock.Local

	ok, err := l.Acquire(t.Context(), "job", "a", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)

	ok, err = l.Refresh(t.Context(), "job", "b", time.Minute)
	require.NoError(t, err)
	assert.False(t, ok)

	ok, err = l.Release(t.Context(), "job", "b")
	require.NoError(t, err)
	assert.False(t, ok)

	ok, err = l.Refresh(t.Context(), "job", "a", time.Minute)
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = l.Release(t.Context(), "job", "a")
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = l.Acquire(t.Context(), "job", "b", time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "a released name is free")
}

func TestLocalRefreshNeverRetakesExpiredLease(t *testing.T) {
	t.Parallel()

	var l lock.Local

	ok, err := l.Acquire(t.Context(), "job", "a", shortTTL)
	require.NoError(t, err)
	require.True(t, ok)

	time.Sleep(2 * shortTTL) // Well past the TTL, so a slow runner still sees it expired.

	ok, err = l.Refresh(t.Context(), "job", "a", time.Minute)
	require.NoError(t, err)
	assert.False(t, ok)

	ok, err = l.Acquire(t.Context(), "job", "b", time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "the name stayed free")
}

func TestLocalStaleReleaseLeavesNewOwner(t *testing.T) {
	t.Parallel()

	var l lock.Local

	ok, err := l.Acquire(t.Context(), "job", "a", shortTTL)
	require.NoError(t, err)
	require.True(t, ok)

	time.Sleep(2 * shortTTL) // Well past the TTL, so a slow runner still sees it expired.

	ok, err = l.Acquire(t.Context(), "job", "b", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)

	ok, err = l.Release(t.Context(), "job", "a")
	require.NoError(t, err)
	assert.False(t, ok)

	ok, err = l.Acquire(t.Context(), "job", "c", time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "the new owner still holds the name")
}

func TestLocalAcquireClearsExpiredNames(t *testing.T) {
	t.Parallel()

	var l lock.Local

	for _, name := range []string{"tenant-1", "tenant-2", "tenant-3"} {
		ok, err := l.Acquire(t.Context(), name, "a", shortTTL)
		require.NoError(t, err)
		require.True(t, ok)
	}

	ok, err := l.Acquire(t.Context(), "probe", "a", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)

	// An expired name is cleared once its roughly one-second timer slot has passed, by a later acquire, even one
	// that's refused and so writes nothing.
	require.Eventually(t, func() bool {
		taken, aerr := l.Acquire(t.Context(), "probe", "b", time.Minute)

		return aerr == nil && !taken && l.Leases() == 1
	}, 3*time.Second, 50*time.Millisecond)
}

func TestLocalNonPositiveTTLExpiresAtOnce(t *testing.T) {
	t.Parallel()

	for _, ttl := range []time.Duration{0, -time.Second} {
		t.Run(ttl.String(), func(t *testing.T) {
			t.Parallel()

			var l lock.Local

			ok, err := l.Acquire(t.Context(), "job", "a", ttl)
			require.NoError(t, err)
			require.True(t, ok)

			ok, err = l.Acquire(t.Context(), "job", "b", time.Minute)
			require.NoError(t, err)
			require.True(t, ok, "a lease acquired with a non-positive TTL is expired at once")

			ok, err = l.Refresh(t.Context(), "job", "b", ttl)
			require.NoError(t, err)
			require.True(t, ok)

			ok, err = l.Acquire(t.Context(), "job", "c", time.Minute)
			require.NoError(t, err)
			assert.True(t, ok, "a lease refreshed with a non-positive TTL is expired at once")
		})
	}
}

//nolint:paralleltest // Counts the process's goroutines, which parallel tests would disturb.
func TestLocalLeavesNoGoroutine(t *testing.T) {
	baseline := runtime.NumGoroutine()

	var l lock.Local

	ok, err := l.Acquire(t.Context(), "job", "a", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)

	// Eventually checks the condition in a goroutine of its own, so that one is allowed for.
	assert.Eventually(t, func() bool { return runtime.NumGoroutine() <= baseline+1 }, time.Second, 10*time.Millisecond,
		"a Local in use keeps no goroutine running")

	runtime.KeepAlive(&l)
}

func TestLocalLeasesOutliveClose(t *testing.T) {
	t.Parallel()

	var l lock.Local

	ok, err := l.Acquire(t.Context(), "job", "a", 300*time.Millisecond)
	require.NoError(t, err)
	require.True(t, ok)

	require.NoError(t, l.Close(t.Context()))

	store, err := l.Open(t.Context())
	require.NoError(t, err)

	ok, err = store.Acquire(t.Context(), "job", "b", time.Minute)
	require.NoError(t, err)
	assert.False(t, ok, "a lease taken before Close still excludes")

	time.Sleep(400 * time.Millisecond) // Past the lease's TTL, with room for a slow runner.

	ok, err = store.Acquire(t.Context(), "job", "b", time.Minute)
	require.NoError(t, err)
	assert.True(t, ok, "a lease taken before Close still expires")
}

func TestLocalCancelledContext(t *testing.T) {
	t.Parallel()

	var l lock.Local

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := l.Acquire(ctx, "job", "a", time.Minute)
	require.ErrorIs(t, err, context.Canceled)

	_, err = l.Refresh(ctx, "job", "a", time.Minute)
	require.ErrorIs(t, err, context.Canceled)

	_, err = l.Release(ctx, "job", "a")
	require.ErrorIs(t, err, context.Canceled)
}

func TestLocalModeExcludesWithinProcess(t *testing.T) {
	t.Parallel()

	var locker *lock.Locker

	app := fxtest.New(t, lock.Module, fx.Supply(lock.Config{Mode: "local"}), fx.Populate(&locker))

	app.RequireStart()
	defer app.RequireStop()

	ok, err := locker.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = locker.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestLocalJudgesExpiryAfterWaitingForItsLock(t *testing.T) {
	t.Parallel()

	var l lock.Local

	ok, err := l.Acquire(t.Context(), "job", "a", shortTTL)
	require.NoError(t, err)
	require.True(t, ok)

	unblock := l.Block(t, "job")
	refreshed := make(chan bool, 1)

	go func() {
		taken, rerr := l.Refresh(t.Context(), "job", "a", time.Minute)
		assert.NoError(t, rerr)

		refreshed <- taken
	}()

	time.Sleep(shortTTL + 50*time.Millisecond)
	unblock()

	assert.False(t, <-refreshed, "the lease expired while the refresh waited, so it isn't taken back")
}
