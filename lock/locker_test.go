package lock_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/lock"
)

func TestLockerSecondOwnerRefused(t *testing.T) {
	t.Parallel()

	l := startLocker(t)

	ok, err := l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	ok, err = l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestLockerDifferentNamesIndependent(t *testing.T) {
	t.Parallel()

	l := startLocker(t)

	ok, err := l.Lock("sync:tenant-1", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = l.Lock("sync:tenant-2", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestLockerHeldHandleRefusesAcquire(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)
	k := l.Lock("nightly", time.Minute)

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).Return(true, nil)

	ok, err := k.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	_, err = k.TryAcquire(t.Context())
	require.ErrorIs(t, err, lock.ErrAlreadyHeld)

	require.ErrorIs(t, k.Acquire(t.Context(), time.Second), lock.ErrAlreadyHeld)
	require.ErrorIs(t, k.AcquireRun(t.Context(), time.Second, func(context.Context) error {
		assert.Fail(t, "the function ran")

		return nil
	}), lock.ErrAlreadyHeld)
}

func TestLockerRunOnHeldHandleKeepsOuterHold(t *testing.T) {
	t.Parallel()

	l := startLocker(t)
	k := l.Lock("nightly", time.Minute)

	require.NoError(t, k.Acquire(t.Context(), 0))

	ran, err := k.Run(t.Context(), func(context.Context) error {
		assert.Fail(t, "the function ran")

		return nil
	})
	require.ErrorIs(t, err, lock.ErrAlreadyHeld)
	assert.False(t, ran)

	ok, err := l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.False(t, ok, "the outer hold wasn't released")
}

func TestLockerConcurrentAcquiresOnOneHandle(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)
	k := l.Lock("nightly", time.Minute)
	inStore := make(chan struct{})
	proceed := make(chan struct{})

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).DoAndReturn(
		func(context.Context, string, string, time.Duration) (bool, error) {
			close(inStore)
			<-proceed

			return true, nil
		})

	first := make(chan error, 1)

	go func() {
		_, err := k.TryAcquire(t.Context())

		first <- err
	}()

	<-inStore

	_, err := k.TryAcquire(t.Context())
	require.ErrorIs(t, err, lock.ErrAlreadyHeld)

	close(proceed)
	require.NoError(t, <-first)
}

func TestLockerExpiredHandleAcquiresAgain(t *testing.T) {
	t.Parallel()

	l := startLocker(t)
	k := l.Lock("nightly", shortTTL)

	ok, err := k.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	time.Sleep(2 * shortTTL) // Well past the TTL, so a slow runner still sees it expired.

	ok, err = k.TryAcquire(t.Context())
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestLockerReleasedHandleAcquiresAgain(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)
	k := l.Lock("nightly", time.Minute)

	gomock.InOrder(
		store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).Return(true, nil),
		store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(false, errStore),
		store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).Return(true, nil),
		store.EXPECT().Refresh(gomock.Any(), "nightly", gomock.Any(), time.Minute).Return(false, nil),
		store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).Return(true, nil),
	)

	ok, err := k.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	_, err = k.Release(t.Context())
	require.ErrorIs(t, err, errStore)

	ok, err = k.TryAcquire(t.Context())
	require.NoError(t, err, "a failed release lets the handle acquire again")
	require.True(t, ok)

	ok, err = k.Refresh(t.Context())
	require.NoError(t, err)
	require.False(t, ok)

	ok, err = k.TryAcquire(t.Context())
	require.NoError(t, err, "a lost refresh lets the handle acquire again")
	assert.True(t, ok)
}

func TestLockerOwnersDiffer(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)

	var owners []string

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).Times(2).DoAndReturn(
		func(_ context.Context, _, owner string, _ time.Duration) (bool, error) {
			owners = append(owners, owner)

			return true, nil
		})

	for range 2 {
		_, err := l.Lock("nightly", time.Minute).TryAcquire(t.Context())
		require.NoError(t, err)
	}

	require.Len(t, owners, 2)
	assert.NotEmpty(t, owners[0])
	assert.NotEqual(t, owners[0], owners[1])
}

