package cache_test

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/cache"
)

// addOne stores the number it's given plus one, for a minute.
func addOne(current int, _ time.Duration, _ bool) (int, time.Duration, bool) {
	return current + 1, time.Minute, true
}

func TestConcurrentUpdatesLoseNothing(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	var wg sync.WaitGroup

	errs := make(chan error, 50)

	for range 50 {
		wg.Go(func() {
			for {
				_, err := cache.Update(t.Context(), c, "n", addOne)

				if !errors.Is(err, cache.ErrContended) {
					errs <- err

					return
				}
			}
		})
	}

	wg.Wait()
	requireNoErrors(t, errs)

	n, found, err := cache.Get[int](t.Context(), c, "n")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, 50, n)
}

func TestUpdateSeesAndReplacesTheRemainingLifetime(t *testing.T) {
	t.Parallel()

	c, store := startMock(t)

	gomock.InOrder(
		store.EXPECT().Get(gomock.Any(), "k").Return([]byte("1"), 6*time.Second, nil),
		store.EXPECT().CompareAndSwap(gomock.Any(), "k", []byte("1"), []byte("2"), 20*time.Second).Return(true, nil),
	)

	var seen time.Duration

	wrote, err := cache.Update(
		t.Context(),
		c,
		"k",
		func(current int, ttl time.Duration, found bool) (int, time.Duration,
			bool,
		) {
			assert.True(t, found)

			seen = ttl

			return current + 1, 20 * time.Second, true
		},
	)
	require.NoError(t, err)
	assert.True(t, wrote)
	assert.Equal(t, 6*time.Second, seen)
}

func TestUpdatedLifetimeReplacesTheOldOne(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})
	c := startOn(t, m)

	require.NoError(t, c.Put(t.Context(), "k", 1, 10*time.Second))

	var seen time.Duration

	wrote, err := cache.Update(t.Context(), c, "k", func(current int, ttl time.Duration, _ bool) (int, time.Duration,
		bool,
	) {
		seen = ttl

		return current, time.Minute, true
	})
	require.NoError(t, err)
	assert.True(t, wrote)
	assert.InDelta(t, 10*time.Second, seen, float64(time.Second))

	_, ttl, err := m.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Greater(t, ttl, 59*time.Second)
}

func TestUpdateDecliningChangesNothing(t *testing.T) {
	t.Parallel()

	m := cache.NewMemory(cache.MemoryConfig{})
	c := startOn(t, m)

	require.NoError(t, c.Put(t.Context(), "k", 1, 10*time.Second))

	wrote, err := cache.Update(t.Context(), c, "k", func(current int, _ time.Duration, _ bool) (int, time.Duration,
		bool,
	) {
		return current + 1, time.Minute, false
	})
	require.NoError(t, err)
	assert.False(t, wrote)

	b, ttl, err := m.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Equal(t, "1", string(b))
	assert.LessOrEqual(t, ttl, 10*time.Second)
}

func TestUpdateFromAMissingKey(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	wrote, err := cache.Update(t.Context(), c, "n", func(current int, ttl time.Duration, found bool) (int,
		time.Duration, bool,
	) {
		assert.False(t, found)
		assert.Zero(t, current)
		assert.Zero(t, ttl)

		return 7, time.Minute, true
	})
	require.NoError(t, err)
	assert.True(t, wrote)

	n, found, err := cache.Get[int](t.Context(), c, "n")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, 7, n)
}

func TestUpdateLeavesAnUndecodableValue(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

	_, err := cache.Update(t.Context(), c, "k", func(int, time.Duration, bool) (int, time.Duration, bool) {
		assert.Fail(t, "fn isn't called for a value that doesn't decode")

		return 0, time.Minute, true
	})
	require.Error(t, err)

	v, found, err := cache.Get[string](t.Context(), c, "k")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "v", v)
}

func TestUpdateContended(t *testing.T) {
	t.Parallel()

	c, store := startMock(t)

	store.EXPECT().Get(gomock.Any(), "k").Return([]byte("1"), time.Second, nil).Times(4)
	store.EXPECT().CompareAndSwap(gomock.Any(), "k", []byte("1"), []byte("2"), time.Minute).
		Return(false, nil).Times(4)

	_, err := cache.Update(t.Context(), c, "k", addOne)
	require.ErrorIs(t, err, cache.ErrContended)
}

func TestUpdateWithANonPositiveLifetimeRemovesTheKey(t *testing.T) {
	t.Parallel()

	c := startCache(t)

	require.NoError(t, c.Put(t.Context(), "k", 1, time.Minute))

	wrote, err := cache.Update(t.Context(), c, "k", func(current int, _ time.Duration, _ bool) (int, time.Duration,
		bool,
	) {
		return current, 0, true
	})
	require.NoError(t, err)
	assert.True(t, wrote)

	found, err := c.Has(t.Context(), "k")
	require.NoError(t, err)
	assert.False(t, found)
}

