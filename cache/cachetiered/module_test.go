package cachetiered_test

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/cache"
	"go.saifmahmud.name/pkg/cache/cachetiered"
	"go.saifmahmud.name/pkg/config/configsize"
	"go.saifmahmud.name/pkg/testing/broadcasttest"
)

func TestAnL2HitIsServedFromL1NextTime(t *testing.T) {
	t.Parallel()

	backing := backed()
	c := tiered(t, backing, cachetiered.InstanceSettings{Under: backingMode})

	put(t, backing, "hello", time.Minute)

	assert.Equal(t, "hello", read(t, c), "read from L2")

	put(t, backing, "changed", time.Minute)

	assert.Equal(t, "hello", read(t, c), "served from L1 within the cap")
}

func TestL1sBudgetIsASize(t *testing.T) {
	t.Parallel()

	var budget configsize.Bytes

	require.NoError(t, budget.UnmarshalText([]byte("1KiB")))

	backing := backed()
	c := tiered(t, backing, cachetiered.InstanceSettings{Under: backingMode},
		tieredSections(map[string]cachetiered.Config{tieredName: {MaxSize: budget}}))

	first, changed := strings.Repeat("a", 100), strings.Repeat("b", 100)
	keys := make([]string, 100)

	for i := range keys {
		keys[i] = fmt.Sprintf("k%02d", i)

		require.NoError(t, backing.Put(t.Context(), keys[i], []byte(`"`+first+`"`), time.Minute))
	}

	for _, k := range keys {
		v, _, err := cache.Get[string](t.Context(), c, k)
		require.NoError(t, err)
		require.Equal(t, first, v, "read from L2")
	}

	for _, k := range keys {
		require.NoError(t, backing.Put(t.Context(), k, []byte(`"`+changed+`"`), time.Minute))
	}

	fresh := 0

	for _, k := range keys {
		v, _, err := cache.Get[string](t.Context(), c, k)
		require.NoError(t, err)
		assert.Contains(t, []string{first, changed}, v, k)

		if v == changed {
			fresh++
		}
	}

	assert.Positive(t, fresh, "L1 kept fewer than 100 copies, so some reads reach L2's new value")
}

func TestWritesReachL2AndDropL1Copies(t *testing.T) {
	t.Parallel()

	backing := backed()
	c := tiered(t, backing, cachetiered.InstanceSettings{Under: backingMode})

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

func TestL2MustBeADeclaredPlainInstance(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		under string
		want  error
	}{
		"unset":   {"", cache.ErrUndeclared},
		"unknown": {"nowhere", cache.ErrUndeclared},
		"tiered":  {"over", cache.ErrLayeredUnder},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			app := fx.New(
				fx.NopLogger,
				cache.Module,
				cache.WithSettings(cache.Settings{Default: tieredName}),
				fx.Supply(fx.Annotate(&broadcasttest.Spy{}, fx.As(new(broadcast.Sender)))),
				instanceOn(backingMode, backed()),
				cachetiered.ProvideInstance(tieredName, cachetiered.InstanceSettings{Under: tc.under}),
				cachetiered.ProvideInstance("over", cachetiered.InstanceSettings{Under: backingMode}),
				cachetiered.Module,
				fx.Invoke(func(*cache.Cache) {}),
			)

			require.ErrorIs(t, app.Err(), tc.want)
		})
	}
}

func TestAnUnusedInstanceOpensAndDropsNothing(t *testing.T) {
	t.Parallel()

	hub := broadcasttest.NewHub()
	shared := backed()
	idleBacking := &opened{Store: backed()}

	idle := replica(t, hub, idleBacking, "plain", cachetiered.InstanceSettings{Under: backingMode},
		cache.ProvideMemory(), cache.ProvideInstance("plain", cache.PinStore("memory")))
	writer := replica(t, hub, shared, tieredName, cachetiered.InstanceSettings{Under: backingMode})
	observer := replica(t, hub, shared, tieredName, cachetiered.InstanceSettings{Under: backingMode})

	require.NoError(t, idle.Put(t.Context(), key, "idle", time.Minute))

	put(t, shared, "old", time.Minute)
	require.Equal(t, "old", read(t, observer))

	require.NoError(t, writer.Put(t.Context(), key, "new", time.Minute))

	// The hub hands each frame to every subscription in one publish, so once the observer has dropped its copy, the
	// idle replica has had the same drop.
	require.Eventually(t, func() bool { return read(t, observer) == "new" }, 5*time.Second, time.Millisecond)

	assert.Equal(t, "idle", read(t, idle), "the drop left the idle replica's value")
	assert.Zero(t, idleBacking.opens.Load(), "the unused tiered instance opened nothing beneath it")
}

