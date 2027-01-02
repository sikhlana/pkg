package lock_test

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/lock"
)

// errJob is the failure tests make a run's function return.
var errJob = errors.New("job failed")

// takingStore is a Local whose Acquire takes the name and then reports a failure, as a store whose reply is lost
// after it applied the acquire.
type takingStore struct {
	lock.Local
}

// Acquire takes the name, then fails.
func (s *takingStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if _, err := s.Local.Acquire(ctx, name, owner, ttl); err != nil {
		return false, err
	}

	return false, errStore
}

// ghostStore is a Local whose Acquire takes the name, then replies only once its context ends, as a store whose reply
// is lost after it applied the acquire.
type ghostStore struct {
	lock.Local
}

// Acquire takes the name, then fails once ctx ends.
func (s *ghostStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if _, err := s.Local.Acquire(ctx, name, owner, ttl); err != nil {
		return false, err
	}

	<-ctx.Done()

	return false, ctx.Err()
}

// blipStore is a Local whose first Refresh fails.
type blipStore struct {
	lock.Local

	refreshes atomic.Int32
}

// Refresh fails the first time, and refreshes on the Local after that.
func (s *blipStore) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	if s.refreshes.Add(1) == 1 {
		return false, errStore
	}

	return s.Local.Refresh(ctx, name, owner, ttl)
}

// hungOnceStore is a Local whose first Refresh gets no answer until its context ends, as one sent down a connection that
// died without closing, and which notes when each was sent.
type hungOnceStore struct {
	lock.Local

	sent []time.Time
}

// Refresh waits for ctx to end the first time, and refreshes on the Local after that.
func (s *hungOnceStore) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	s.sent = append(s.sent, time.Now())

	if len(s.sent) == 1 {
		<-ctx.Done()

		return false, ctx.Err()
	}

	return s.Local.Refresh(ctx, name, owner, ttl)
}

// slowRefreshStore is a Local whose refresh replies take delay, unless the refresh's context ends first.
type slowRefreshStore struct {
	lock.Local

	delay time.Duration
}

// Refresh refreshes on the Local, then waits out the delay.
func (s *slowRefreshStore) Refresh(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	ok, err := s.Local.Refresh(ctx, name, owner, ttl)

	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-time.After(s.delay):
		return ok, err
	}
}

// slowStore is a Local whose acquire replies arrive late, after the Local applied them.
type slowStore struct {
	lock.Local

	delay time.Duration
}

// Acquire acquires on the Local, then waits out the delay.
func (s *slowStore) Acquire(ctx context.Context, name, owner string, ttl time.Duration) (bool, error) {
	ok, err := s.Local.Acquire(ctx, name, owner, ttl)

	time.Sleep(s.delay)

	return ok, err
}

// free reports whether a fresh handle can take the lock nightly on l, releasing it again.
func free(t *testing.T, l *lock.Locker) bool {
	t.Helper()

	k := l.Lock("nightly", time.Minute)

	ok, err := k.TryAcquire(t.Context())
	require.NoError(t, err)

	if ok {
		_, err = k.Release(t.Context())
		require.NoError(t, err)
	}

	return ok
}

func TestRunReleasesAfterFunctionReturns(t *testing.T) {
	t.Parallel()

	l := startLocker(t)

	ran, err := l.Lock("nightly", time.Minute).Run(t.Context(), func(context.Context) error {
		assert.False(t, free(t, l), "the lock is held while the function runs")

		return errJob
	})

	require.ErrorIs(t, err, errJob)
	assert.True(t, ran)
	assert.True(t, free(t, l))
}

func TestRunReleasesAfterPanic(t *testing.T) {
	t.Parallel()

	l := startLocker(t)

	assert.PanicsWithValue(t, "boom", func() {
		_, _ = l.Lock("nightly", time.Minute).Run(t.Context(), func(context.Context) error {
			panic("boom")
		})
	})

	assert.True(t, free(t, l))
}

