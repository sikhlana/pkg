package cache_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/cache"
)

// Interface checks for the stores the package exports.
var (
	_ cache.Store = (*cache.Memory)(nil)
	_ cache.Store = cache.Discard{}
)

func TestStoreUnknownDefault(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger, cache.Module, fx.Supply(cache.Config{Default: "etcd"})).Err()

	require.ErrorIs(t, err, cache.ErrUnknownName)
	assert.Contains(t, err.Error(), `"etcd"`)
	assert.Contains(t, err.Error(), "declared: discard, memory")
}

func TestStoreEmptyDefault(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger, cache.Module, fx.Supply(cache.Config{})).Err()

	require.ErrorIs(t, err, cache.ErrUnknownName)
}

func TestStoreDuplicateName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"memory", "Memory", "DISCARD"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			store := NewMockStore(gomock.NewController(t))

			err := fx.New(fx.NopLogger, cache.Module, fx.Supply(cache.Config{Default: "memory"}),
				cache.ProvideStore(name, func() cache.Store { return store })).Err()

			require.ErrorIs(t, err, cache.ErrDuplicateStore)
			assert.Contains(t, strings.ToLower(err.Error()), `"`+strings.ToLower(name)+`"`)
		})
	}
}

func TestStoreDuplicateNameAcrossDrivers(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	err := fx.New(fx.NopLogger,
		cache.Module,
		fx.Supply(cache.Config{Default: "memory", Memory: map[string]cache.MemoryConfig{"shared": {}}}),
		cache.ProvideStores(func() []cache.NamedStore { return []cache.NamedStore{{Name: "shared", Store: store}} }),
	).Err()

	require.ErrorIs(t, err, cache.ErrDuplicateStore)
	assert.Contains(t, err.Error(), `"shared"`)
}

func TestStoreInvalidName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "a:b", "a b", "ä"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			store := NewMockStore(gomock.NewController(t))

			err := fx.New(fx.NopLogger, cache.Module, fx.Supply(cache.Config{Default: "memory"}),
				cache.ProvideStore(name, func() cache.Store { return store })).Err()

			require.ErrorIs(t, err, cache.ErrInvalidName)

			err = fx.New(
				fx.NopLogger,
				cache.Module,
				fx.Supply(cache.Config{Default: "memory"}),
				cache.ProvideStores(
					func() []cache.NamedStore { return []cache.NamedStore{{Name: name, Store: store}} },
				),
			).Err()

			require.ErrorIs(t, err, cache.ErrInvalidName)
		})
	}
}

func TestStoreProvideStoresAndProvideStoreReachTheGroup(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)

	var caches *cache.Caches

	// Not started: asking for each name proves it resolves, and opening the mocks would prove nothing more.
	fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Default: "memory"}),
		cache.ProvideStore("one", func() cache.Store { return NewMockStore(ctrl) }),
		cache.ProvideStores(func() []cache.NamedStore {
			return []cache.NamedStore{
				{Name: "two", Store: NewMockStore(ctrl)},
				{Name: "three", Store: NewMockStore(ctrl)},
			}
		}),
		fx.Populate(&caches),
	)

	for _, name := range []string{"one", "two", "three"} {
		_, err := caches.Cache(name)
		require.NoError(t, err, name)
	}
}

func TestStoreSelectedByDefault(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	store.EXPECT().Open(gomock.Any()).Return(nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Default: "mock"}),
		cache.ProvideStore("mock", func() cache.Store { return store }),
		fx.Invoke(func(*cache.Cache) {}),
	)

	app.RequireStart()
	app.RequireStop()
}

func TestStoreBuiltIns(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"memory", "discard"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()

			var c *cache.Cache

			app := fxtest.New(t, cache.Module, fx.Supply(cache.Config{Default: mode}), fx.Populate(&c))

			app.RequireStart()
			defer app.RequireStop()

			require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

			_, found, err := cache.Get[string](t.Context(), c, "k")
			require.NoError(t, err)
			assert.Equal(t, mode == "memory", found)
		})
	}
}

func TestStoreRestartedBeginsEmpty(t *testing.T) {
	t.Parallel()

	store := cache.NewMemory(cache.MemoryConfig{})

	for start := range 2 {
		lc := fxtest.NewLifecycle(t)
		c, err := cache.New(cache.Params{Lifecycle: lc, Store: store})
		require.NoError(t, err)

		lc.RequireStart()

		_, found, err := cache.Get[string](t.Context(), c, "k")
		require.NoError(t, err)
		assert.False(t, found, "start %d begins empty", start+1)

		require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))
		lc.RequireStop()
	}
}

