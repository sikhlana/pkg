package cache_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/cache"
)

// newCaches returns Caches over stores with a lifecycle of its own, not started.
func newCaches(t *testing.T, stores ...cache.NamedStore) (*cache.Caches, *fxtest.Lifecycle) {
	t.Helper()

	lc := fxtest.NewLifecycle(t)

	caches, err := cache.NewCaches(cache.CachesParams{Lifecycle: lc, Stores: stores})
	require.NoError(t, err)

	return caches, lc
}

// memoryStores returns a memory instance under each of names.
func memoryStores(names ...string) []cache.NamedStore {
	stores := make([]cache.NamedStore, 0, len(names))

	for _, name := range names {
		stores = append(stores, cache.NamedStore{Name: name, Store: cache.NewMemory(cache.MemoryConfig{})})
	}

	return stores
}

// mustCache returns the cache caches hands out under name.
func mustCache(t *testing.T, caches *cache.Caches, name string) *cache.Cache {
	t.Helper()

	c, err := caches.Cache(name)
	require.NoError(t, err)

	return c
}

func TestNewCachesRefusesAnInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "Sessions", "sessions.eu"} {
		_, err := cache.NewCaches(cache.CachesParams{
			Lifecycle: fxtest.NewLifecycle(t),
			Stores:    memoryStores(name),
		})
		require.ErrorIs(t, err, cache.ErrInvalidName, name)
	}
}

func TestNewCachesRefusesAnInstanceGivenTwice(t *testing.T) {
	t.Parallel()

	_, err := cache.NewCaches(cache.CachesParams{
		Lifecycle: fxtest.NewLifecycle(t),
		Stores:    memoryStores("sessions", "limiter", "sessions"),
	})
	require.ErrorIs(t, err, cache.ErrDuplicateInstance)
	assert.Contains(t, err.Error(), `"sessions"`)
}

func TestCachesTwoInstancesKeepApart(t *testing.T) {
	t.Parallel()

	caches, lc := newCaches(t, memoryStores("app", "limiter")...)
	app, limiter := mustCache(t, caches, "app"), mustCache(t, caches, "limiter")

	lc.RequireStart()
	defer lc.RequireStop()

	require.NoError(t, limiter.Put(t.Context(), "k", "v", time.Minute))

	_, found, err := app.Get[string](t.Context(), "k")
	require.NoError(t, err)
	assert.False(t, found)

	v, found, err := limiter.Get[string](t.Context(), "k")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "v", v)
}

func TestCachesSameCacheForEveryCall(t *testing.T) {
	t.Parallel()

	caches, _ := newCaches(t, memoryStores("limiter")...)

	first := mustCache(t, caches, "limiter")

	assert.Same(t, first, mustCache(t, caches, "limiter"))
}

func TestCachesMalformedNameFailsOnItsForm(t *testing.T) {
	t.Parallel()

	caches, _ := newCaches(t, memoryStores("limiter")...)

	for _, name := range []string{"Limiter", "limiter.v2", ""} {
		_, err := caches.Cache(name)

		require.ErrorIs(t, err, cache.ErrInvalidName, name)
		assert.NotErrorIs(t, err, cache.ErrUndeclared, name)
	}
}

func TestCachesUnknownName(t *testing.T) {
	t.Parallel()

	caches, _ := newCaches(t, memoryStores("limiter", "app")...)

	_, err := caches.Cache("etcd")

	require.ErrorIs(t, err, cache.ErrUndeclared)
	assert.Contains(t, err.Error(), `"etcd"`)
	assert.Contains(t, err.Error(), "declared: app, limiter")
}

func TestCachesCheckName(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t)) // Any call fails the test: checking a name uses nothing.
	caches, lc := newCaches(t, cache.NamedStore{Name: "sessions", Store: store})

	require.NoError(t, caches.CheckName("sessions"))

	err := caches.CheckName("limiter")
	require.ErrorIs(t, err, cache.ErrUndeclared)
	require.ErrorContains(t, err, `"limiter"`)
	require.ErrorContains(t, err, "declared: sessions")

	err = caches.CheckName("Sessions")
	require.ErrorIs(t, err, cache.ErrInvalidName)
	require.NotErrorIs(t, err, cache.ErrUndeclared)

	lc.RequireStart()
	defer lc.RequireStop()

	require.NoError(t, caches.CheckName("sessions"), "while the app runs too, whether or not anything asked for it")
}

func TestCachesUnusedInstanceNeverOpened(t *testing.T) {
	t.Parallel()

	unused := NewMockStore(gomock.NewController(t))
	caches, lc := newCaches(t, append(memoryStores("app"), cache.NamedStore{Name: "unused", Store: unused})...)

	mustCache(t, caches, "app")

	lc.RequireStart()
	lc.RequireStop()
}