func TestRunSkipsHeldName(t *testing.T) {
	t.Parallel()

	l := startLocker(t)

	require.NoError(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 0))

	ran, err := l.Lock("nightly", time.Minute).Run(t.Context(), func(context.Context) error {
		assert.Fail(t, "the function ran")

		return nil
	})

	require.NoError(t, err)
	assert.False(t, ran)
}

func TestAcquireRunWaitsForName(t *testing.T) {
	t.Parallel()

	l := startLocker(t)
	holder := l.Lock("nightly", time.Minute)

	require.NoError(t, holder.Acquire(t.Context(), 0))

	time.AfterFunc(100*time.Millisecond, func() {
		_, err := holder.Release(t.Context())
		assert.NoError(t, err)
	})

	called := false

	require.NoError(t, l.Lock("nightly", time.Minute).AcquireRun(t.Context(), 5*time.Second,
		func(context.Context) error {
			called = true

			return nil
		}))
	assert.True(t, called)
	assert.True(t, free(t, l))

	require.NoError(t, l.Lock("nightly", time.Minute).Acquire(t.Context(), 0))
	require.ErrorIs(t, l.Lock("nightly", time.Minute).AcquireRun(t.Context(), 100*time.Millisecond,
		func(context.Context) error {
			assert.Fail(t, "the function ran")

			return nil
		}), lock.ErrNotAcquired)
}

func TestRunKeepsLongFunctionsLock(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		l := startLocker(t)

		const ttl = 150 * time.Millisecond

		ran, err := l.Lock("nightly", ttl).Run(t.Context(), func(ctx context.Context) error {
			for end := time.Now().Add(3 * ttl); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				ok, err := l.Lock("nightly", ttl).TryAcquire(t.Context())
				require.NoError(t, err)
				require.False(t, ok, "another owner took the name while the function ran")
			}

			return ctx.Err()
		})

		require.NoError(t, err)
		assert.True(t, ran)
		assert.True(t, free(t, l))
	})
}

func TestRunCancelsFunctionWhenLeaseLost(t *testing.T) {
	t.Parallel()

	var out logs

	store := mockStore(t)
	l := startWith(t, lock.Params{Store: store, Logger: out.logger()})

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), 300*time.Millisecond).Return(true, nil)
	store.EXPECT().Refresh(gomock.Any(), "nightly", gomock.Any(), 300*time.Millisecond).Return(false, nil)
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(false, nil)

	ran, err := l.Lock("nightly", 300*time.Millisecond).Run(t.Context(), func(ctx context.Context) error {
		<-ctx.Done()

		require.ErrorIs(t, context.Cause(ctx), lock.ErrLeaseLost)

		return ctx.Err()
	})

	require.ErrorIs(t, err, lock.ErrLeaseLost)
	require.ErrorIs(t, err, context.Canceled)
	assert.True(t, ran)
	assert.Contains(t, out.String(), `level=WARN msg="lock lease lost" lock=nightly`)
}

// cancelledAfter runs a function under a lock with a TTL of three seconds on a store whose refreshes refresh does,
// returning how long after the store acquired the lock the function's context was cancelled, and the run's error. Call
// it in a synctest bubble, where that time is exact.
func cancelledAfter(
	t *testing.T,
	refresh func(ctx context.Context, name, owner string, ttl time.Duration) (bool, error),
) (time.Duration, error) {
	t.Helper()

	const ttl = 3 * time.Second

	store := mockStore(t)
	l := startOn(t, store)

	var acquired time.Time

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), ttl).DoAndReturn(
		func(context.Context, string, string, time.Duration) (bool, error) {
			acquired = time.Now()

			return true, nil
		})
	store.EXPECT().Refresh(gomock.Any(), "nightly", gomock.Any(), ttl).AnyTimes().DoAndReturn(refresh)
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(false, nil)

	var cancelled time.Duration

	_, err := l.Lock("nightly", ttl).Run(t.Context(), func(ctx context.Context) error {
		<-ctx.Done()

		cancelled = time.Since(acquired)

		require.ErrorIs(t, context.Cause(ctx), lock.ErrLeaseLost)

		return nil
	})

	return cancelled, err
}