func TestACopyOfANearlyExpiredValueExpiresWithIt(t *testing.T) {
	t.Parallel()

	backing := backed()
	c := tiered(t, backing, cachetiered.InstanceSettings{Under: backingMode, MaxTTL: 30 * time.Second})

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
	c := tiered(t, backing, cachetiered.InstanceSettings{Under: backingMode, MaxTTL: 300 * time.Millisecond})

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
			a := replica(t, hub, backing, tieredName, cachetiered.InstanceSettings{Under: backingMode})
			b := replica(t, hub, backing, tieredName, cachetiered.InstanceSettings{Under: backingMode})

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
	a := replica(t, hub, backing, tieredName, cachetiered.InstanceSettings{Under: backingMode})
	b := replica(t, hub, backing, tieredName, cachetiered.InstanceSettings{Under: backingMode})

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

// sharedAndFast declares the instances shared and fast on the backing memories given, and the tiered instances
// layers names, each over the instance it maps to.
func sharedAndFast(shared, fast cache.Store, layers map[string]string) fx.Option {
	opts := []fx.Option{instanceOn("shared", shared), instanceOn("fast", fast)}

	for name, under := range layers {
		opts = append(opts, cachetiered.ProvideInstance(name, cachetiered.InstanceSettings{Under: under}))
	}

	return fx.Options(opts...)
}

func TestTwoLayersOverOneInstanceStayInStep(t *testing.T) {
	t.Parallel()

	hub := broadcasttest.NewHub()
	shared, fast := backed(), backed()
	layers := map[string]string{"app": "shared", "sessions": "shared"}

	appA, a := replicaOf(t, hub, "app", []string{"sessions"}, sharedAndFast(shared, fast, layers))
	appB, b := replicaOf(t, hub, "app", []string{"sessions"}, sharedAndFast(shared, fast, layers))

	put(t, shared, "old", time.Minute)

	for _, c := range []*cache.Cache{appA, a["sessions"], appB, b["sessions"]} {
		require.Equal(t, "old", read(t, c), "copied into L1")
	}

	require.NoError(t, appA.Put(t.Context(), key, "new", time.Minute))

	assert.Equal(t, "new", read(t, a["sessions"]), "the writer's sibling layer dropped its copy at once")

	for name, c := range map[string]*cache.Cache{"b app": appB, "b sessions": b["sessions"]} {
		assert.Eventually(t, func() bool { return read(t, c) == "new" }, 5*time.Second, time.Millisecond, name)
	}
}

func TestADropSparesLayersOverAnotherInstance(t *testing.T) {
	t.Parallel()

	hub := broadcasttest.NewHub()
	shared, fast := backed(), backed()
	layers := map[string]string{"app": "shared", "local": "fast"}

	appA, a := replicaOf(t, hub, "app", []string{"local"}, sharedAndFast(shared, fast, layers))
	appB, b := replicaOf(t, hub, "app", []string{"local"}, sharedAndFast(shared, fast, layers))

	put(t, shared, "old", time.Minute)
	put(t, fast, "old", time.Minute)

	for _, c := range []*cache.Cache{appA, a["local"], appB, b["local"]} {
		require.Equal(t, "old", read(t, c), "copied into L1")
	}

	put(t, fast, "changed behind the layers", time.Minute)

	require.NoError(t, appA.Put(t.Context(), key, "new", time.Minute))

	// The hub hands each frame to every subscription in one publish, and the one subscriber hands it to every layer,
	// so once b's app has dropped its copy, b's local has seen the drop too.
	require.Eventually(t, func() bool { return read(t, appB) == "new" }, 5*time.Second, time.Millisecond)

	assert.Equal(t, "old", read(t, a["local"]), "the writer's layer over fast kept its copy")
	assert.Equal(t, "old", read(t, b["local"]), "the other replica's layer over fast kept its copy")
}

func TestADropNamingNoInstanceReachesEveryLayer(t *testing.T) {
	t.Parallel()

	hub := broadcasttest.NewHub()
	shared, fast := backed(), backed()
	layers := map[string]string{"app": "shared", "local": "fast"}

	app, named := replicaOf(t, hub, "app", []string{"local"}, sharedAndFast(shared, fast, layers))

	put(t, shared, "old", time.Minute)
	put(t, fast, "old", time.Minute)

	require.Equal(t, "old", read(t, app))
	require.Equal(t, "old", read(t, named["local"]))

	put(t, shared, "new", time.Minute)
	put(t, fast, "new", time.Minute)

	// A replica running an earlier version sends drops without the instance beneath.
	require.NoError(t, sender(t, hub).Broadcast(t.Context(), cachetiered.Topic, map[string]any{"keys": []string{key}}))

	for name, c := range map[string]*cache.Cache{"app": app, "local": named["local"]} {
		assert.Eventually(t, func() bool { return read(t, c) == "new" }, 5*time.Second, time.Millisecond, name)
	}
}

func TestATieredInstanceNeedsNoStoreKey(t *testing.T) {
	t.Parallel()

	backing := backed()

	// sessions' store and memory are both listed, so a plain instance with no store key would need a choice.
	c, _ := replicaOf(t, broadcasttest.NewHub(), "hot", nil,
		cache.ProvideMemory(),
		instanceOn("sessions", backing),
		cachetiered.ProvideInstance("hot", cachetiered.InstanceSettings{Under: "sessions"}),
		tieredSections(map[string]cachetiered.Config{"hot": {}}),
	)

	put(t, backing, "hello", time.Minute)

	require.Equal(t, "hello", read(t, c), "read from sessions")

	put(t, backing, "changed", time.Minute)

	assert.Equal(t, "hello", read(t, c), "served from hot's L1 over sessions")
}

func TestAnotherStoreForATieredInstanceFailsStartup(t *testing.T) {
	t.Parallel()

	err := fx.New(
		fx.NopLogger,
		cache.Module,
		cache.ProvideMemory(),
		cache.WithSettings(cache.Settings{Default: "sessions"}),
		fx.Supply(fx.Annotate(&broadcasttest.Spy{}, fx.As(new(broadcast.Sender)))),
		cache.ProvideInstance("sessions"),
		cachetiered.ProvideInstance("hot", cachetiered.InstanceSettings{Under: "sessions"}),
		cache.ProvideConfig(func() cache.Config[sections] {
			return cache.Config[sections]{"hot": {Store: "memory"}}
		}),
		cachetiered.Module,
	).Err()

	require.ErrorIs(t, err, cache.ErrPinnedStore)
	assert.Contains(t, err.Error(), `instance "hot": cache.hot.store is "memory", and it's pinned to "tiered"`)
}

func TestAnInstancePinnedWithoutProvideInstanceFailsStartup(t *testing.T) {
	t.Parallel()

	err := fx.New(
		fx.NopLogger,
		cache.Module,
		cache.WithSettings(cache.Settings{Default: backingMode}),
		fx.Supply(fx.Annotate(&broadcasttest.Spy{}, fx.As(new(broadcast.Sender)))),
		instanceOn(backingMode, backed()),
		cache.ProvideInstance("hot", cache.PinStore("tiered")),
		cachetiered.Module,
	).Err()

	require.ErrorIs(t, err, cache.ErrUndeclared, "failed though no cache uses hot")
	assert.Contains(t, err.Error(), `instance "hot" is pinned to the tiered store with no settings; `+
		"declare it with cachetiered.ProvideInstance")
}

func TestListingTheTieredStoreLeavesOtherInstancesChoicesAlone(t *testing.T) {
	t.Parallel()

	var caches *cache.Caches

	app := fxtest.New(t,
		fx.NopLogger,
		cache.Module,
		cache.ProvideMemory(),
		fx.Supply(fx.Annotate(&broadcasttest.Spy{}, fx.As(new(broadcast.Sender)))),
		cache.ProvideInstance("limiter"),
		cachetiered.Module,
		fx.Populate(&caches),
	)

	limiter, err := caches.Cache("limiter")
	require.NoError(t, err, "limiter resolves to memory, the only store a plain instance may choose")

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	require.NoError(t, limiter.Put(t.Context(), key, "hello", time.Minute))
	assert.Equal(t, "hello", read(t, limiter))
}

func TestTheL2IsntOperatorConfig(t *testing.T) {
	t.Parallel()

	var keys []string

	for f := range reflect.TypeFor[cachetiered.Config]().Fields() {
		keys = append(keys, f.Tag.Get("mapstructure"))
	}

	assert.Equal(t, []string{"max_size"}, keys, "under and max_ttl in a tiered section fail at load as unknown keys")
}
