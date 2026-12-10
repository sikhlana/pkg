package cache_test

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/cache"
)

// report is a struct value tests store.
type report struct {
	Name  string   `json:"name"`
	Total int      `json:"total"`
	Tags  []string `json:"tags"`
}

func TestValueExpires(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.Put(t.Context(), "k", "v", 50*time.Millisecond))

	time.Sleep(100 * time.Millisecond)

	_, found, err := cache.Get[string](t.Context(), c, "k")
	require.NoError(t, err)
	assert.False(t, found)
}

func TestNonPositiveLifetimeStoresNothing(t *testing.T) {
	t.Parallel()

	c := startCache(t)
	ctx := t.Context()

	require.NoError(t, c.Put(ctx, "k", "v", 0))

	found, err := c.Has(ctx, "k")
	require.NoError(t, err)
	assert.False(t, found)

	require.NoError(t, c.Put(ctx, "held", "v", time.Minute))
	require.NoError(t, c.Put(ctx, "held", "w", -time.Second))

	found, err = c.Has(ctx, "held")
	require.NoError(t, err)
	assert.False(t, found, "a non-positive lifetime removes the key")

	added, err := c.Add(ctx, "k", "v", 0)
	require.NoError(t, err)
	assert.False(t, added)

	require.NoError(t, c.PutMany(ctx, map[string]any{"a": 1, "b": 2}, 0))

	values, err := cache.Many[int](ctx, c, []string{"a", "b"})
	require.NoError(t, err)
	assert.Empty(t, values)
}

func TestKeysAreCheckedBeforeAnyStoreCall(t *testing.T) {
	t.Parallel()

	// The mock store expects no calls, so any reaching it fails the test.
	c, _ := startMock(t)

	for _, key := range []string{"", "report#fresh", strings.Repeat("k", 1025)} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()

			require.ErrorIs(t, c.Put(ctx, key, "v", time.Minute), cache.ErrInvalidKey)
			require.ErrorIs(t, c.PutMany(ctx, map[string]any{key: "v"}, time.Minute), cache.ErrInvalidKey)

			_, err := c.Add(ctx, key, "v", time.Minute)
			require.ErrorIs(t, err, cache.ErrInvalidKey)

			_, err = c.Has(ctx, key)
			require.ErrorIs(t, err, cache.ErrInvalidKey)

			_, err = c.Touch(ctx, key, time.Minute)
			require.ErrorIs(t, err, cache.ErrInvalidKey)

			_, _, err = c.Increment(ctx, key, 1)
			require.ErrorIs(t, err, cache.ErrInvalidKey)

			_, err = c.IncrementOrAdd(ctx, key, 1, time.Minute)
			require.ErrorIs(t, err, cache.ErrInvalidKey)
			require.ErrorIs(t, c.Forget(ctx, key), cache.ErrInvalidKey)

			_, _, err = cache.Get[string](ctx, c, key)
			require.ErrorIs(t, err, cache.ErrInvalidKey)

			_, err = cache.Many[string](ctx, c, []string{"ok", key})
			require.ErrorIs(t, err, cache.ErrInvalidKey)

			_, _, err = cache.Pull[string](ctx, c, key)
			require.ErrorIs(t, err, cache.ErrInvalidKey)

			_, err = cache.Remember(ctx, c, key, time.Minute, func(context.Context) (string, error) { return "", nil })
			require.ErrorIs(t, err, cache.ErrInvalidKey)

			_, err = cache.Flexible(ctx, c, key, time.Second, time.Minute,
				func(context.Context) (string, error) { return "", nil })
			require.ErrorIs(t, err, cache.ErrInvalidKey)
		})
	}
}

func TestKeyAtTheLengthLimit(t *testing.T) {
	t.Parallel()

	c := startCache(t)
	key := strings.Repeat("k", 1024)

	require.NoError(t, c.Put(t.Context(), key, "v", time.Minute))

	v, found, err := cache.Get[string](t.Context(), c, key)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "v", v)
}

