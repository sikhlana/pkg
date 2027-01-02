package cache_test

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/cache"
)

// The windows flexible tests use: a value goes stale after fresh, and lives for lifetime.
const (
	fresh    = 50 * time.Millisecond
	lifetime = time.Minute
)

// constant returns a loader that returns v.
func constant(v string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) { return v, nil }
}

// seedStale stores "stale" under "k" through Flexible and waits for its fresh window to pass.
func seedStale(t *testing.T, c *cache.Cache) {
	t.Helper()

	got, err := c.Flexible(t.Context(), "k", fresh, lifetime, constant("stale"))
	require.NoError(t, err)
	require.Equal(t, "stale", got)

	time.Sleep(2 * fresh)
}

// eventuallyHolds waits until "k" reads back as want.
func eventuallyHolds(t *testing.T, c *cache.Cache, want string) {
	t.Helper()

	assert.EventuallyWithT(t, func(ct *assert.CollectT) {
		v, _, err := c.Get[string](t.Context(), "k")
		assert.NoError(ct, err)
		assert.Equal(ct, want, v)
	}, 5*time.Second, time.Millisecond)
}

func TestFlexibleInvalidLifetime(t *testing.T) {
	t.Parallel()

	c, _ := startMock(t)

	for _, w := range [][2]time.Duration{
		{0, time.Minute},
		{-time.Second, time.Minute},
		{time.Minute, time.Minute},
		{2 * time.Minute, time.Minute},
	} {
		_, err := c.Flexible(t.Context(), "k", w[0], w[1], constant("v"))
		require.ErrorIs(t, err, cache.ErrInvalidLifetime)
	}
}

func TestFlexibleFreshValueIsReturned(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	_, err := c.Flexible(t.Context(), "k", time.Minute, 2*time.Minute, constant("first"))
	require.NoError(t, err)

	v, err := c.Flexible(t.Context(), "k", time.Minute, 2*time.Minute, func(context.Context) (string, error) {
		assert.Fail(t, "the loader runs on a fresh value")

		return "", nil
	})
	require.NoError(t, err)
	assert.Equal(t, "first", v)
}

func TestFlexibleStaleValueIsServedWhileItRefreshes(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	seedStale(t, c)

	release := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())

	v, err := c.Flexible(ctx, "k", fresh, lifetime, func(ctx context.Context) (string, error) {
		<-release

		return "refreshed", ctx.Err()
	})
	require.NoError(t, err)
	assert.Equal(t, "stale", v, "the stale value is returned at once")

	// The request ending doesn't cancel its refresh.
	cancel()
	close(release)

	eventuallyHolds(t, c, "refreshed")

	v, err = c.Flexible(t.Context(), "k", fresh, lifetime, constant("unused"))
	require.NoError(t, err)
	assert.Equal(t, "refreshed", v, "the refreshed value is fresh")
}

func TestFlexibleStartsOneRefresh(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	seedStale(t, c)

	var (
		calls atomic.Int32
		wg    sync.WaitGroup
	)

	release := make(chan struct{})
	errs := make(chan error, 10)

	for range 10 {
		wg.Go(func() {
			v, err := c.Flexible(t.Context(), "k", fresh, lifetime, func(context.Context) (string, error) {
				calls.Add(1)
				<-release

				return "refreshed", nil
			})

			errs <- err

			assert.Equal(t, "stale", v)
		})
	}

	wg.Wait()
	requireNoErrors(t, errs)
	close(release)

	eventuallyHolds(t, c, "refreshed")
	assert.Equal(t, int32(1), calls.Load())
}