func TestCachesAskingWhileRunning(t *testing.T) {
	t.Parallel()

	caches, lc := newCaches(t, memoryStores("app", "late")...)
	app := mustCache(t, caches, "app")

	lc.RequireStart()

	_, err := caches.Cache("late")
	require.ErrorIs(t, err, cache.ErrStarted)

	assert.Same(t, app, mustCache(t, caches, "app"), "a name already handed out still returns its cache")

	lc.RequireStop()
}

func TestCachesAskingAfterStopThenRestarting(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	first, second := NewMockStore(ctrl), NewMockStore(ctrl)

	gomock.InOrder(
		first.EXPECT().Open(gomock.Any()).Return(nil),
		first.EXPECT().Close(gomock.Any()).Return(nil),
		first.EXPECT().Open(gomock.Any()).Return(nil),
		second.EXPECT().Open(gomock.Any()).Return(nil),
		second.EXPECT().Close(gomock.Any()).Return(nil),
		first.EXPECT().Close(gomock.Any()).Return(nil),
	)

	caches, lc := newCaches(t, cache.NamedStore{Name: "first", Store: first},
		cache.NamedStore{Name: "second", Store: second})

	mustCache(t, caches, "first")

	lc.RequireStart()
	lc.RequireStop()

	c := mustCache(t, caches, "second")

	lc.RequireStart()

	second.EXPECT().Get(gomock.Any(), "k").Return(nil, time.Duration(0), nil)

	_, found, err := c.Get[string](t.Context(), "k")
	require.NoError(t, err)
	assert.False(t, found)

	lc.RequireStop()
}

func TestCachesSharedInstanceOpensAndClosesOnce(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	layer := NewMockLayered(ctrl)
	shared := NewMockStore(ctrl)

	layer.EXPECT().Under().Return("shared").AnyTimes()
	gomock.InOrder(
		shared.EXPECT().Open(gomock.Any()).Return(nil),
		layer.EXPECT().OpenOver(gomock.Any(), shared).Return(nil),
		layer.EXPECT().Close(gomock.Any()).Return(nil),
		shared.EXPECT().Close(gomock.Any()).Return(nil),
	)

	caches, lc := newCaches(t, cache.NamedStore{Name: "app", Store: layer},
		cache.NamedStore{Name: "shared", Store: shared})

	mustCache(t, caches, "app")
	mustCache(t, caches, "shared")
	mustCache(t, caches, "app")

	lc.RequireStart()
	lc.RequireStop()
}

func TestCachesStopEveryCacheBeforeClosing(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	first, second := NewMockStore(ctrl), NewMockStore(ctrl)

	var (
		firstCache, secondCache *cache.Cache
		stopped                 []bool
	)

	first.EXPECT().Open(gomock.Any()).Return(nil)
	second.EXPECT().Open(gomock.Any()).Return(nil)

	// Each close finds both caches already stopped.
	record := func(context.Context) error {
		for _, c := range []*cache.Cache{firstCache, secondCache} {
			_, err := c.Has(t.Context(), "k")
			stopped = append(stopped, err != nil)
		}

		return nil
	}

	second.EXPECT().Close(gomock.Any()).DoAndReturn(record)
	first.EXPECT().Close(gomock.Any()).DoAndReturn(record)

	caches, lc := newCaches(t, cache.NamedStore{Name: "first", Store: first},
		cache.NamedStore{Name: "second", Store: second})

	firstCache, secondCache = mustCache(t, caches, "first"), mustCache(t, caches, "second")

	lc.RequireStart()
	lc.RequireStop()

	assert.Equal(t, []bool{true, true, true, true}, stopped)
}

func TestCachesFailedOpenClosesWhatOpened(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	first, second := NewMockStore(ctrl), NewMockStore(ctrl)

	gomock.InOrder(
		first.EXPECT().Open(gomock.Any()).Return(nil),
		second.EXPECT().Open(gomock.Any()).Return(errStore),
		first.EXPECT().Close(gomock.Any()).Return(nil),
	)

	caches, lc := newCaches(t, cache.NamedStore{Name: "first", Store: first},
		cache.NamedStore{Name: "second", Store: second})

	mustCache(t, caches, "first")
	mustCache(t, caches, "second")

	err := lc.Start(t.Context())

	require.ErrorIs(t, err, errStore)
	assert.Contains(t, err.Error(), "second")
}

func TestCachesFailedLayerClosesTheInstanceBeneath(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	layer := NewMockLayered(ctrl)
	under := NewMockStore(ctrl)

	layer.EXPECT().Under().Return("beneath").AnyTimes()
	gomock.InOrder(
		under.EXPECT().Open(gomock.Any()).Return(nil),
		layer.EXPECT().OpenOver(gomock.Any(), under).Return(errStore),
		under.EXPECT().Close(gomock.Any()).Return(nil),
	)

	caches, lc := newCaches(t, cache.NamedStore{Name: "layer", Store: layer},
		cache.NamedStore{Name: "beneath", Store: under})

	mustCache(t, caches, "layer")

	require.ErrorIs(t, lc.Start(t.Context()), errStore)
}