func TestLockerExpiredLeaseTaken(t *testing.T) {
	t.Parallel()

	l := startLocker(t)

	ok, err := l.Lock("nightly", shortTTL).TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	time.Sleep(2 * shortTTL) // Well past the TTL, so a slow runner still sees it expired.

	ok, err = l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestLockerRefreshKeepsHeldLease(t *testing.T) {
	t.Parallel()

	l := startLocker(t)

	const ttl = 600 * time.Millisecond

	k := l.Lock("nightly", ttl)

	ok, err := k.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	time.Sleep(400 * time.Millisecond)

	ok, err = k.Refresh(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	// Past the first lease's expiry, with 300ms of the refreshed one left for a slow runner.
	time.Sleep(300 * time.Millisecond)

	ok, err = l.Lock("nightly", ttl).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.False(t, ok, "the refresh reset the TTL")
}

func TestLockerRefreshNeverRetakesExpiredLease(t *testing.T) {
	t.Parallel()

	l := startLocker(t)
	k := l.Lock("nightly", shortTTL)

	ok, err := k.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	time.Sleep(2 * shortTTL) // Well past the TTL, so a slow runner still sees it expired.

	ok, err = k.Refresh(t.Context())
	require.NoError(t, err)
	assert.False(t, ok)

	ok, err = l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.True(t, ok, "the name stayed free")
}

func TestLockerStaleReleaseLeavesNewOwner(t *testing.T) {
	t.Parallel()

	l := startLocker(t)
	stale := l.Lock("nightly", shortTTL)

	ok, err := stale.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	time.Sleep(2 * shortTTL) // Well past the TTL, so a slow runner still sees it expired.

	ok, err = l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	ok, err = stale.Release(t.Context())
	require.NoError(t, err)
	assert.False(t, ok)

	ok, err = l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.False(t, ok, "the new owner still holds the name")
}

func TestLockerReleaseFreesOwnLease(t *testing.T) {
	t.Parallel()

	l := startLocker(t)
	k := l.Lock("nightly", time.Minute)

	require.NoError(t, k.Acquire(t.Context(), 0))

	ok, err := k.Release(t.Context())
	require.NoError(t, err)
	require.True(t, ok)

	ok, err = l.Lock("nightly", time.Minute).TryAcquire(t.Context())
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestLockerStoreErrorNeverAcquired(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)
	k := l.Lock("nightly", time.Minute)

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).Return(true, errStore).Times(4)
	store.EXPECT().Refresh(gomock.Any(), "nightly", gomock.Any(), time.Minute).Return(true, errStore)
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(true, errStore).Times(5)

	ok, err := k.TryAcquire(t.Context())
	require.ErrorIs(t, err, errStore)
	assert.False(t, ok)

	require.ErrorIs(t, k.Acquire(t.Context(), time.Second), errStore)

	ran, err := k.Run(t.Context(), func(context.Context) error {
		assert.Fail(t, "the function ran")

		return nil
	})
	require.ErrorIs(t, err, errStore)
	assert.False(t, ran)

	ok, err = k.Refresh(t.Context())
	require.ErrorIs(t, err, errStore)
	assert.False(t, ok)

	ok, err = k.Release(t.Context())
	require.ErrorIs(t, err, errStore)
	assert.False(t, ok)

	require.ErrorIs(t, k.AcquireRun(t.Context(), time.Second, func(context.Context) error {
		assert.Fail(t, "the function ran")

		return nil
	}), errStore)
}

func TestLockerInvalidNames(t *testing.T) {
	t.Parallel()

	l, _ := startMock(t)

	for _, name := range []string{"", "nightly job", "a/b", "ä", strings.Repeat("a", 201)} {
		k := l.Lock(name, time.Minute)

		_, err := k.TryAcquire(t.Context())
		require.ErrorIs(t, err, lock.ErrInvalidLockName, name)

		require.ErrorIs(t, k.Acquire(t.Context(), time.Second), lock.ErrInvalidLockName, name)

		_, err = k.Refresh(t.Context())
		require.ErrorIs(t, err, lock.ErrInvalidLockName, name)

		_, err = k.Release(t.Context())
		require.ErrorIs(t, err, lock.ErrInvalidLockName, name)

		_, err = k.Run(t.Context(), func(context.Context) error { return nil })
		require.ErrorIs(t, err, lock.ErrInvalidLockName, name)

		require.ErrorIs(t, k.AcquireRun(t.Context(), time.Second, func(context.Context) error { return nil }),
			lock.ErrInvalidLockName, name)
	}
}

func TestLockerValidNames(t *testing.T) {
	t.Parallel()

	l := startLocker(t)

	for _, name := range []string{"sync:tenant-42", "a.b_c-D9", "::", strings.Repeat("a", 200)} {
		ok, err := l.Lock(name, time.Minute).TryAcquire(t.Context())
		require.NoError(t, err, name)
		assert.True(t, ok, name)
	}
}

func TestLockerInvalidTTL(t *testing.T) {
	t.Parallel()

	l, _ := startMock(t)

	_, err := l.Lock("nightly", 0).TryAcquire(t.Context())
	require.ErrorIs(t, err, lock.ErrInvalidTTL)

	ran, err := l.Lock("nightly", 2*time.Nanosecond).Run(t.Context(), func(context.Context) error {
		assert.Fail(t, "the function ran")

		return nil
	})
	require.ErrorIs(t, err, lock.ErrInvalidTTL)
	assert.False(t, ran)

	_, err = l.Lock("nightly", time.Millisecond-1).Refresh(t.Context())
	require.ErrorIs(t, err, lock.ErrInvalidTTL)

	_, err = l.Lock("nightly", -time.Second).Release(t.Context())
	require.ErrorIs(t, err, lock.ErrInvalidTTL)
}

func TestLockerUnreachableStoreFailsStart(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)

	conn.EXPECT().Open(gomock.Any()).Return(nil, errStore)

	lc := fxtest.NewLifecycle(t)

	_, err := lock.New(lock.Params{Lifecycle: lc, Connector: conn})
	require.NoError(t, err)

	require.ErrorIs(t, lc.Start(t.Context()), errStore)
}