func TestStoreLayeredOpensOverTheStoreBeneath(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	layer := NewMockLayered(ctrl)
	under := NewMockStore(ctrl)

	layer.EXPECT().Under().Return("beneath").AnyTimes()
	gomock.InOrder(
		under.EXPECT().Open(gomock.Any()).Return(nil),
		layer.EXPECT().OpenOver(gomock.Any(), under).Return(nil),
		layer.EXPECT().Close(gomock.Any()).Return(nil),
		under.EXPECT().Close(gomock.Any()).Return(nil),
	)

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Default: "layer"}),
		cache.ProvideStore("layer", func() cache.Layered { return layer }),
		cache.ProvideStore("beneath", func() cache.Store { return under }),
		fx.Invoke(func(*cache.Cache) {}),
	)

	app.RequireStart()
	app.RequireStop()
}

func TestStoreLayeredOverMemory(t *testing.T) {
	t.Parallel()

	layer := NewMockLayered(gomock.NewController(t))

	layer.EXPECT().Under().Return("memory").AnyTimes()
	layer.EXPECT().OpenOver(gomock.Any(), gomock.AssignableToTypeOf(&cache.Memory{})).Return(nil)
	layer.EXPECT().Close(gomock.Any()).Return(nil)

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Default: "layer"}),
		cache.ProvideStore("layer", func() cache.Layered { return layer }),
		fx.Invoke(func(*cache.Cache) {}),
	)

	app.RequireStart()
	app.RequireStop()
}

func TestStoreLayeredOverUnknown(t *testing.T) {
	t.Parallel()

	layer := NewMockLayered(gomock.NewController(t))

	layer.EXPECT().Under().Return("redis").AnyTimes()

	err := fx.New(fx.NopLogger,
		cache.Module,
		fx.Supply(cache.Config{Default: "layer"}),
		cache.ProvideStore("layer", func() cache.Layered { return layer }),
	).Err()

	require.ErrorIs(t, err, cache.ErrUnknownName)
	assert.Contains(t, err.Error(), `"redis"`)
	assert.Contains(t, err.Error(), "declared: discard, layer, memory")
}

func TestStoreLayeredOverLayered(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	top := NewMockLayered(ctrl)
	middle := NewMockLayered(ctrl)

	top.EXPECT().Under().Return("middle").AnyTimes()
	middle.EXPECT().Under().Return("memory").AnyTimes()

	err := fx.New(fx.NopLogger,
		cache.Module,
		fx.Supply(cache.Config{Default: "top"}),
		cache.ProvideStore("top", func() cache.Layered { return top }),
		cache.ProvideStore("middle", func() cache.Layered { return middle }),
	).Err()

	require.ErrorIs(t, err, cache.ErrLayeredUnder)
}

func TestStoreLayeredFailureClosesTheStoreBeneath(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	layer := NewMockLayered(ctrl)
	under := NewMockStore(ctrl)

	layer.EXPECT().Under().Return("beneath").AnyTimes()
	under.EXPECT().Open(gomock.Any()).Return(nil)
	layer.EXPECT().OpenOver(gomock.Any(), under).Return(errStore)
	under.EXPECT().Close(gomock.Any()).Return(nil)

	lc := fxtest.NewLifecycle(t)
	_, err := cache.New(cache.Params{Lifecycle: lc, Store: layer, Under: under})
	require.NoError(t, err)

	require.ErrorIs(t, lc.Start(t.Context()), errStore)
}

func TestStoreLayeredWithoutUnder(t *testing.T) {
	t.Parallel()

	layer := NewMockLayered(gomock.NewController(t))

	layer.EXPECT().Under().Return("beneath").AnyTimes()

	lc := fxtest.NewLifecycle(t)
	_, err := cache.New(cache.Params{Lifecycle: lc, Store: layer})
	require.NoError(t, err)

	require.ErrorIs(t, lc.Start(t.Context()), cache.ErrUnknownName)
}

func TestStoreUnusedIsBuiltButNeverOpened(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))
	built := false

	app := fxtest.New(t,
		cache.Module,
		fx.Supply(cache.Config{Default: "memory"}),
		cache.ProvideStore("dormant", func() cache.Store {
			built = true

			return store
		}),
		fx.Invoke(func(*cache.Cache) {}),
	)

	app.RequireStart()
	app.RequireStop()

	assert.True(t, built, "every registered store is built")
}