func TestStructRoundTrips(t *testing.T) {
	t.Parallel()

	c := startCache(t)
	want := report{Name: "monthly", Total: 42, Tags: []string{"a", "b"}}

	require.NoError(t, c.Put(t.Context(), "k", want, time.Minute))

	got, found, err := cache.Get[report](t.Context(), c, "k")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, want, got)
}

func TestValueOfAnotherShapeIsAnError(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

	_, found, err := cache.Get[int](t.Context(), c, "k")
	require.Error(t, err)
	assert.False(t, found)

	_, err = cache.Many[int](t.Context(), c, []string{"k"})
	require.Error(t, err)
}

func TestUnencodableValue(t *testing.T) {
	t.Parallel()

	c, _ := startMock(t)

	require.Error(t, c.Put(t.Context(), "k", make(chan int), time.Minute))
}

func TestMany(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.PutMany(t.Context(), map[string]any{"a": 1, "b": 2}, time.Minute))

	values, err := cache.Many[int](t.Context(), c, []string{"a", "missing", "b"})
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"a": 1, "b": 2}, values)
}

// manyStore is a Memory that reads and writes several keys in one call, counting the calls.
type manyStore struct {
	*cache.Memory

	gets atomic.Int32
	puts atomic.Int32
}

func (s *manyStore) Open(context.Context) (cache.Store, error) {
	return s, nil
}

func (s *manyStore) GetMany(ctx context.Context, keys []string) ([]cache.Entry, error) {
	s.gets.Add(1)

	entries := make([]cache.Entry, len(keys))

	for i, key := range keys {
		b, ttl, err := s.Get(ctx, key)
		if err != nil {
			return nil, err
		}

		entries[i] = cache.Entry{Value: b, TTL: ttl}
	}

	return entries, nil
}

func (s *manyStore) PutMany(ctx context.Context, values map[string][]byte, ttl time.Duration) error {
	s.puts.Add(1)

	for key, b := range values {
		if err := s.Put(ctx, key, b, ttl); err != nil {
			return err
		}
	}

	return nil
}

func TestManyStoreIsUsed(t *testing.T) {
	t.Parallel()

	s := &manyStore{Memory: cache.NewMemory(cache.MemoryConfig{})}
	c := startOn(t, s)

	require.NoError(t, c.PutMany(t.Context(), map[string]any{"a": 1, "b": 2}, time.Minute))

	values, err := cache.Many[int](t.Context(), c, []string{"a", "b"})
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"a": 1, "b": 2}, values)
	assert.Equal(t, int32(1), s.puts.Load())
	assert.Equal(t, int32(1), s.gets.Load())
}

func TestRacingAddsGiveOneWinner(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	var (
		wg      sync.WaitGroup
		winners atomic.Int32
		winner  atomic.Int32
	)

	errs := make(chan error, 10)

	for i := range 10 {
		wg.Go(func() {
			added, err := c.Add(t.Context(), "k", i, time.Minute)

			errs <- err

			if added {
				winners.Add(1)
				winner.Store(int32(i))
			}
		})
	}

	wg.Wait()
	requireNoErrors(t, errs)

	assert.Equal(t, int32(1), winners.Load())

	v, found, err := cache.Get[int32](t.Context(), c, "k")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, winner.Load(), v)
}

func TestConcurrentIncrementsLoseNothing(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.Put(t.Context(), "n", 0, time.Minute))

	var wg sync.WaitGroup

	errs := make(chan error, 100)

	for range 100 {
		wg.Go(func() {
			_, found, err := c.Increment(t.Context(), "n", 1)

			errs <- err

			assert.True(t, found)
		})
	}

	wg.Wait()
	requireNoErrors(t, errs)

	n, found, err := cache.Get[int64](t.Context(), c, "n")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, int64(100), n)
}