func TestCachesLayerOverLayer(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	top, middle := NewMockLayered(ctrl), NewMockLayered(ctrl)

	top.EXPECT().Under().Return("middle").AnyTimes()
	middle.EXPECT().Under().Return("memory").AnyTimes()

	caches, _ := newCaches(t, append(memoryStores("memory"),
		cache.NamedStore{Name: "top", Store: top}, cache.NamedStore{Name: "middle", Store: middle})...)

	_, err := caches.Cache("top")

	require.ErrorIs(t, err, cache.ErrLayeredUnder)
}

func TestCachesLayerOverUnknown(t *testing.T) {
	t.Parallel()

	layer := NewMockLayered(gomock.NewController(t))

	layer.EXPECT().Under().Return("redis").AnyTimes()

	caches, _ := newCaches(t, append(memoryStores("memory"), cache.NamedStore{Name: "layer", Store: layer})...)

	_, err := caches.Cache("layer")

	require.ErrorIs(t, err, cache.ErrUndeclared)
	assert.Contains(t, err.Error(), `"redis"`)
	assert.Contains(t, err.Error(), "declared: layer, memory")
}

func TestCachesConcurrentUse(t *testing.T) {
	t.Parallel()

	names := []string{"a", "b", "c", "d"}
	caches, lc := newCaches(t, memoryStores(append(names, "late")...)...)

	var wg sync.WaitGroup

	for i := range 16 {
		wg.Go(func() {
			_, err := caches.Cache(names[i%len(names)])
			assert.NoError(t, err)
		})
	}

	wg.Wait()

	lc.RequireStart()
	defer lc.RequireStop()

	for i := range 16 {
		wg.Go(func() {
			c, err := caches.Cache(names[i%len(names)])

			if !assert.NoError(t, err) {
				return
			}

			assert.NoError(t, c.Put(t.Context(), strconv.Itoa(i), i, time.Minute))

			_, err = caches.Cache("late")
			assert.ErrorIs(t, err, cache.ErrStarted)
		})
	}

	wg.Wait()
}

func TestCachesLoaderAskingDuringStopDoesNotBlockIt(t *testing.T) {
	t.Parallel()

	caches, lc := newCaches(t, memoryStores("app")...)
	app := mustCache(t, caches, "app")

	lc.RequireStart()

	loading := make(chan struct{})
	done := make(chan error, 1)

	go func() {
		_, err := app.Remember(t.Context(), "k", time.Minute, func(ctx context.Context) (int, error) {
			close(loading)
			<-ctx.Done()

			_, err := caches.Cache("app")

			return 0, errors.Join(ctx.Err(), err)
		})

		done <- err
	}()

	<-loading

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	require.NoError(t, lc.Stop(ctx))
	require.ErrorIs(t, <-done, context.Canceled)
}

func TestCachesUnknownNameWhileRunning(t *testing.T) {
	t.Parallel()

	caches, lc := newCaches(t, memoryStores("app")...)
	mustCache(t, caches, "app")

	lc.RequireStart()
	defer lc.RequireStop()

	_, err := caches.Cache("etcd")

	require.ErrorIs(t, err, cache.ErrUndeclared)
	require.NotErrorIs(t, err, cache.ErrStarted)
	assert.Contains(t, err.Error(), "declared: app")
}

func TestCachesStopCancelsEveryCacheBeforeDraining(t *testing.T) {
	t.Parallel()

	caches, lc := newCaches(t, memoryStores("first", "second")...)
	first, second := mustCache(t, caches, "first"), mustCache(t, caches, "second")

	lc.RequireStart()

	release := make(chan struct{})
	firstLoading, secondLoading, secondCancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})

	go func() {
		_, _ = first.Remember(t.Context(), "k", time.Minute, func(context.Context) (int, error) {
			close(firstLoading)
			<-release // Ignores cancellation.

			return 1, nil
		})
	}()

	go func() {
		_, _ = second.Remember(t.Context(), "k", time.Minute, func(ctx context.Context) (int, error) {
			close(secondLoading)
			<-ctx.Done()
			close(secondCancelled)

			return 0, ctx.Err()
		})
	}()

	<-firstLoading
	<-secondLoading

	stopped := make(chan error, 1)

	go func() { stopped <- lc.Stop(context.WithoutCancel(t.Context())) }()

	select {
	case <-secondCancelled:
	case <-time.After(time.Second):
		assert.Fail(t, "the second cache's load wasn't cancelled while the first drained")
	}

	close(release)
	require.NoError(t, <-stopped)
}
