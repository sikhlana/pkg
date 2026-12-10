package cachetiered_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/cache/cachetiered"
	"go.saifmahmud.name/pkg/testing/broadcasttest"
)

func TestAnL2HitIsServedFromL1NextTime(t *testing.T) {
	t.Parallel()

	backing := backed()
	c := tiered(t, backing, cachetiered.Config{Under: backingMode})

	put(t, backing, "hello", time.Minute)

	assert.Equal(t, "hello", read(t, c), "read from L2")

	put(t, backing, "changed", time.Minute)

	assert.Equal(t, "hello", read(t, c), "served from L1 within the cap")
}

func TestWritesReachL2AndDropL1Copies(t *testing.T) {
	t.Parallel()

	backing := backed()
	c := tiered(t, backing, cachetiered.Config{Under: backingMode})

	put(t, backing, "old", time.Minute)

	require.Equal(t, "old", read(t, c), "copied into L1")
	require.NoError(t, c.Put(t.Context(), key, "new", time.Minute))

	got, _, err := backing.Get(t.Context(), key)
	require.NoError(t, err)
	assert.JSONEq(t, `"new"`, string(got), "the write reached L2")
	assert.Equal(t, "new", read(t, c), "the write dropped the copy")

	require.NoError(t, c.Forget(t.Context(), key))

	ok, err := c.Has(t.Context(), key)
	require.NoError(t, err)
	assert.False(t, ok, "a removal drops the copy")
}

func TestL2MustBeARegisteredPlainStore(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		under string
		want  error
	}{
		"unset":   {"", cache.ErrUnknownMode},
		"unknown": {"nowhere", cache.ErrUnknownMode},
		"tiered":  {"tiered", cache.ErrLayeredUnder},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := fx.New(
				fx.NopLogger,
				cache.Module,
				fx.Supply(
					cache.Config{Mode: "tiered"},
					cachetiered.Config{Under: tc.under},
					fx.Annotate(&broadcasttest.Spy{}, fx.As(new(broadcast.Sender))),
				),
				cachetiered.Module,
				fx.Invoke(func(*cache.Cache) {}),
			)

			require.ErrorIs(t, app.Err(), tc.want)
		})
	}
}

func TestRegisteredButNotSelectedOpensAndDropsNothing(t *testing.T) {
	t.Parallel()

	hub := broadcasttest.NewHub()
	shared := backed()
	idleBacking := &opened{Connector: backed()}

	idle := replica(t, hub, idleBacking, "memory", cachetiered.Config{Under: backingMode})
	writer := replica(t, hub, shared, "tiered", cachetiered.Config{Under: backingMode})
	observer := replica(t, hub, shared, "tiered", cachetiered.Config{Under: backingMode})

	require.NoError(t, idle.Put(t.Context(), key, "idle", time.Minute))

	put(t, shared, "old", time.Minute)
	require.Equal(t, "old", read(t, observer))

	require.NoError(t, writer.Put(t.Context(), key, "new", time.Minute))

	// The hub hands each frame to every subscription in one publish, so once the observer has dropped its copy, the
	// idle replica has had the same drop.
	require.Eventually(t, func() bool { return read(t, observer) == "new" }, 5*time.Second, time.Millisecond)

	assert.Equal(t, "idle", read(t, idle), "the drop left the idle replica's value")
	assert.Zero(t, idleBacking.opens.Load(), "the unselected tiered connector opened nothing beneath it")
}

