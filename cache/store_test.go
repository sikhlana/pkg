package cache_test

import (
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

func TestStoreSelectedByDefault(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))

	store.EXPECT().Open(gomock.Any()).Return(nil)
	store.EXPECT().Close(gomock.Any()).Return(nil)

	startApp(t, cache.Module, cache.ProvideStore("mock", fixed(store)), cache.ProvideInstance("sessions"),
		fx.Invoke(func(*cache.Cache) {}))
}

func TestStoreMemoryAndDiscard(t *testing.T) {
	t.Parallel()

	for name, option := range map[string]fx.Option{"memory": cache.ProvideMemory(), "discard": cache.ProvideDiscard()} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var c *cache.Cache

			startApp(t, cache.Module, option, cache.ProvideInstance("sessions"), fx.Populate(&c))

			require.NoError(t, c.Put(t.Context(), "k", "v", time.Minute))

			_, found, err := cache.Get[string](t.Context(), c, "k")
			require.NoError(t, err)
			assert.Equal(t, name == "memory", found)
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

// layeredOver declares the instance layer, pinned to a store of its own giving it layered, and makes it the default.
func layeredOver(layered cache.Layered) fx.Option {
	return fx.Options(
		cache.ProvidePinnedStore("layered", fixed(layered)),
		cache.ProvideInstance("layer", cache.PinStore("layered")),
		cache.WithSettings(cache.Settings{Default: "layer"}),
	)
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

	startApp(t, cache.Module, layeredOver(layer),
		cache.ProvideStore("plain", fixed(under)), cache.ProvideInstance("beneath"),
		fx.Invoke(func(*cache.Cache) {}))
}

func TestStoreLayeredOverMemory(t *testing.T) {
	t.Parallel()

	layer := NewMockLayered(gomock.NewController(t))

	layer.EXPECT().Under().Return("beneath").AnyTimes()
	layer.EXPECT().OpenOver(gomock.Any(), gomock.Cond(cache.OnMemory)).
		Return(nil)
	layer.EXPECT().Close(gomock.Any()).Return(nil)

	startApp(t, cache.Module, layeredOver(layer), cache.ProvideMemory(), cache.ProvideInstance("beneath"),
		fx.Invoke(func(*cache.Cache) {}))
}

func TestStoreLayeredOverUndeclared(t *testing.T) {
	t.Parallel()

	layer := NewMockLayered(gomock.NewController(t))

	layer.EXPECT().Under().Return("redis").AnyTimes()

	err := appErr(cache.Module, layeredOver(layer), cache.ProvideMemory(), cache.ProvideInstance("sessions"))

	require.ErrorIs(t, err, cache.ErrUndeclared)
	assert.Contains(t, err.Error(), `"redis"`)
	assert.Contains(t, err.Error(), "declared: layer, sessions")
}

func TestStoreLayeredOverLayered(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	top := NewMockLayered(ctrl)
	middle := NewMockLayered(ctrl)

	top.EXPECT().Under().Return("middle").AnyTimes()
	middle.EXPECT().Under().Return("beneath").AnyTimes()

	err := appErr(cache.Module, layeredOver(top), cache.ProvideMemory(), cache.ProvideInstance("beneath"),
		cache.ProvidePinnedStore("middle", fixed(middle)), cache.ProvideInstance("middle", cache.PinStore("middle")))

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

	require.ErrorIs(t, lc.Start(t.Context()), cache.ErrUndeclared)
}

func TestStoreUnusedIsBuiltButNeverOpened(t *testing.T) {
	t.Parallel()

	store := NewMockStore(gomock.NewController(t))
	built := false

	startApp(t, cache.Module, cache.ProvideMemory(),
		cache.ProvidePinnedStore("mock", func() func(string, struct{}) cache.Store {
			return func(string, struct{}) cache.Store {
				built = true

				return store
			}
		}),
		cache.ProvideInstance("sessions"), cache.ProvideInstance("dormant", cache.PinStore("mock")),
		cache.WithSettings(cache.Settings{Default: "sessions"}),
		fx.Invoke(func(*cache.Cache) {}),
	)

	assert.True(t, built, "every declared instance is built")
}