func TestFlexibleFailedRefreshKeepsTheStaleValue(t *testing.T) {
	t.Parallel()

	var out logs

	c := startWith(t, cache.Params{Store: cache.NewMemory(cache.MemoryConfig{}), Logger: out.logger()})

	seedStale(t, c)

	v, err := c.Flexible(t.Context(), "k", fresh, lifetime, func(context.Context) (string, error) {
		return "", errLoad
	})
	require.NoError(t, err)
	assert.Equal(t, "stale", v)

	assert.Eventually(t, func() bool { return strings.Contains(out.String(), "refreshing cache value") },
		5*time.Second, time.Millisecond)

	v, err = c.Flexible(t.Context(), "k", fresh, lifetime, constant("unused"))
	require.NoError(t, err)
	assert.Equal(t, "stale", v, "the stale value stays")
}

func TestFlexibleExpiredValueReadsThrough(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	_, err := c.Flexible(t.Context(), "k", 10*time.Millisecond, 50*time.Millisecond, constant("first"))
	require.NoError(t, err)

	time.Sleep(100 * time.Millisecond)

	v, err := c.Flexible(t.Context(), "k", 10*time.Millisecond, 50*time.Millisecond, constant("second"))
	require.NoError(t, err)
	assert.Equal(t, "second", v)
}

func TestFlexibleReadThroughJoinsTheRefresh(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	seedStale(t, c)

	release := make(chan struct{})
	loaderCtx := make(chan context.Context, 1)

	_, err := c.Flexible(t.Context(), "k", fresh, lifetime, func(ctx context.Context) (string, error) {
		loaderCtx <- ctx

		<-release

		return "refreshed", nil
	})
	require.NoError(t, err)

	waitForWaiters(t, c, 1)

	// With the value gone, a read-through joins the refresh's load, then gives up.
	require.NoError(t, c.Forget(t.Context(), "k"))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() {
		_, rerr := c.Flexible(ctx, "k", fresh, lifetime, constant("unused"))

		done <- rerr
	}()

	waitForWaiters(t, c, 2)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)

	require.NoError(t, (<-loaderCtx).Err(), "the caller giving up doesn't cancel the refresh")

	close(release)

	eventuallyHolds(t, c, "refreshed")
}

func TestStoppingTheAppWaitsForARefresh(t *testing.T) {
	t.Parallel()

	lc := fxtest.NewLifecycle(t)
	c, err := cache.New(cache.Params{Lifecycle: lc, Store: cache.NewMemory(cache.MemoryConfig{})})
	require.NoError(t, err)

	lc.RequireStart()

	seedStale(t, c)

	started := make(chan struct{})

	var ended atomic.Bool

	_, err = c.Flexible(t.Context(), "k", fresh, lifetime, func(ctx context.Context) (string, error) {
		close(started)
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond)
		ended.Store(true)

		return "", ctx.Err()
	})
	require.NoError(t, err)

	<-started
	lc.RequireStop()

	assert.True(t, ended.Load(), "stopping returns only once the refresh has ended")
}

func TestFlexibleRefreshPanicKeepsTheStaleValue(t *testing.T) {
	t.Parallel()

	var out logs

	c := startWith(t, cache.Params{Store: cache.NewMemory(cache.MemoryConfig{}), Logger: out.logger()})

	seedStale(t, c)

	v, err := c.Flexible(t.Context(), "k", fresh, lifetime, func(context.Context) (string, error) {
		panic("boom")
	})
	require.NoError(t, err)
	assert.Equal(t, "stale", v)

	assert.Eventually(t, func() bool { return strings.Contains(out.String(), "cache loader panicked") },
		5*time.Second, time.Millisecond)
	eventuallyHolds(t, c, "stale")
}

func TestFlexibleFailedRefreshGivesUpItsClaim(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	seedStale(t, c)

	var calls atomic.Int32

	failing := func(context.Context) (string, error) {
		calls.Add(1)

		return "", errLoad
	}

	_, err := c.Flexible(t.Context(), "k", fresh, lifetime, failing)
	require.NoError(t, err)

	assert.Eventually(t, func() bool {
		_, rerr := c.Flexible(t.Context(), "k", fresh, lifetime, failing)

		return rerr == nil && calls.Load() >= 2
	}, 5*time.Second, 5*time.Millisecond, "the next stale read refreshes again")
}