func TestLockerClosesStoreAtStop(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)
	store := NewMockStore(ctrl)

	conn.EXPECT().Open(gomock.Any()).Return(store, nil)
	store.EXPECT().Close(gomock.Any()).Return(errStore)

	lc := fxtest.NewLifecycle(t)

	_, err := lock.New(lock.Params{Lifecycle: lc, Connector: conn})
	require.NoError(t, err)

	require.NoError(t, lc.Start(t.Context()))
	require.ErrorIs(t, lc.Stop(t.Context()), errStore)
}

func TestLockerRefusesOutsideStartedApp(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	conn := NewMockConnector(ctrl)
	store := NewMockStore(ctrl)

	conn.EXPECT().Open(gomock.Any()).Return(store, nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)

	lc := fxtest.NewLifecycle(t)

	l, err := lock.New(lock.Params{Lifecycle: lc, Connector: conn})
	require.NoError(t, err)

	k := l.Lock("nightly", time.Minute)

	_, err = k.TryAcquire(t.Context())
	require.ErrorIs(t, err, lock.ErrNotStarted, "before start")

	lc.RequireStart()
	lc.RequireStop()

	_, err = k.TryAcquire(t.Context())
	require.ErrorIs(t, err, lock.ErrNotStarted, "after stop")

	_, err = k.Run(t.Context(), func(context.Context) error { return nil })
	require.ErrorIs(t, err, lock.ErrNotStarted, "after stop")

	_, err = k.Release(t.Context())
	require.ErrorIs(t, err, lock.ErrNotStarted, "after stop")
}

func TestLockerWaiterAcquiresOnceReleased(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("waits over a second for a release")
	}

	l := startLocker(t)
	holder := l.Lock("nightly", time.Minute)

	require.NoError(t, holder.Acquire(t.Context(), 0))

	time.AfterFunc(time.Second, func() {
		_, err := holder.Release(t.Context())
		assert.NoError(t, err)
	})

	start := time.Now()

	require.NoError(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 5*time.Second))
	assert.Less(t, time.Since(start), 2*time.Second)
}

func TestLockerWaitRunsOut(t *testing.T) {
	t.Parallel()

	l := startLocker(t)

	require.NoError(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 0))

	start := time.Now()

	require.ErrorIs(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 300*time.Millisecond), lock.ErrNotAcquired)

	elapsed := time.Since(start)

	assert.GreaterOrEqual(t, elapsed, 300*time.Millisecond)
	assert.Less(t, elapsed, time.Second, "the wait never sleeps past its deadline")
}