func TestUpdateReadsBeneathALayer(t *testing.T) {
	t.Parallel()

	under := cache.NewMemory(cache.MemoryConfig{})
	layer := NewMockLayered(gomock.NewController(t))

	layer.EXPECT().Under().Return("memory").AnyTimes()
	layer.EXPECT().OpenOver(gomock.Any(), under).Return(nil)
	layer.EXPECT().Close(gomock.Any()).Return(nil)

	c := startWith(t, cache.Params{Store: layer, Under: under})

	require.NoError(t, under.Put(t.Context(), "k", []byte("1"), 10*time.Second))

	// The layer answers reads from a copy it keeps for at most a second.
	layer.EXPECT().Get(gomock.Any(), "k").DoAndReturn(
		func(ctx context.Context, key string) ([]byte, time.Duration, error) {
			b, ttl, err := under.Get(ctx, key)

			return b, min(ttl, time.Second), err
		})
	layer.EXPECT().CompareAndSwap(gomock.Any(), "k", []byte("1"), []byte("2"), time.Minute).
		DoAndReturn(under.CompareAndSwap)

	_, found, err := cache.Get[int](t.Context(), c, "k")
	require.NoError(t, err)
	require.True(t, found, "the layer holds a copy")

	var seen time.Duration

	wrote, err := cache.Update(t.Context(), c, "k", func(current int, ttl time.Duration, _ bool) (int, time.Duration,
		bool,
	) {
		seen = ttl

		return current + 1, time.Minute, true
	})
	require.NoError(t, err)
	assert.True(t, wrote)
	assert.Greater(t, seen, 9*time.Second, "the lifetime is read beneath the layer")

	b, _, err := under.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Equal(t, "2", string(b), "the write goes through the layer")
}

func TestUpdateOutcomesCounted(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	c := startWith(t, cache.Params{Store: cache.NewMemory(cache.MemoryConfig{}), MeterProvider: tel.meter})

	_, err := cache.Update(t.Context(), c, "n", addOne)
	require.NoError(t, err)

	_, err = cache.Update(t.Context(), c, "n", func(current int, _ time.Duration, _ bool) (int, time.Duration, bool) {
		return current, time.Minute, false
	})
	require.NoError(t, err)

	_, err = cache.Update(t.Context(), c, "n", func(string, time.Duration, bool) (string, time.Duration, bool) {
		return "", time.Minute, true
	})
	require.Error(t, err)

	assert.Equal(t, map[string]int64{"update/stored": 1, "update/not_stored": 1, "update/error": 1},
		tel.operations(t))
}

func TestUpdateRemovingAMissingKeyWritesNothing(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	c := startWith(t, cache.Params{Store: cache.NewMemory(cache.MemoryConfig{}), MeterProvider: tel.meter})

	wrote, err := cache.Update(t.Context(), c, "n", func(int, time.Duration, bool) (int, time.Duration, bool) {
		return 1, 0, true
	})
	require.NoError(t, err)
	assert.False(t, wrote)
	assert.Equal(t, map[string]int64{"update/not_stored": 1}, tel.operations(t))
}

func TestUpdateIgnoresAStaleCopyInALayer(t *testing.T) {
	t.Parallel()

	under := cache.NewMemory(cache.MemoryConfig{})
	layer := NewMockLayered(gomock.NewController(t))

	layer.EXPECT().Under().Return("memory").AnyTimes()
	layer.EXPECT().OpenOver(gomock.Any(), under).Return(nil)
	layer.EXPECT().Close(gomock.Any()).Return(nil)

	c := startWith(t, cache.Params{Store: layer, Under: under})

	// The layer still holds 1 while the store beneath has moved on to 2, its drop not yet arrived.
	require.NoError(t, under.Put(t.Context(), "k", []byte("2"), time.Minute))
	layer.EXPECT().Get(gomock.Any(), "k").Return([]byte("1"), time.Minute, nil).AnyTimes()
	layer.EXPECT().CompareAndSwap(gomock.Any(), "k", []byte("2"), []byte("3"), time.Minute).
		DoAndReturn(under.CompareAndSwap)

	stale, _, err := cache.Get[int](t.Context(), c, "k")
	require.NoError(t, err)
	require.Equal(t, 1, stale, "the layer answers from its stale copy")

	var seen int

	wrote, err := cache.Update(t.Context(), c, "k", func(current int, _ time.Duration, _ bool) (int, time.Duration,
		bool,
	) {
		seen = current

		return current + 1, time.Minute, true
	})
	require.NoError(t, err)
	assert.True(t, wrote, "the swap against the value beneath wins")
	assert.Equal(t, 2, seen)

	b, _, err := under.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Equal(t, "3", string(b))
}

func TestUpdateLeavesTheValueWhenTheNextOneDoesNotEncode(t *testing.T) {
	t.Parallel()

	tel := newTelemetry(t)
	c := startWith(t, cache.Params{Store: cache.NewMemory(cache.MemoryConfig{}), MeterProvider: tel.meter})

	require.NoError(t, c.Put(t.Context(), "k", 1.5, time.Minute))

	_, err := cache.Update(t.Context(), c, "k", func(float64, time.Duration, bool) (float64, time.Duration, bool) {
		return math.NaN(), time.Minute, true
	})
	require.Error(t, err)

	v, found, err := cache.Get[float64](t.Context(), c, "k")
	require.NoError(t, err)
	assert.True(t, found)
	assert.InDelta(t, 1.5, v, 0)
	assert.Equal(t, int64(1), tel.operations(t)["update/error"])
}