// dying is a Memory as a replica that dies in the middle of a refresh leaves it: the refresh claims taken through it are
// never given up.
type dying struct {
	*cache.Memory
}

// Forget keeps a refresh claim, and forgets any other key.
func (s dying) Forget(ctx context.Context, key string) error {
	if strings.HasSuffix(key, "#refreshing") {
		return nil
	}

	return s.Memory.Forget(ctx, key)
}

// failingLoader returns a loader that fails, counting its calls in calls.
func failingLoader(calls *atomic.Int32) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		calls.Add(1)

		return "", errLoad
	}
}

func TestFlexibleClaimDoesNotOutliveItsValue(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		c := startOn(t, dying{cache.NewMemory(cache.MemoryConfig{})})

		_, err := c.Flexible(t.Context(), "k", time.Minute, time.Hour, constant("old"))
		require.NoError(t, err)

		var refreshes atomic.Int32

		// read returns k's value, once the refresh it may have started has ended.
		read := func() string {
			v, rerr := c.Flexible(t.Context(), "k", time.Minute, time.Hour, failingLoader(&refreshes))
			require.NoError(t, rerr)
			synctest.Wait()

			return v
		}

		time.Sleep(50 * time.Minute)
		require.Equal(t, "old", read())
		require.Equal(t, int32(1), refreshes.Load(), "a stale read claims the refresh")

		time.Sleep(9 * time.Minute)
		require.Equal(t, "old", read())
		require.Equal(t, int32(1), refreshes.Load(), "the claim left behind is held while its value lives")

		// A value stored by Put has no fresh window, so it's stale at once.
		time.Sleep(time.Minute)
		require.NoError(t, c.Put(t.Context(), "k", "new", time.Hour))

		assert.Equal(t, "new", read())
		assert.Equal(t, int32(2), refreshes.Load(), "the claim lapsed with the value it was taken for")
	})
}

func TestFlexibleReadThroughClearsAClaimLeftBehind(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		m := cache.NewMemory(cache.MemoryConfig{})
		dead, c := startOn(t, dying{m}), startOn(t, m)

		_, err := dead.Flexible(t.Context(), "k", time.Minute, time.Hour, constant("old"))
		require.NoError(t, err)

		var refreshes atomic.Int32

		time.Sleep(2 * time.Minute)

		_, err = dead.Flexible(t.Context(), "k", time.Minute, time.Hour, failingLoader(&refreshes))
		require.NoError(t, err)
		synctest.Wait()
		require.Equal(t, int32(1), refreshes.Load(), "a stale read claims the refresh")

		require.NoError(t, c.Forget(t.Context(), "k"))

		_, err = c.Flexible(t.Context(), "k", time.Minute, time.Hour, constant("new"))
		require.NoError(t, err)

		time.Sleep(2 * time.Minute)

		_, err = c.Flexible(t.Context(), "k", time.Minute, time.Hour, failingLoader(&refreshes))
		require.NoError(t, err)
		synctest.Wait()
		assert.Equal(t, int32(2), refreshes.Load(), "the new value's refresh isn't held up by the old one's claim")
	})
}

// lossy is a Memory whose next refresh claim, once lose is set, doesn't answer until late has passed or its context
// ends, as a store's does when the round trip is slow. The claim is written first when applied is set.
type lossy struct {
	*cache.Memory

	late    time.Duration
	applied bool
	lose    atomic.Bool
}

func (s *lossy) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	if old != nil || !strings.HasSuffix(key, "#refreshing") || !s.lose.CompareAndSwap(true, false) {
		return s.Memory.CompareAndSwap(ctx, key, old, value, ttl)
	}

	var won bool

	if s.applied {
		var err error

		if won, err = s.Memory.CompareAndSwap(context.WithoutCancel(ctx), key, old, value, ttl); err != nil {
			return false, err
		}
	}

	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-time.After(s.late):
		return won, nil
	}
}