func TestLockerWaitEndsWithContext(t *testing.T) {
	t.Parallel()

	l := startLocker(t)

	require.NoError(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 0))

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	require.ErrorIs(t, l.Lock("nightly", time.Minute).Acquire(ctx, 5*time.Second), context.DeadlineExceeded)
}

func TestLockerWaitBacksOff(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)
	polls := 0

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).AnyTimes().DoAndReturn(
		func(context.Context, string, string, time.Duration) (bool, error) {
			polls++

			return false, nil
		})

	require.ErrorIs(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 600*time.Millisecond), lock.ErrNotAcquired)

	// Polls at about 0, 50, 150, 350 and 600ms: a fixed 50ms interval would poll a dozen times.
	assert.GreaterOrEqual(t, polls, 4)
	assert.LessOrEqual(t, polls, 7)
}

func TestLockerWaitBoundsStoreCall(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).DoAndReturn(
		func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
			<-ctx.Done()

			return false, ctx.Err()
		})
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(false, nil)

	start := time.Now()

	require.ErrorIs(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 100*time.Millisecond), lock.ErrNotAcquired)
	assert.Less(t, time.Since(start), time.Second, "the wait bounds a store call blocked until its context ends")
}

func TestLockerTimedOutAcquireReleasesWhatItTook(t *testing.T) {
	t.Parallel()

	st := &ghostStore{}
	l := startOn(t, st)

	require.ErrorIs(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 100*time.Millisecond), lock.ErrNotAcquired)
	assert.Zero(t, st.Leases(), "the name the store took as the wait ended was released")

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	ok, err := l.Lock("nightly", time.Minute).TryAcquire(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.False(t, ok)
	assert.Zero(t, st.Leases(), "the name the store took as the context ended was released")
}

// netTimeout is the error a network client such as go-redis returns when its context's deadline became a socket
// deadline: not the context's error, but an i/o timeout.
func netTimeout() error {
	return fmt.Errorf("read tcp: %w", &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded})
}

func TestLockerWaitEndingWithStoresOwnError(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).Times(2).DoAndReturn(
		func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
			<-ctx.Done()

			return false, netTimeout()
		})
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Times(2).Return(false, nil)

	require.ErrorIs(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 100*time.Millisecond), lock.ErrNotAcquired,
		"the wait ended, whatever error the store reported for it")

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	_, err := l.Lock("nightly", time.Minute).TryAcquire(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded, "the caller's context ended, whatever error the store reported")
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)
}

func TestLockerReleaseAfterCancelIsBounded(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("waits out the 5s release bound")
	}

	l, store := startMock(t)

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Hour).DoAndReturn(
		func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
			<-ctx.Done()

			return false, ctx.Err()
		})
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).DoAndReturn(
		func(ctx context.Context, _, _ string) (bool, error) {
			<-ctx.Done()

			return false, ctx.Err()
		})

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()

	_, err := l.Lock("nightly", time.Hour).TryAcquire(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	elapsed := time.Since(start)

	assert.GreaterOrEqual(t, elapsed, 5*time.Second)
	assert.Less(t, elapsed, 6*time.Second, "the release is bounded by 5s, not the hour's TTL")
}

func TestLockerWaitEndingKeepsStoresError(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).DoAndReturn(
		func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
			<-ctx.Done()

			return false, errStore
		})
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(false, nil)

	err := l.Lock("nightly", time.Minute).Acquire(t.Context(), 100*time.Millisecond)
	require.ErrorIs(t, err, lock.ErrNotAcquired)
	require.ErrorIs(t, err, errStore, "a hung store's error isn't taken for a busy name")
}

func TestLockerWaitSendsNoCallAtItsDeadline(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).MinTimes(1).DoAndReturn(
		func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
			deadline, ok := ctx.Deadline()
			assert.True(t, ok)
			assert.Positive(t, time.Until(deadline), "no call is sent once the wait has run out")

			return false, nil
		})

	require.ErrorIs(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 120*time.Millisecond), lock.ErrNotAcquired)
}

func TestLockerBackoffNeverOverMaxDelay(t *testing.T) {
	t.Parallel()

	for range 1000 {
		require.LessOrEqual(t, lock.Jittered(time.Second), time.Second, "the backoff tops out at 1s, jitter included")
	}
}