func TestRunFailingRefreshesCancelBeforeLeaseEnds(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		cancelled, err := cancelledAfter(t, func(context.Context, string, string, time.Duration) (bool, error) {
			return false, errStore
		})

		require.ErrorIs(t, err, lock.ErrLeaseLost)
		assert.Equal(t, 2*time.Second, cancelled, "a third of the TTL before the lease ends")
	})
}

func TestRunHangingRefreshDoesNotDelayCancel(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var bounded atomic.Bool

		cancelled, err := cancelledAfter(t, func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
			_, ok := ctx.Deadline()
			bounded.Store(ok)

			<-ctx.Done()

			return false, ctx.Err()
		})

		require.ErrorIs(t, err, lock.ErrLeaseLost)
		assert.Equal(t, 2*time.Second, cancelled, "a third of the TTL before the lease ends")
		assert.True(t, bounded.Load(), "each refresh runs on a context with a deadline of its own")
	})
}

func TestRunRetriesAHungRefreshAtOnce(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		const ttl = time.Minute

		store := &hungOnceStore{}
		l := startOn(t, store)
		began := time.Now()

		ran, err := l.Lock("nightly", ttl).Run(t.Context(), func(ctx context.Context) error {
			time.Sleep(3 * ttl)

			return ctx.Err()
		})

		require.NoError(t, err, "one refresh that gets no answer doesn't lose a lease the store still holds")
		assert.True(t, ran)
		require.GreaterOrEqual(t, len(store.sent), 3)
		assert.Equal(t, 20*time.Second, store.sent[0].Sub(began), "a third of the TTL after the acquire")
		assert.Equal(t, 30*time.Second, store.sent[1].Sub(began), "as soon as the first is given up on")
		assert.Equal(t, 50*time.Second, store.sent[2].Sub(began), "a third of the TTL after the one that succeeded")
	})
}

func TestRunWaitsASixthOfTheTTLForARefresh(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		delay time.Duration
		lost  bool
	}{
		"a reply just within it": {delay: 499 * time.Millisecond},
		"a reply just past it":   {delay: 501 * time.Millisecond, lost: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				const ttl = 3 * time.Second

				l := startOn(t, &slowRefreshStore{delay: tc.delay})

				_, err := l.Lock("nightly", ttl).Run(t.Context(), func(ctx context.Context) error {
					select {
					case <-ctx.Done():
					case <-time.After(3 * ttl):
					}

					return nil
				})

				if tc.lost {
					require.ErrorIs(t, err, lock.ErrLeaseLost)
				} else {
					require.NoError(t, err)
				}
			})
		})
	}
}

func TestRunReleasesAfterCallerCancelled(t *testing.T) {
	t.Parallel()

	l := startLocker(t)
	ctx, cancel := context.WithCancel(t.Context())

	ran, err := l.Lock("nightly", time.Minute).Run(ctx, func(ctx context.Context) error {
		cancel()

		return ctx.Err()
	})

	require.ErrorIs(t, err, context.Canceled)
	assert.True(t, ran)
	assert.True(t, free(t, l))
}

func TestRunJoinsAndLogsFailedRelease(t *testing.T) {
	t.Parallel()

	var out logs

	store := mockStore(t)
	l := startWith(t, lock.Params{Store: store, Logger: out.logger()})

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).Return(true, nil)
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).DoAndReturn(
		func(ctx context.Context, _, _ string) (bool, error) {
			deadline, ok := ctx.Deadline()

			assert.True(t, ok, "the release is bounded")
			assert.WithinDuration(t, time.Now().Add(5*time.Second), deadline, time.Second,
				"bounded by 5s, the TTL being longer")

			return false, errStore
		})

	ran, err := l.Lock("nightly", time.Minute).Run(t.Context(), func(context.Context) error {
		return errJob
	})

	require.ErrorIs(t, err, errJob)
	require.ErrorIs(t, err, errStore)
	assert.True(t, ran)
	assert.Contains(t, out.String(), `level=WARN msg="releasing lock" lock=nightly`)
}