func TestFlexibleReadThatLeavesItsClaimBehind(t *testing.T) {
	t.Parallel()

	const (
		minute = time.Minute
		hour   = time.Hour
	)

	for name, tt := range map[string]struct {
		late time.Duration

		// wantRefreshed is how long after the read left the value is refreshed: at once by the read's own claim, or by
		// the next read once the claim whose reply was lost has been given up.
		wantRefreshed time.Duration
	}{
		"the claim's reply comes after the read has gone": {late: 2 * time.Second, wantRefreshed: time.Second},
		"the claim's reply is lost":                       {late: hour, wantRefreshed: 5 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				s := &lossy{Memory: cache.NewMemory(cache.MemoryConfig{}), late: tt.late, applied: true}
				c, other := startOn(t, s), startOn(t, s)

				_, err := c.Flexible(t.Context(), "k", minute, hour, constant("stale"))
				require.NoError(t, err)

				time.Sleep(minute + time.Second)
				s.lose.Store(true)

				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()

				began := time.Now()
				_, err = c.Flexible(ctx, "k", minute, hour, constant("refreshed"))

				require.ErrorIs(t, err, context.DeadlineExceeded)
				assert.Equal(t, time.Second, time.Since(began), "the read returns when its own context ends")

				time.Sleep(tt.wantRefreshed)
				synctest.Wait()

				// Another replica's read is served the refreshed value, or starts the refresh itself.
				_, err = other.Flexible(t.Context(), "k", minute, hour, constant("refreshed"))
				require.NoError(t, err)
				synctest.Wait()

				v, _, err := other.Get[string](t.Context(), "k")
				require.NoError(t, err)
				assert.Equal(t, "refreshed", v)
			})
		})
	}
}

func TestFlexibleFailedClaimLeavesAnothersAlone(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		s := &lossy{Memory: cache.NewMemory(cache.MemoryConfig{}), late: time.Hour}
		c, other := startOn(t, s), startOn(t, s)

		_, err := c.Flexible(t.Context(), "k", time.Minute, time.Hour, constant("stale"))
		require.NoError(t, err)

		time.Sleep(time.Minute + time.Second)

		release := make(chan struct{})
		defer close(release)

		refreshes := 0
		load := func(context.Context) (string, error) {
			refreshes++

			<-release

			return "refreshed", nil
		}

		// The other replica's refresh is under way when this one's claim gets no answer.
		_, err = other.Flexible(t.Context(), "k", time.Minute, time.Hour, load)
		require.NoError(t, err)

		s.lose.Store(true)

		_, err = c.Flexible(t.Context(), "k", time.Minute, time.Hour, load)
		require.ErrorIs(t, err, context.DeadlineExceeded, "a claim is bounded whatever the read's context")
		synctest.Wait()

		v, err := c.Flexible(t.Context(), "k", time.Minute, time.Hour, load)
		require.NoError(t, err)
		synctest.Wait()

		assert.Equal(t, "stale", v)
		assert.Equal(t, 1, refreshes, "the other replica's claim is still held")
	})
}

func TestFlexibleFailingRefreshesLogOncePerRun(t *testing.T) {
	t.Parallel()

	var out logs

	c := startWith(t, cache.Params{Store: cache.NewMemory(cache.MemoryConfig{}), Logger: out.logger()})

	seedStale(t, c)

	var calls atomic.Int32

	failing := func(context.Context) (string, error) {
		calls.Add(1)

		return "", errLoad
	}

	require.Eventually(t, func() bool {
		_, err := c.Flexible(t.Context(), "k", fresh, lifetime, failing)

		return err == nil && calls.Load() >= 20
	}, 5*time.Second, time.Millisecond)

	assert.Equal(t, 1, strings.Count(out.String(), "refreshing cache value"), "logged once per run of failures")

	// A refresh that succeeds ends the run, so the next failure is logged again.
	require.Eventually(t, func() bool {
		_, ferr := c.Flexible(t.Context(), "k", fresh, lifetime, constant("refreshed"))
		v, _, gerr := c.Get[string](t.Context(), "k")

		return ferr == nil && gerr == nil && v == "refreshed"
	}, 5*time.Second, time.Millisecond)

	time.Sleep(2 * fresh)

	before := calls.Load()

	require.Eventually(t, func() bool {
		_, err := c.Flexible(t.Context(), "k", fresh, lifetime, failing)

		return err == nil && calls.Load() > before
	}, 5*time.Second, time.Millisecond)
	assert.Eventually(t, func() bool { return strings.Count(out.String(), "refreshing cache value") == 2 },
		5*time.Second, time.Millisecond)
}