func TestIncrementingAStringFails(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

	_, _, err := c.Increment(t.Context(), "k", 1)
	require.ErrorIs(t, err, cache.ErrNotInteger)

	_, err = c.IncrementOrAdd(t.Context(), "k", 1, time.Minute)
	require.ErrorIs(t, err, cache.ErrNotInteger)

	v, _, err := cache.Get[string](t.Context(), c, "k")
	require.NoError(t, err)
	assert.Equal(t, "v", v)
}

func TestIncrementingANonCanonicalIntegerFails(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})
	c := startOn(t, m)

	require.NoError(t, m.Put(t.Context(), "k", []byte("+5"), time.Minute))

	_, _, err := c.Increment(t.Context(), "k", 1)
	require.ErrorIs(t, err, cache.ErrNotInteger)

	_, err = c.IncrementOrAdd(t.Context(), "k", 1, time.Minute)
	require.ErrorIs(t, err, cache.ErrNotInteger)

	b, _, err := m.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Equal(t, "+5", string(b), "the value is unchanged")
}

func TestIncrementingAMissingKeyCreatesNothing(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	_, found, err := c.Increment(t.Context(), "n", 1)
	require.NoError(t, err)
	assert.False(t, found)

	found, err = c.Has(t.Context(), "n")
	require.NoError(t, err)
	assert.False(t, found)
}

func TestIncrementOrAdd(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	n, err := c.IncrementOrAdd(t.Context(), "n", 5, time.Minute)
	require.NoError(t, err)
	assert.Equal(t, int64(5), n)

	n, err = c.IncrementOrAdd(t.Context(), "n", -2, time.Minute)
	require.NoError(t, err)
	assert.Equal(t, int64(3), n)

	v, found, err := cache.Get[int64](t.Context(), c, "n")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, int64(3), v)
}

func TestIncrementOrAddRetriesALostAdd(t *testing.T) {
	t.Parallel()

	c, store := startMock(t)

	gomock.InOrder(
		store.EXPECT().Increment(gomock.Any(), "n", int64(1)).Return(int64(0), false, nil),
		store.EXPECT().CompareAndSwap(gomock.Any(), "n", nil, []byte("1"), time.Minute).Return(false, nil),
		store.EXPECT().Increment(gomock.Any(), "n", int64(1)).Return(int64(8), true, nil),
	)

	n, err := c.IncrementOrAdd(t.Context(), "n", 1, time.Minute)
	require.NoError(t, err)
	assert.Equal(t, int64(8), n)
}

func TestTouchedValueOutlivesItsFirstLifetime(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.Put(t.Context(), "k", "v", 500*time.Millisecond))

	touched, err := c.Touch(t.Context(), "k", time.Minute)
	require.NoError(t, err)
	require.True(t, touched)

	time.Sleep(time.Second)

	v, found, err := cache.Get[string](t.Context(), c, "k")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "v", v)

	touched, err = c.Touch(t.Context(), "missing", time.Minute)
	require.NoError(t, err)
	assert.False(t, touched)
}

func TestTouchContended(t *testing.T) {
	t.Parallel()

	c, store := startMock(t)

	store.EXPECT().Get(gomock.Any(), "k").Return([]byte("1"), time.Second, nil).Times(4)
	store.EXPECT().CompareAndSwap(gomock.Any(), "k", []byte("1"), []byte("1"), time.Minute).
		Return(false, nil).Times(4)

	_, err := c.Touch(t.Context(), "k", time.Minute)
	require.ErrorIs(t, err, cache.ErrContended)
}

func TestPulledValueIsGone(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

	v, found, err := cache.Pull[string](t.Context(), c, "k")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "v", v)

	_, found, err = cache.Get[string](t.Context(), c, "k")
	require.NoError(t, err)
	assert.False(t, found)

	_, found, err = cache.Pull[string](t.Context(), c, "k")
	require.NoError(t, err)
	assert.False(t, found)
}