func TestRunReleasesAfterFailedAcquire(t *testing.T) {
	t.Parallel()

	st := &takingStore{}
	l := startOn(t, st)

	ran, err := l.Lock("nightly", time.Minute).Run(t.Context(), func(context.Context) error {
		assert.Fail(t, "the function ran")

		return nil
	})

	require.ErrorIs(t, err, errStore)
	assert.False(t, ran)
	assert.Zero(t, st.Leases(), "the name the store took was released")

	err = l.Lock("nightly", time.Minute).AcquireRun(t.Context(), time.Second, func(context.Context) error {
		assert.Fail(t, "the function ran")

		return nil
	})

	require.ErrorIs(t, err, errStore)
	assert.Zero(t, st.Leases(), "the name the store took was released")
}

func TestRunReleasesAfterGoexit(t *testing.T) {
	t.Parallel()

	st := &lock.Local{}
	l := startOn(t, st)
	done := make(chan struct{})

	go func() {
		defer close(done)

		_, _ = l.Lock("nightly", 150*time.Millisecond).Run(t.Context(), func(context.Context) error {
			runtime.Goexit()

			return nil
		})
	}()

	<-done

	assert.Zero(t, st.Leases(), "the lease was released when the function's goroutine exited")
	assert.True(t, free(t, l))
}

func TestRunKeepsHandleClaimedUntilRelease(t *testing.T) {
	t.Parallel()

	store := mockStore(t)
	l := startOn(t, store)
	k := l.Lock("nightly", 300*time.Millisecond)

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), 300*time.Millisecond).Return(true, nil)
	store.EXPECT().Refresh(gomock.Any(), "nightly", gomock.Any(), 300*time.Millisecond).Return(false, nil)
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(false, nil)

	ran, err := k.Run(t.Context(), func(ctx context.Context) error {
		<-ctx.Done()

		_, err := k.TryAcquire(t.Context())
		require.ErrorIs(t, err, lock.ErrAlreadyHeld, "the refused refresh cleared the expiry, not the claim")
		require.ErrorIs(t, k.Acquire(t.Context(), time.Second), lock.ErrAlreadyHeld)

		return nil
	})

	require.ErrorIs(t, err, lock.ErrLeaseLost)
	assert.True(t, ran)
}

func TestRunEndedContextReachesNoStore(t *testing.T) {
	t.Parallel()

	l, _ := startMock(t)
	ctx, cancel := context.WithCancel(t.Context())

	cancel()

	ran, err := l.Lock("nightly", time.Minute).Run(ctx, func(context.Context) error {
		assert.Fail(t, "the function ran")

		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, ran)

	require.ErrorIs(t, l.Lock("nightly", time.Minute).AcquireRun(ctx, time.Second, func(context.Context) error {
		assert.Fail(t, "the function ran")

		return nil
	}), context.Canceled)

	_, err = l.Lock("nightly", time.Minute).TryAcquire(ctx)
	require.ErrorIs(t, err, context.Canceled)
}

func TestRunCancelledDuringAcquireReleases(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)
	ctx, cancel := context.WithCancel(t.Context())

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).DoAndReturn(
		func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
			cancel()

			return false, ctx.Err()
		})
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(true, nil)

	ran, err := l.Lock("nightly", time.Minute).Run(ctx, func(context.Context) error {
		assert.Fail(t, "the function ran")

		return nil
	})

	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, ran)
}

func TestAcquireRunWaitBoundsStoreCall(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), time.Minute).DoAndReturn(
		func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
			<-ctx.Done()

			return false, ctx.Err()
		})
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(false, nil)

	start := time.Now()

	require.ErrorIs(t, l.Lock("nightly", time.Minute).AcquireRun(t.Context(), 100*time.Millisecond,
		func(context.Context) error {
			assert.Fail(t, "the function ran")

			return nil
		}), lock.ErrNotAcquired)
	assert.Less(t, time.Since(start), time.Second)
}