func TestACopyOfANearlyExpiredValueExpiresWithIt(t *testing.T) {
	t.Parallel()

	backing := backed()
	c := tiered(t, backing, cachetiered.Config{Under: backingMode, MaxTTL: 30 * time.Second})

	put(t, backing, "hello", 100*time.Millisecond)

	require.Equal(t, "hello", read(t, c))

	time.Sleep(200 * time.Millisecond)

	ok, err := c.Has(t.Context(), "greeting")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestCopiesLapseAtTheCap(t *testing.T) {
	t.Parallel()

	backing := backed()
	c := tiered(t, backing, cachetiered.Config{Under: backingMode, MaxTTL: 300 * time.Millisecond})

	put(t, backing, "hello", time.Minute)

	require.Equal(t, "hello", read(t, c))

	put(t, backing, "changed", time.Minute)

	assert.Eventually(t, func() bool {
		return read(t, c) == "changed"
	}, 5*time.Second, 20*time.Millisecond, "the copy lapses at the cap and L2's value is read")
}

func TestAWriteOnOneReplicaDropsAnothersCopy(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(t *testing.T, c *cache.Cache){
		"put": func(t *testing.T, c *cache.Cache) {
			require.NoError(t, c.Put(t.Context(), "greeting", "new", time.Minute))
		},
		"put many": func(t *testing.T, c *cache.Cache) {
			require.NoError(t, c.PutMany(t.Context(), map[string]any{"greeting": "new"}, time.Minute))
		},
		"forget": func(t *testing.T, c *cache.Cache) {
			require.NoError(t, c.Forget(t.Context(), "greeting"))
		},
		"compare-and-swap": func(t *testing.T, c *cache.Cache) {
			_, _, err := cache.Pull[string](t.Context(), c, "greeting")
			require.NoError(t, err)
		},
		"flush": func(t *testing.T, c *cache.Cache) {
			require.NoError(t, c.Flush(t.Context()))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			hub := broadcasttest.NewHub()
			backing := backed()
			a := replica(t, hub, backing, "tiered", cachetiered.Config{Under: backingMode})
			b := replica(t, hub, backing, "tiered", cachetiered.Config{Under: backingMode})

			put(t, backing, "old", time.Minute)

			require.Equal(t, "old", read(t, a))
			require.Equal(t, "old", read(t, b))

			change(t, a)

			want := read(t, a)

			assert.NotEqual(t, "old", want)
			assert.Eventually(t, func() bool {
				return read(t, b) == want
			}, 5*time.Second, time.Millisecond, "the other replica reads the change")
		})
	}
}

func TestIncrementsOnTwoReplicasLoseNothing(t *testing.T) {
	t.Parallel()

	hub := broadcasttest.NewHub()
	backing := backed()
	a := replica(t, hub, backing, "tiered", cachetiered.Config{Under: backingMode})
	b := replica(t, hub, backing, "tiered", cachetiered.Config{Under: backingMode})

	_, err := a.IncrementOrAdd(t.Context(), "hits", 0, time.Minute)
	require.NoError(t, err)

	// Both replicas copy the counter into L1 first, so a copy left behind would show.
	_, _, err = cache.Get[int64](t.Context(), a, "hits")
	require.NoError(t, err)
	_, _, err = cache.Get[int64](t.Context(), b, "hits")
	require.NoError(t, err)

	var wg sync.WaitGroup

	errs := make(chan error, 100)
	missing := make(chan bool, 100)

	for _, c := range []*cache.Cache{a, b} {
		wg.Go(func() {
			for range 50 {
				_, ok, incErr := c.Increment(t.Context(), "hits", 1)

				errs <- incErr

				missing <- !ok
			}
		})
	}

	wg.Wait()
	close(errs)
	close(missing)

	for incErr := range errs {
		require.NoError(t, incErr)
	}

	for m := range missing {
		require.False(t, m, "every increment found the counter")
	}

	for name, c := range map[string]*cache.Cache{"a": a, "b": b} {
		assert.Eventually(t, func() bool {
			n, _, getErr := cache.Get[int64](t.Context(), c, "hits")

			return getErr == nil && n == 100
		}, 5*time.Second, time.Millisecond, name)
	}

	got, _, err := backing.Get(t.Context(), "hits")
	require.NoError(t, err)
	assert.Equal(t, "100", string(got), "the increments ran on L2")
}