func TestPullLeavesAnUndecodableValue(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

	_, _, err := cache.Pull[int](t.Context(), c, "k")
	require.Error(t, err)

	found, err := c.Has(t.Context(), "k")
	require.NoError(t, err)
	assert.True(t, found)
}

func TestForgetAndFlush(t *testing.T) {
	t.Parallel()

	c := startCache(t)
	ctx := t.Context()

	require.NoError(t, c.PutMany(ctx, map[string]any{"a": 1, "b": 2}, time.Minute))
	require.NoError(t, c.Forget(ctx, "a"))

	found, err := c.Has(ctx, "a")
	require.NoError(t, err)
	assert.False(t, found)

	require.NoError(t, c.Flush(ctx))

	found, err = c.Has(ctx, "b")
	require.NoError(t, err)
	assert.False(t, found)
}

func TestFailingStoreFailsTheRead(t *testing.T) {
	t.Parallel()

	c, store := startMock(t)

	store.EXPECT().Get(gomock.Any(), "k").Return(nil, time.Duration(0), errStore).AnyTimes()

	_, found, err := cache.Get[string](t.Context(), c, "k")
	require.ErrorIs(t, err, errStore)
	assert.False(t, found)

	_, err = c.Has(t.Context(), "k")
	require.ErrorIs(t, err, errStore)

	_, err = cache.Many[string](t.Context(), c, []string{"k"})
	require.ErrorIs(t, err, errStore)

	_, _, err = cache.Pull[string](t.Context(), c, "k")
	require.ErrorIs(t, err, errStore)

	_, err = c.Touch(t.Context(), "k", time.Minute)
	require.ErrorIs(t, err, errStore)

	_, err = cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (string, error) {
		return "loaded", nil
	})
	require.ErrorIs(t, err, errStore)
}

func TestFailingStoreFailsTheWrite(t *testing.T) {
	t.Parallel()

	c, store := startMock(t)
	ctx := t.Context()

	store.EXPECT().Put(gomock.Any(), "k", []byte(`"v"`), time.Minute).Return(errStore)
	store.EXPECT().CompareAndSwap(gomock.Any(), "k", nil, []byte(`"v"`), time.Minute).Return(false, errStore)
	store.EXPECT().Increment(gomock.Any(), "k", int64(1)).Return(int64(0), false, errStore).Times(2)
	store.EXPECT().Forget(gomock.Any(), "k").Return(errStore)
	store.EXPECT().Flush(gomock.Any()).Return(errStore)

	require.ErrorIs(t, c.Put(ctx, "k", "v", time.Minute), errStore)

	_, err := c.Add(ctx, "k", "v", time.Minute)
	require.ErrorIs(t, err, errStore)

	_, _, err = c.Increment(ctx, "k", 1)
	require.ErrorIs(t, err, errStore)

	_, err = c.IncrementOrAdd(ctx, "k", 1, time.Minute)
	require.ErrorIs(t, err, errStore)
	require.ErrorIs(t, c.Forget(ctx, "k"), errStore)
	require.ErrorIs(t, c.Flush(ctx), errStore)
}

func TestNotStarted(t *testing.T) {
	t.Parallel()

	lc := fxtest.NewLifecycle(t)
	c, err := cache.New(cache.Params{Lifecycle: lc, Connector: cache.NewMemory(cache.MemoryConfig{})})
	require.NoError(t, err)

	require.ErrorIs(t, c.Put(t.Context(), "k", "v", time.Minute), cache.ErrNotStarted)

	lc.RequireStart()
	require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))
	lc.RequireStop()

	_, _, err = cache.Get[string](t.Context(), c, "k")
	require.ErrorIs(t, err, cache.ErrNotStarted)

	_, err = cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (string, error) {
		return "loaded", nil
	})
	require.ErrorIs(t, err, cache.ErrNotStarted)
	require.ErrorIs(t, c.Flush(t.Context()), cache.ErrNotStarted)
}