func TestRunSlowAcquireReplyKeepsLease(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		l := startOn(t, &slowStore{delay: 120 * time.Millisecond})

		ran, err := l.Lock("nightly", 300*time.Millisecond).Run(t.Context(), func(context.Context) error {
			time.Sleep(400 * time.Millisecond)

			return nil
		})

		require.NoError(t, err)
		assert.True(t, ran)
	})
}

func TestRunRetriesFailedRefreshBeforeDeadline(t *testing.T) {
	t.Parallel()

	st := &blipStore{}
	l := startOn(t, st)

	ran, err := l.Lock("nightly", 600*time.Millisecond).Run(t.Context(), func(context.Context) error {
		time.Sleep(900 * time.Millisecond)

		return nil
	})

	require.NoError(t, err, "one failed refresh followed by a healthy store keeps the lease")
	assert.True(t, ran)
	assert.GreaterOrEqual(t, st.refreshes.Load(), int32(2))
}

// slowHandler is a log handler that takes a while to write a record, and keeps the messages it wrote.
type slowHandler struct {
	written chan string
}

// Enabled reports true.
func (*slowHandler) Enabled(context.Context, slog.Level) bool {
	return true
}

// Handle waits, then keeps the record's message.
func (h *slowHandler) Handle(_ context.Context, r slog.Record) error {
	time.Sleep(100 * time.Millisecond)

	h.written <- r.Message

	return nil
}

// WithAttrs returns h.
func (h *slowHandler) WithAttrs([]slog.Attr) slog.Handler {
	return h
}

// WithGroup returns h.
func (h *slowHandler) WithGroup(string) slog.Handler {
	return h
}

func TestRunReportsLostLeaseBeforeReturning(t *testing.T) {
	t.Parallel()

	h := &slowHandler{written: make(chan string, 10)}
	store := mockStore(t)
	l := startWith(t, lock.Params{Store: store, Logger: slog.New(h)})

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), 30*time.Millisecond).Return(true, nil)
	store.EXPECT().Refresh(gomock.Any(), "nightly", gomock.Any(), 30*time.Millisecond).AnyTimes().DoAndReturn(
		func(ctx context.Context, _, _ string, _ time.Duration) (bool, error) {
			<-ctx.Done()

			return false, ctx.Err()
		})
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Return(false, nil)

	_, err := l.Lock("nightly", 30*time.Millisecond).Run(t.Context(), func(ctx context.Context) error {
		<-ctx.Done()

		return nil
	})
	require.ErrorIs(t, err, lock.ErrLeaseLost)

	select {
	case msg := <-h.written:
		assert.Equal(t, "lock lease lost", msg)
	default:
		assert.Fail(t, "Run returned before the lost lease was logged")
	}
}

func TestRunKeepAliveStopsAtDeadlineOnFailingStore(t *testing.T) {
	t.Parallel()

	l, store := startMock(t)

	var refreshes atomic.Int32

	store.EXPECT().Acquire(gomock.Any(), "nightly", gomock.Any(), 30*time.Millisecond).Times(5).Return(true, nil)
	store.EXPECT().Refresh(gomock.Any(), "nightly", gomock.Any(), 30*time.Millisecond).AnyTimes().DoAndReturn(
		func(context.Context, string, string, time.Duration) (bool, error) {
			refreshes.Add(1)

			return false, errStore
		})
	store.EXPECT().Release(gomock.Any(), "nightly", gomock.Any()).Times(5).Return(false, nil)

	for range 5 {
		_, err := l.Lock("nightly", 30*time.Millisecond).Run(t.Context(), func(ctx context.Context) error {
			<-ctx.Done()

			return nil
		})
		require.ErrorIs(t, err, lock.ErrLeaseLost)
	}

	// Each run refreshes at 10ms, then retries every 2.5ms until a retry couldn't start before the 20ms deadline.
	assert.LessOrEqual(t, refreshes.Load(), int32(5*6), "the keep-alive doesn't spin at the deadline")
}