func TestFlexibleValueWithNoLifetimeLeftIsNotClaimed(t *testing.T) {
	t.Parallel()

	c, store := startMock(t)

	store.EXPECT().Get(gomock.Any(), "k").Return([]byte(`"stale"`), time.Duration(0), nil)
	store.EXPECT().Get(gomock.Any(), "k#fresh").Return(nil, time.Duration(0), nil)

	// No CompareAndSwap is expected: a claim can't be given a lifetime of zero.
	v, err := c.Flexible(t.Context(), "k", fresh, lifetime, constant("unused"))
	require.NoError(t, err)
	assert.Equal(t, "stale", v)
}

// forgets is a Memory that counts the forgets of each key.
type forgets struct {
	*cache.Memory

	mu     sync.Mutex
	counts map[string]int
}

func (f *forgets) Forget(ctx context.Context, key string) error {
	f.mu.Lock()
	f.counts[key]++
	f.mu.Unlock()

	return f.Memory.Forget(ctx, key)
}

func (f *forgets) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.counts[key]
}

func TestFlexibleSuccessfulRefreshGivesUpItsClaimOnce(t *testing.T) {
	t.Parallel()

	s := &forgets{Memory: cache.NewMemory(cache.MemoryConfig{}), counts: map[string]int{}}
	c := startOn(t, s)

	seedStale(t, c)

	before := s.count("k#refreshing")

	_, err := c.Flexible(t.Context(), "k", fresh, lifetime, constant("refreshed"))
	require.NoError(t, err)

	eventuallyHolds(t, c, "refreshed")
	waitForWaiters(t, c, 0)
	assert.Never(t, func() bool { return s.count("k#refreshing") > before+1 }, 100*time.Millisecond, time.Millisecond)
	assert.Equal(t, before+1, s.count("k#refreshing"), "the refresh's write gives up the claim, and nothing else does")
}

// failingPuts is a Memory whose Put of key fails while fail is set.
type failingPuts struct {
	*cache.Memory

	key  string
	fail atomic.Bool
}

func (f *failingPuts) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if key == f.key && f.fail.Load() {
		return errStore
	}

	return f.Memory.Put(ctx, key, value, ttl)
}

func TestFlexibleRefreshWithAFailedWriteGivesUpItsClaim(t *testing.T) {
	t.Parallel()

	s := &failingPuts{Memory: cache.NewMemory(cache.MemoryConfig{}), key: "k"}
	c := startOn(t, s)

	seedStale(t, c)
	s.fail.Store(true)

	_, err := c.Flexible(t.Context(), "k", fresh, lifetime, constant("refreshed"))
	require.NoError(t, err)

	assert.Eventually(t, func() bool {
		b, _, gerr := s.Get(t.Context(), "k#refreshing")

		return gerr == nil && b == nil
	}, 5*time.Second, time.Millisecond, "the claim is given up although the write failed")

	s.fail.Store(false)

	require.Eventually(t, func() bool {
		_, ferr := c.Flexible(t.Context(), "k", fresh, lifetime, constant("refreshed"))
		v, _, gerr := c.Get[string](t.Context(), "k")

		return ferr == nil && gerr == nil && v == "refreshed"
	}, 5*time.Second, time.Millisecond, "the next stale read refreshes")
}
